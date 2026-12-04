"""Per-camera state machine (spec §9.3.2-§9.3.6)."""
import json
import math
import time
import uuid
from datetime import datetime, timezone

import numpy as np
import supervision as sv
import trackers
from prometheus_client import Counter, Gauge, Histogram

from .behaviors import (
    class_changes,
    congestion_spike,
    median_speed,
    speed_sample,
    track_class,
)
from .geometry import (
    bottom_center,
    deviation_deg,
    heading_deg,
    homography_matrix,
    position_at,
    project,
)

FRAMES = Counter("analytics_frames", "Frames processed", ["camera_id"])
FRAMES_DROPPED = Counter("analytics_frames_dropped", "Frames dropped", ["camera_id", "reason"])
RESETS = Counter("analytics_resets", "Processor resets", ["camera_id", "reason"])
PROCESS_SECONDS = Histogram("analytics_process_seconds", "Per-frame processing time")
DETECTION_LAG = Gauge("analytics_detection_lag_seconds", "now - frame timestamp", ["camera_id"])
ACTIVE_TRACKS = Gauge("analytics_active_tracks", "Confirmed tracks", ["camera_id"])
EVENTS = Counter("analytics_events", "Events emitted", ["camera_id", "event_type"])
PUBLISH_ERRORS = Counter("analytics_publish_errors", "Failed analytics publishes")

CLASS_NAMES = {1: "bicycle", 2: "car", 3: "motorcycle", 5: "bus", 7: "truck"}

WINDOW_SECONDS = 10.0
GAP_SECONDS = 3.0
HISTORY_SECONDS = 10.0
STOPPED_AFTER_S = 30.0
STATIONARY_AGE_S = 3.0
WRONG_WAY_FRAMES = 5
CONGESTION_WINDOWS = 180
CONGESTION_COOLDOWN_S = 300.0


def window_start(ts: float) -> float:
    """floor(ts / 10) * 10, epoch seconds UTC."""
    return math.floor(ts / WINDOW_SECONDS) * WINDOW_SECONDS


def _parse_ts(value: str) -> float:
    return datetime.fromisoformat(value.replace("Z", "+00:00")).timestamp()


def _iso(ts: float) -> str:
    ms = round(ts * 1000)
    return datetime.fromtimestamp(ms // 1000, timezone.utc).strftime("%Y-%m-%dT%H:%M:%S") + f".{ms % 1000:03d}Z"


def _prev_position(history, t: float, delta: float):
    """(matched timestamp, point) of the entry nearest t-delta, or None."""
    point = position_at(history, t, delta)
    if point is None:
        return None
    ts = min(history, key=lambda e: abs(e[0] - (t - delta)))[0]
    return ts, point


class CameraProcessor:
    """Processes detections.<camera_id> messages in order.

    process() and flush() return the messages to publish, in publish order, as
    (subject, payload) with subject "overlay.<camera_id>" (§8.3) or
    "analytics.<camera_id>" (§8.4). The caller (main.py) does the publishing.
    """

    def __init__(self, camera_id: str):
        self.camera_id = camera_id
        self._last_seq = None
        self._last_ts = None
        self._params = None
        self._tracker = None
        self._roi_key = None
        self._lines = []      # [(line_id, sv.LineZone)]
        self._zones = []      # [(zone_id, direction_deg, sv.PolygonZone)]
        self._homography = None
        self._tracks = {}     # track_id -> per-track state
        self._counts = {}     # (line_id, class_name) -> running window counters
        self._window_start = None
        self._occ = {}        # zone_id -> [sum, max, frames]
        self._occ_history = {}   # zone_id -> [occupancy_avg, ...]
        self._last_spike = {}    # zone_id -> timestamp
        self._last_frame_ts = None
        self._last_frame_seq = None

    # ---------- main entry ----------

    def process(self, msg: dict) -> list[tuple[str, dict]]:
        with PROCESS_SECONDS.time():
            return self._process(msg)

    def _process(self, msg: dict) -> list[tuple[str, dict]]:
        ts = _parse_ts(msg["timestamp"])
        seq = int(msg["frame_seq"])

        if self._last_seq is not None and seq == self._last_seq:
            FRAMES_DROPPED.labels(self.camera_id, "duplicate").inc()
            return []

        out = []
        reason = self._reset_reason(msg, ts)
        if reason is not None:
            out.extend(self.flush())
            RESETS.labels(self.camera_id, reason).inc()
            self._reset_tracking()

        self._last_seq = seq
        self._last_ts = ts
        self._params = (msg["fps"], msg["frame_w"], msg["frame_h"])
        FRAMES.labels(self.camera_id).inc()
        DETECTION_LAG.labels(self.camera_id).set(time.time() - ts)

        ws = window_start(ts)
        if self._window_start is not None and ws > self._window_start:
            out.extend(self.flush())
        if self._window_start is None:
            self._window_start = ws
            self._occ = {}

        if self._roi_key != json.dumps(msg["roi_config"], sort_keys=True):
            self._build_roi(msg["roi_config"], msg["frame_w"], msg["frame_h"])

        if self._tracker is None:
            self._tracker = trackers.ByteTrackTracker(
                frame_rate=msg["fps"],
                lost_track_buffer=int(msg["fps"] * 4),
                track_activation_threshold=0.4,
                high_conf_det_threshold=0.4,
                minimum_consecutive_frames=2,
            )

        events, overlay = self._process_frame(msg, ts)
        for event in events:
            EVENTS.labels(self.camera_id, event["event_type"]).inc()
            out.append((f"analytics.{self.camera_id}", self._message(None, events=[event])))
        out.append((f"overlay.{self.camera_id}", overlay))
        return out

    def _reset_reason(self, msg: dict, ts: float) -> str | None:
        if self._last_seq is None:
            return None
        if int(msg["frame_seq"]) < self._last_seq:
            return "seq"
        if ts - self._last_ts > GAP_SECONDS:
            return "gap"
        if self._params != (msg["fps"], msg["frame_w"], msg["frame_h"]):
            return "params"
        return None

    def _reset_tracking(self) -> None:
        self._tracker = None
        self._tracks = {}
        self._counts = {}
        self._window_start = None
        self._occ = {}
        self._occ_history = {}
        self._last_spike = {}
        self._last_frame_ts = None
        self._last_frame_seq = None

    # ---------- roi ----------

    def _build_roi(self, roi: dict, w: int, h: int) -> None:
        self._roi_key = json.dumps(roi, sort_keys=True)
        self._lines = [
            (line["id"], sv.LineZone(
                start=sv.Point(line["start"][0] * w, line["start"][1] * h),
                end=sv.Point(line["end"][0] * w, line["end"][1] * h),
            ))
            for line in roi.get("lines") or []
        ]
        self._zones = [
            (zone["id"], zone.get("direction_deg"),
             sv.PolygonZone(polygon=np.round(np.array(zone["polygon"]) * [w, h]).astype(np.int64)))
            for zone in roi.get("zones") or []
        ]
        homography = roi.get("homography")
        self._homography = (
            homography_matrix(homography["src"], homography["dst_m"], w, h)
            if homography else None
        )
        line_ids = {line["id"] for line in roi.get("lines") or []}
        self._counts = {k: v for k, v in self._counts.items() if k[0] in line_ids}

    # ---------- per frame ----------

    def _process_frame(self, msg: dict, ts: float):
        w, h = msg["frame_w"], msg["frame_h"]
        diag = math.hypot(w, h)
        boxes = msg["boxes"]

        if boxes:
            dets = sv.Detections(
                xyxy=np.array([[b["x1"] * w, b["y1"] * h, b["x2"] * w, b["y2"] * h]
                               for b in boxes], dtype=np.float32),
                confidence=np.array([b["conf"] for b in boxes], dtype=np.float32),
                class_id=np.array([b["class_id"] for b in boxes], dtype=np.int64),
            )
        else:
            dets = sv.Detections.empty()

        tracked = self._tracker.update(dets, timestamp=ts)
        tracked = tracked[tracked.tracker_id >= 0]
        ACTIVE_TRACKS.labels(self.camera_id).set(len(tracked))

        # step 3: history, track class, speed
        infos = []
        for i in range(len(tracked)):
            tid = int(tracked.tracker_id[i])
            x1, y1, x2, y2 = (float(v) for v in tracked.xyxy[i])
            point = bottom_center(x1, y1, x2, y2)
            state = self._tracks.get(tid)
            if state is None:
                state = self._tracks[tid] = {
                    "first": ts, "hist": [], "classes": [], "stationary_since": None,
                    "stopped": False, "wrong": 0, "wrong_done": False,
                    "unstable": False, "samples": [],
                }
            state["hist"].append((ts, point))
            state["classes"].append((ts, int(tracked.class_id[i])))
            state["hist"] = [e for e in state["hist"] if e[0] >= ts - HISTORY_SECONDS]
            state["classes"] = [e for e in state["classes"] if e[0] >= ts - HISTORY_SECONDS]
            cls = track_class([c for _, c in state["classes"]])
            speed = self._speed(state, ts, point)
            infos.append({"tid": tid, "state": state, "clock": (x1, y1, x2, y2),
                          "point": point, "cls": cls, "speed": speed,
                          "conf": float(tracked.confidence[i])})

        # step 4: lines
        for line_id, line_zone in self._lines:
            crossed_in, crossed_out = line_zone.trigger(tracked)
            for info, in_in, in_out in zip(infos, crossed_in, crossed_out):
                if in_in or in_out:
                    self._count(info, line_id, in_in, in_out)

        # step 5: zones
        masks = []
        for zone_id, _, zone in self._zones:
            mask = zone.trigger(tracked)
            masks.append(mask)
            acc = self._occ.setdefault(zone_id, [0, 0, 0])
            acc[0] += int(mask.sum())
            acc[1] = max(acc[1], int(mask.sum()))
            acc[2] += 1
        for i, info in enumerate(infos):
            info["zone"] = None
            for idx, (zone_id, direction, _) in enumerate(self._zones):
                if masks[idx][i]:
                    info["zone"] = (zone_id, direction)
                    break

        # step 6: behaviors
        events = []
        for info in infos:
            state, point = info["state"], info["point"]
            age = ts - state["first"]
            info["alert"] = None
            info["dwell"] = None

            # stopped_vehicle
            if info["zone"] is not None and age >= STATIONARY_AGE_S:
                prev = _prev_position(state["hist"], ts, STATIONARY_AGE_S)
                if prev is not None and math.dist(prev[1], point) < 0.01 * diag:
                    if state["stationary_since"] is None:
                        state["stationary_since"] = ts
                else:
                    state["stationary_since"] = None
            else:
                state["stationary_since"] = None
            if state["stationary_since"] is not None:
                info["dwell"] = ts - state["stationary_since"]
                if info["dwell"] >= STOPPED_AFTER_S:
                    info["alert"] = "stopped_vehicle"
                    if not state["stopped"]:
                        state["stopped"] = True
                        events.append(self._track_event(
                            msg, info, "stopped_vehicle", info["zone"][0]))

            # wrong_way
            if info["zone"] is None or info["zone"][1] is None:
                state["wrong"] = 0
            else:
                prev = _prev_position(state["hist"], ts, 1.0)
                if prev is not None:
                    dx = point[0] - prev[1][0]
                    dy = point[1] - prev[1][1]
                    if math.hypot(dx, dy) >= 0.03 * diag:
                        heading = heading_deg(dx, dy)
                        if deviation_deg(heading, info["zone"][1]) > 135.0:
                            state["wrong"] += 1
                        else:
                            state["wrong"] = 0
                        if state["wrong"] >= WRONG_WAY_FRAMES:
                            info["alert"] = "wrong_way"
                            if not state["wrong_done"]:
                                state["wrong_done"] = True
                                events.append(self._track_event(
                                    msg, info, "wrong_way", info["zone"][0],
                                    metadata={"heading_deg": heading,
                                              "lane_deg": info["zone"][1]}))

            # class_unstable
            if age >= 2.0 and not state["unstable"]:
                recent = [c for _, c in state["classes"]]
                if class_changes(recent) >= 3:
                    state["unstable"] = True
                    events.append(self._track_event(
                        msg, info, "class_unstable",
                        info["zone"][0] if info["zone"] else None))

        # step 7: overlay
        overlay = {
            "camera_id": self.camera_id,
            "frame_seq": msg["frame_seq"],
            "timestamp": msg["timestamp"],
            "occupancy": {zone_id: int(mask.sum())
                          for (zone_id, _, _), mask in zip(self._zones, masks)},
            "tracks": [],
        }
        self._last_frame_ts = ts
        self._last_frame_seq = msg["frame_seq"]
        for info in infos:
            x1, y1, x2, y2 = info["clock"]
            alert = info["alert"]
            if info["state"]["wrong"] >= WRONG_WAY_FRAMES:
                alert = "wrong_way"
            elif info["dwell"] is not None and info["dwell"] >= STOPPED_AFTER_S:
                alert = "stopped_vehicle"
            overlay["tracks"].append({
                "track_id": info["tid"],
                "x1": x1 / w, "y1": y1 / h, "x2": x2 / w, "y2": y2 / h,
                "conf": info["conf"],
                "class_name": CLASS_NAMES.get(info["cls"], str(info["cls"])),
                "speed_kmh": info["speed"],
                "dwell_seconds": info["dwell"],
                "alert": alert,
            })
        return events, overlay

    def _speed(self, state: dict, ts: float, point) -> float | None:
        if self._homography is None:
            return None
        prev = _prev_position(state["hist"], ts, 1.0)
        if prev is not None:
            dt = ts - prev[0]
            p0 = project(self._homography, prev[1])
            p1 = project(self._homography, point)
            sample = speed_sample(math.dist(p0, p1), dt)
            if sample is not None:
                state["samples"].append(sample)
        return median_speed(state["samples"])

    def _count(self, info: dict, line_id: str, in_in: bool, in_out: bool) -> None:
        name = CLASS_NAMES.get(info["cls"], str(info["cls"]))
        row = self._counts.setdefault((line_id, name),
                                      {"in": 0, "out": 0, "speed_sum": 0.0, "speed_n": 0})
        if in_in:
            row["in"] += 1
        if in_out:
            row["out"] += 1
        if info["speed"] is not None:
            row["speed_sum"] += info["speed"]
            row["speed_n"] += 1

    def _track_event(self, msg, info, event_type, zone_id, metadata=None):
        x1, y1, x2, y2 = info["clock"]
        w, h = msg["frame_w"], msg["frame_h"]
        return {
            "id": str(uuid.uuid4()),
            "time": msg["timestamp"],
            "frame_seq": msg["frame_seq"],
            "event_type": event_type,
            "zone_id": zone_id,
            "track_id": info["tid"],
            "vehicle_class": CLASS_NAMES.get(info["cls"], str(info["cls"])),
            "speed_kmh": info["speed"],
            "dwell_seconds": info["dwell"],
            "bbox": {"x1": x1 / w, "y1": y1 / h, "x2": x2 / w, "y2": y2 / h},
            "metadata": metadata or {},
        }

    # ---------- window ----------

    def _message(self, window_start_iso, counts=None, occupancy=None, events=None):
        return {
            "camera_id": self.camera_id,
            "window_start": window_start_iso,
            "counts": counts or [],
            "occupancy": occupancy or [],
            "events": events or [],
        }

    def flush(self) -> list[tuple[str, dict]]:
        """Close the open window (if it has frames) and return its message."""
        if self._window_start is None or not self._occ:
            self._window_start = None
            self._occ = {}
            return []

        counts = [
            {"line_id": line_id, "vehicle_class": name,
             "in_count": row["in"], "out_count": row["out"],
             "speed_sum": row["speed_sum"], "speed_n": row["speed_n"]}
            for (line_id, name), row in self._counts.items()
            if row["in"] + row["out"] > 0
        ]
        occupancy = []
        events = []
        for zone_id, (total, peak, frames) in self._occ.items():
            avg = total / frames
            occupancy.append({"zone_id": zone_id,
                              "occupancy_avg": avg, "occupancy_max": peak})
            history = self._occ_history.setdefault(zone_id, [])
            if congestion_spike(history, avg):
                last = self._last_spike.get(zone_id)
                if last is None or self._last_frame_ts - last >= CONGESTION_COOLDOWN_S:
                    self._last_spike[zone_id] = self._last_frame_ts
                    mean = float(np.mean(history[-CONGESTION_WINDOWS:]))
                    std = float(np.std(history[-CONGESTION_WINDOWS:], ddof=0))
                    events.append({
                        "id": str(uuid.uuid4()),
                        "time": _iso(self._last_frame_ts),
                        "frame_seq": self._last_frame_seq,
                        "event_type": "congestion_spike",
                        "zone_id": zone_id,
                        "track_id": None,
                        "vehicle_class": None,
                        "speed_kmh": None,
                        "dwell_seconds": None,
                        "bbox": None,
                        "metadata": {"occupancy_avg": avg, "mean": mean, "std": std},
                    })
            history.append(avg)
            del history[:-CONGESTION_WINDOWS]

        window = self._message(_iso(self._window_start), counts, occupancy)
        out = [(f"analytics.{self.camera_id}", window)]
        for event in events:
            EVENTS.labels(self.camera_id, event["event_type"]).inc()
            out.append((f"analytics.{self.camera_id}", self._message(None, events=[event])))

        self._window_start = None
        self._occ = {}
        self._counts = {}
        return out
