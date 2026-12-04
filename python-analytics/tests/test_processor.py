"""CameraProcessor end-to-end with synthetic tracks: spec §6.4, §9.3.2-§9.3.6.

Tracker facts used (trackers 2.7.1, verified): a new object is unconfirmed
(tracker_id -1) on its first frame and confirmed from its second frame; boxes
and class_id are passed through unchanged.
"""
import copy

import pytest
from prometheus_client import REGISTRY

from conftest import DIAG, H, ROI_FULL, T0, W, Track, events, feed, frames, iso, overlays, parse_iso, windows


def metric(name, **labels):
    return REGISTRY.get_sample_value(name, labels) or 0.0


def roi(lines=None, zones=None, homography=None):
    r = copy.deepcopy(ROI_FULL)
    if lines is not None:
        r["lines"] = lines
    if zones is not None:
        r["zones"] = zones
    r["homography"] = homography
    return r


def zone(zid, poly=((0, 0), (1, 0), (1, 1), (0, 1)), direction=None):
    return {"id": zid, "polygon": [list(p) for p in poly], "direction_deg": direction}


LEFT = ((0, 0), (0.5, 0), (0.5, 1), (0, 1))
RIGHT = ((0.5, 0), (1, 0), (1, 1), (0.5, 1))
H_64x36 = {"src": [[0, 0], [1, 0], [1, 1], [0, 1]], "dst_m": [[0, 0], [64, 0], [64, 36], [0, 36]]}  # 0.05 m/px


def overlay_at(out, ts):
    want = iso(ts)
    (o,) = [o for o in overlays(out) if o["timestamp"] == want]
    return o


# ---------- §9.3.3 overlay ----------

def test_overlay_per_frame(proc, cam):
    msgs = frames(cam, T0, T0 + 1, [Track(T0, T0 + 10, 640, 300)])
    out = feed(proc, msgs)
    ovs = overlays(out)
    assert [s for s, _ in out if s.startswith("overlay.")] == [f"overlay.{cam}"] * len(msgs)
    assert [o["frame_seq"] for o in ovs] == [m["frame_seq"] for m in msgs]
    assert [o["timestamp"] for o in ovs] == [m["timestamp"] for m in msgs]
    assert all(o["camera_id"] == cam for o in ovs)

    assert ovs[0]["tracks"] == []            # unconfirmed track is never published
    assert ovs[0]["occupancy"] == {"Z1": 0}
    assert ovs[1]["occupancy"] == {"Z1": 1}
    (tr,) = ovs[1]["tracks"]
    box = msgs[1]["boxes"][0]
    assert tr["track_id"] >= 0
    for k in ("x1", "y1", "x2", "y2", "conf"):
        assert tr[k] == pytest.approx(box[k], abs=1e-6)
    assert tr["class_name"] == "car"
    assert tr["speed_kmh"] is None and tr["dwell_seconds"] is None and tr["alert"] is None


def test_empty_frames_still_publish_overlay(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 0.5, []))
    assert len(overlays(out)) == 4
    assert all(o["tracks"] == [] for o in overlays(out))


# ---------- §6.4 line direction, §9.3.6 counts ----------

@pytest.mark.parametrize("vy,swap,want_in,want_out", [
    (100, False, 0, 1),    # down across start=(0,.6) end=(1,.6) -> out
    (-100, False, 1, 0),   # up -> in
    (100, True, 1, 0),     # swapping start/end swaps in/out
    (-100, True, 0, 1),
])
def test_line_direction(proc, cam, vy, swap, want_in, want_out):
    line = {"id": "L1", "start": [0.0, 0.6], "end": [1.0, 0.6]}
    if swap:
        line["start"], line["end"] = line["end"], line["start"]
    cy0 = 300 if vy > 0 else 600
    msgs = frames(cam, T0, T0 + 10.125, [Track(T0, T0 + 3.5, 640, cy0, vy=vy)], roi=roi(lines=[line]))
    out = feed(proc, msgs)
    (win,) = windows(out)
    assert win["window_start"] == iso(T0)
    assert win["events"] == []
    assert win["counts"] == [{"line_id": "L1", "vehicle_class": "car", "in_count": want_in,
                              "out_count": want_out, "speed_sum": 0, "speed_n": 0}]


def test_counts_use_track_class(proc, cam):
    # 2 truck frames at the start, then car: majority of the last 10 entries is car at crossing time
    tr = Track(T0, T0 + 3.5, 640, 300, vy=100, cls=lambda i: 7 if i < 2 else 2)
    out = feed(proc, frames(cam, T0, T0 + 10.125, [tr]))
    (win,) = windows(out)
    assert [(c["vehicle_class"], c["out_count"]) for c in win["counts"]] == [("car", 1)]


def test_no_crossing_no_count_rows(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 10.125, [Track(T0, T0 + 10, 640, 200)]))
    (win,) = windows(out)
    assert win["counts"] == []


# ---------- §9.3.3 step 5, §9.3.6 occupancy ----------

def test_occupancy_all_zones(proc, cam):
    r = roi(zones=[zone("Z1", LEFT), zone("Z2", RIGHT), zone("Z3", ((0, 0), (1, 0), (1, 0.1), (0, 0.1)))])
    tracks = [Track(T0, T0 + 20, x, 500) for x in (150, 300, 450, 900)]
    out = feed(proc, frames(cam, T0, T0 + 10.125, tracks, roi=r))
    occ5 = overlay_at(out, T0 + 5)["occupancy"]
    assert (occ5["Z1"], occ5["Z2"]) == (3, 1)
    (win,) = windows(out)
    occ = {o["zone_id"]: o for o in win["occupancy"]}
    assert set(occ) == {"Z1", "Z2", "Z3"}                 # zero-occupancy zones included
    assert occ["Z1"]["occupancy_max"] == 3
    assert occ["Z1"]["occupancy_avg"] == pytest.approx(3 * 79 / 80, abs=0.05)
    assert occ["Z2"]["occupancy_max"] == 1
    assert occ["Z3"] == {"zone_id": "Z3", "occupancy_avg": 0, "occupancy_max": 0}


def test_window_boundary_frame_belongs_to_new_window(proc, cam):
    # car present in every frame of [T0, T0+10) and gone from T0+10.0 on
    out = feed(proc, frames(cam, T0, T0 + 20.125, [Track(T0, T0 + 10, 640, 500)]))
    w1, w2 = windows(out)
    assert w1["window_start"] == iso(T0) and w2["window_start"] == iso(T0 + 10)
    (o1,) = w1["occupancy"]
    assert o1["occupancy_max"] == 1
    assert o1["occupancy_avg"] == pytest.approx(79 / 80)   # 80 frames, first unconfirmed; T0+10.0 excluded
    (o2,) = w2["occupancy"]
    assert o2["occupancy_avg"] == 0 and o2["occupancy_max"] == 0


def test_window_closes_only_on_new_window(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 10, [Track(T0, T0 + 10, 640, 500)]))  # up to T0+9.875
    assert windows(out) == []
    flushed = proc.flush()
    (win,) = windows(flushed)
    assert win["window_start"] == iso(T0)
    assert proc.flush() == []


# ---------- §9.3.2 resets, duplicates, roi changes ----------

STATIONARY = [Track(T0, T0 + 100, 640, 500)]


def test_reset_on_seq_regression(proc, cam):
    before = metric("analytics_resets_total", camera_id=cam, reason="seq")
    feed(proc, frames(cam, T0, T0 + 5, STATIONARY))
    out = feed(proc, frames(cam, T0 + 5, T0 + 5.125, STATIONARY, seq0=0))
    (win,) = windows(out)                                   # open window flushed
    assert win["window_start"] == iso(T0)
    assert [o["frame_seq"] for o in overlays(out)] == [0]   # the frame itself is processed
    assert metric("analytics_resets_total", camera_id=cam, reason="seq") == before + 1


@pytest.mark.parametrize("gap,want_reset", [(3.625, True), (3.0, False)])
def test_reset_on_timestamp_gap(proc, cam, gap, want_reset):
    before = metric("analytics_resets_total", camera_id=cam, reason="gap")
    first = frames(cam, T0, T0 + 5, STATIONARY)                       # last frame at T0+4.875
    feed(proc, first)
    nxt = frames(cam, T0 + 4.875 + gap, T0 + 5 + gap, STATIONARY, seq0=len(first))
    out = feed(proc, nxt)
    assert len(windows(out)) == (1 if want_reset else 0)
    assert metric("analytics_resets_total", camera_id=cam, reason="gap") == before + (1 if want_reset else 0)


@pytest.mark.parametrize("change", [{"fps": 10}, {"frame_w": 1920}, {"frame_h": 1080}])
def test_reset_on_params_change(proc, cam, change):
    before = metric("analytics_resets_total", camera_id=cam, reason="params")
    first = frames(cam, T0, T0 + 5, STATIONARY)
    feed(proc, first)
    (m,) = frames(cam, T0 + 5, T0 + 5.125, STATIONARY, seq0=len(first))
    m.update(change)
    out = proc.process(m)
    assert len(windows(out)) == 1
    assert metric("analytics_resets_total", camera_id=cam, reason="params") == before + 1


def test_duplicate_frame_dropped(proc, cam):
    before = metric("analytics_frames_dropped_total", camera_id=cam, reason="duplicate")
    resets_before = sum(metric("analytics_resets_total", camera_id=cam, reason=r) for r in ("seq", "gap", "params"))
    msgs = frames(cam, T0, T0 + 2, STATIONARY)
    feed(proc, msgs)
    assert proc.process(copy.deepcopy(msgs[-1])) == []
    assert metric("analytics_frames_dropped_total", camera_id=cam, reason="duplicate") == before + 1
    assert sum(metric("analytics_resets_total", camera_id=cam, reason=r) for r in ("seq", "gap", "params")) == resets_before


@pytest.mark.parametrize("new_lines,want_counts", [
    ([{"id": "L1", "start": [0.0, 0.6], "end": [1.0, 0.6]}, {"id": "L2", "start": [0.5, 0], "end": [0.5, 1]}],
     [("L1", 0, 1)]),                                   # L1 still exists -> its running count kept
    ([{"id": "L9", "start": [0.0, 0.6], "end": [1.0, 0.6]}], []),   # L1 removed -> its count dropped
])
def test_roi_change_keeps_counts_of_existing_ids(proc, cam, new_lines, want_counts):
    msgs = frames(cam, T0, T0 + 10.125, [Track(T0, T0 + 3.5, 640, 300, vy=100)])
    for m in msgs:
        if parse_iso(m["timestamp"]) >= T0 + 5:
            m["roi_config"]["lines"] = copy.deepcopy(new_lines)
    out = feed(proc, msgs)
    (win,) = windows(out)
    assert [(c["line_id"], c["in_count"], c["out_count"]) for c in win["counts"]] == want_counts


# ---------- §9.3.5 stopped_vehicle ----------

def test_stopped_vehicle(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 40, [Track(T0, T0 + 40, 640, 500)]))
    (ev,) = events(out, "stopped_vehicle")                 # once per track
    assert T0 + 33.0 <= parse_iso(ev["time"]) <= T0 + 33.5
    assert 30 <= ev["dwell_seconds"] < 30.25
    assert ev["zone_id"] == "Z1" and ev["vehicle_class"] == "car" and ev["speed_kmh"] is None
    assert ev["bbox"]["x1"] == pytest.approx(610 / W, abs=1e-6)
    assert ev["bbox"]["y2"] == pytest.approx(530 / H, abs=1e-6)
    (ov_track,) = overlay_at(out, T0 + 35)["tracks"]
    assert ev["track_id"] == ov_track["track_id"]
    assert ov_track["alert"] == "stopped_vehicle"
    assert ov_track["dwell_seconds"] == pytest.approx(35 - 3.125, abs=0.25)
    (early,) = overlay_at(out, T0 + 20)["tracks"]
    assert early["alert"] is None
    assert early["dwell_seconds"] == pytest.approx(20 - 3.125, abs=0.25)
    (young,) = overlay_at(out, T0 + 2)["tracks"]
    assert young["dwell_seconds"] is None                  # track age < 3 s


def test_stopped_vehicle_outside_zones(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 40, [Track(T0, T0 + 40, 1000, 500)], roi=roi(zones=[zone("Z1", LEFT)])))
    assert events(out, "stopped_vehicle") == []
    (tr,) = overlay_at(out, T0 + 35)["tracks"]
    assert tr["alert"] is None and tr["dwell_seconds"] is None


def test_moving_vehicle_not_stopped(proc, cam):
    # 20 px/s: 60 px per 3 s > 0.01 * diag (14.7 px)
    out = feed(proc, frames(cam, T0, T0 + 40, [Track(T0, T0 + 40, 100, 500, vx=20)]))
    assert events(out, "stopped_vehicle") == []


# ---------- §9.3.5 wrong_way ----------

def test_wrong_way(proc, cam):
    r = roi(zones=[zone("Z1", direction=90)])
    out = feed(proc, frames(cam, T0, T0 + 6, [Track(T0, T0 + 6, 640, 650, vy=-100)], roi=r))
    (ev,) = events(out, "wrong_way")                       # once per track
    # t-1s position is available from T0+0.625 (nearest entry T0+0.125 is within 0.5*1s, §9.3.4),
    # so the 5th consecutive deviating frame is T0+1.125
    assert parse_iso(ev["time"]) == pytest.approx(T0 + 1.125, abs=0.07)
    assert ev["zone_id"] == "Z1" and ev["vehicle_class"] == "car"
    assert ev["metadata"]["heading_deg"] == pytest.approx(270, abs=1)
    assert ev["metadata"]["lane_deg"] == 90
    (tr,) = overlay_at(out, T0 + 3)["tracks"]
    assert tr["alert"] == "wrong_way" and tr["track_id"] == ev["track_id"]
    (tr,) = overlay_at(out, T0 + 1)["tracks"]
    assert tr["alert"] is None


@pytest.mark.parametrize("name,zones,vy", [
    ("right way", [zone("Z1", direction=90)], 100),
    ("too slow", [zone("Z1", direction=90)], -0.025 * DIAG),   # < 0.03*diag per second
    ("no direction", [zone("Z1", direction=None)], -100),
    ("first zone wins (no direction)", [zone("Z1", direction=None), zone("Z2", direction=90)], -100),
])
def test_no_wrong_way(proc, cam, name, zones, vy):
    cy0 = 150 if vy > 0 else 650
    out = feed(proc, frames(cam, T0, T0 + 5, [Track(T0, T0 + 5, 640, cy0, vy=vy)], roi=roi(zones=zones)))
    assert events(out, "wrong_way") == []


def test_wrong_way_first_zone_wins(proc, cam):
    zones = [zone("Z2", direction=90), zone("Z1", direction=None)]
    out = feed(proc, frames(cam, T0, T0 + 5, [Track(T0, T0 + 5, 640, 650, vy=-100)], roi=roi(zones=zones)))
    (ev,) = events(out, "wrong_way")
    assert ev["zone_id"] == "Z2"


# ---------- §9.3.5 speed ----------

def test_speed_estimate(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 8, [Track(T0, T0 + 8, 100, 500, vx=100)], roi=roi(homography=H_64x36)))
    (tr,) = overlay_at(out, T0 + 4)["tracks"]
    assert tr["speed_kmh"] == pytest.approx(18.0, abs=0.3)     # 100 px/s * 0.05 m/px = 5 m/s
    (tr,) = overlay_at(out, T0 + 0.75)["tracks"]
    assert tr["speed_kmh"] is None                            # 2 samples (T0+0.625, T0+0.75) < 3


def test_no_speed_without_homography(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 8, [Track(T0, T0 + 8, 100, 500, vx=100)]))
    assert all(t["speed_kmh"] is None for o in overlays(out) for t in o["tracks"])


def test_speed_added_to_counts(proc, cam):
    msgs = frames(cam, T0, T0 + 10.125, [Track(T0, T0 + 4, 640, 250, vy=100)], roi=roi(homography=H_64x36))
    (win,) = windows(feed(proc, msgs))
    (c,) = win["counts"]
    assert (c["line_id"], c["out_count"], c["speed_n"]) == ("L1", 1, 1)
    assert c["speed_sum"] == pytest.approx(18.0, abs=0.3)


# ---------- §9.3.5 class_unstable ----------

def test_class_unstable(proc, cam):
    tr = Track(T0, T0 + 4, 640, 500, cls=lambda i: 2 if i % 2 == 0 else 7)
    out = feed(proc, frames(cam, T0, T0 + 4, [tr]))
    (ev,) = events(out, "class_unstable")                   # once per track
    assert T0 + 2.0 <= parse_iso(ev["time"]) <= T0 + 2.5     # age >= 2 s
    assert ev["vehicle_class"] in ("car", "truck")


def test_class_stable(proc, cam):
    out = feed(proc, frames(cam, T0, T0 + 4, [Track(T0, T0 + 4, 640, 500)]))
    assert events(out, "class_unstable") == []


# ---------- §9.3.5 congestion_spike, §9.3.6 ----------

def test_congestion_spike_with_cooldown(proc, cam):
    fps = 4  # trackers 2.7.1 never confirms tracks at frame_rate <= 2
    base = Track(T0, T0 + 1031, 200, 500)
    extra = [Track(T0 + 1000, T0 + 1031, x, 500) for x in (400, 600, 800, 1000)]
    msgs = frames(cam, T0, T0 + 1030 + 1 / fps, [base, *extra], fps=fps)   # last frame T0+1030.0
    out = feed(proc, msgs)
    evs = events(out, "congestion_spike")
    assert len(evs) == 1                                    # window T0+1010 also high: cooldown
    (ev,) = evs
    assert ev["zone_id"] == "Z1"
    assert ev["track_id"] is None and ev["vehicle_class"] is None and ev["bbox"] is None
    last = T0 + 1010 - 1 / fps                              # last frame of window T0+1000
    assert ev["frame_seq"] == round((last - T0) * fps)
    assert ev["time"] == iso(last)
    assert set(ev["metadata"]) == {"occupancy_avg", "mean", "std"}
    n = 10 * fps                                            # extra cars unconfirmed on their first frame
    assert ev["metadata"]["occupancy_avg"] == pytest.approx(1 + 4 * (n - 1) / n, abs=0.01)
    assert ev["metadata"]["occupancy_avg"] > ev["metadata"]["mean"] + 2 * ev["metadata"]["std"]


def test_event_messages_shape(proc, cam):
    r = roi(zones=[zone("Z1", direction=90)])
    out = feed(proc, frames(cam, T0, T0 + 6, [Track(T0, T0 + 6, 640, 650, vy=-100)], roi=r))
    msgs = [p for s, p in out if s == f"analytics.{cam}" and p["events"]]
    assert msgs
    for p in msgs:
        assert p["window_start"] is None and p["counts"] == [] and p["occupancy"] == []
        assert p["camera_id"] == cam
