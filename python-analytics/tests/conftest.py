"""Synthetic detections.<camera_id> streams for CameraProcessor tests."""
import copy
import math
import uuid
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Callable

import pytest

from analytics_worker.processor import CameraProcessor

W, H = 1280, 720
T0 = datetime(2026, 12, 4, 7, 55, 20, tzinfo=timezone.utc).timestamp()  # multiple of 10 s
DIAG = math.hypot(W, H)

ROI_FULL = {  # one full-frame zone, no direction, horizontal line at y=0.6
    "lines": [{"id": "L1", "start": [0.0, 0.6], "end": [1.0, 0.6]}],
    "zones": [{"id": "Z1", "polygon": [[0, 0], [1, 0], [1, 1], [0, 1]], "direction_deg": None}],
    "homography": None,
}


def iso(ts: float) -> str:
    ms = round(ts * 1000)
    return datetime.fromtimestamp(ms // 1000, timezone.utc).strftime("%Y-%m-%dT%H:%M:%S") + f".{ms % 1000:03d}Z"


def parse_iso(s: str) -> float:
    return datetime.strptime(s, "%Y-%m-%dT%H:%M:%S.%fZ").replace(tzinfo=timezone.utc).timestamp()


@dataclass
class Track:
    """A synthetic vehicle: pixel centre moves at (vx, vy) px/s from t_from, present in [t_from, t_to)."""
    t_from: float
    t_to: float
    cx: float
    cy: float
    vx: float = 0.0
    vy: float = 0.0
    w: float = 60.0
    h: float = 60.0
    cls: int | Callable[[int], int] = 2  # class id or f(frame_index_since_t_from)
    conf: float = 0.9

    def box(self, t: float, i: int) -> dict | None:
        if not (self.t_from <= t < self.t_to):
            return None
        dt = t - self.t_from
        cx, cy = self.cx + self.vx * dt, self.cy + self.vy * dt
        cls = self.cls(i) if callable(self.cls) else self.cls
        names = {1: "bicycle", 2: "car", 3: "motorcycle", 5: "bus", 7: "truck"}
        return {"x1": (cx - self.w / 2) / W, "y1": (cy - self.h / 2) / H,
                "x2": (cx + self.w / 2) / W, "y2": (cy + self.h / 2) / H,
                "conf": self.conf, "class_id": cls, "class_name": names[cls]}


def frames(cam: str, t_start: float, t_end: float, tracks: list[Track], roi: dict = ROI_FULL,
           fps: int = 8, seq0: int = 0, w: int = W, h: int = H) -> list[dict]:
    """detections messages at t_start + k/fps for t < t_end, seq increasing from seq0."""
    out = []
    n = round((t_end - t_start) * fps)
    for k in range(n):
        t = t_start + k / fps
        boxes = []
        for tr in tracks:
            b = tr.box(t, round((t - tr.t_from) * fps))
            if b is not None:
                boxes.append(b)
        out.append({"camera_id": cam, "frame_seq": seq0 + k, "timestamp": iso(t), "fps": fps,
                    "frame_w": w, "frame_h": h, "roi_config": copy.deepcopy(roi), "boxes": boxes})
    return out


def feed(proc: CameraProcessor, msgs: list[dict]) -> list[tuple[str, dict]]:
    out = []
    for m in msgs:
        out.extend(proc.process(m))
    return out


def overlays(out):
    return [p for s, p in out if s.startswith("overlay.")]


def windows(out):
    return [p for s, p in out if s.startswith("analytics.") and p["window_start"] is not None]


def events(out, event_type=None):
    evs = [e for s, p in out if s.startswith("analytics.") and p["window_start"] is None for e in p["events"]]
    return [e for e in evs if event_type is None or e["event_type"] == event_type]


@pytest.fixture
def cam():
    return str(uuid.uuid4())


@pytest.fixture
def proc(cam):
    return CameraProcessor(cam)
