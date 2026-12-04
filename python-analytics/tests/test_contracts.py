"""Contracts (spec §8): the example payloads in testdata/contracts parse, and
CameraProcessor emits payloads with exactly the same structure."""
import json
import pathlib
import re

from analytics_worker.processor import CameraProcessor
from conftest import T0, Track, events, feed, frames, overlays, windows

CONTRACTS = pathlib.Path(__file__).resolve().parents[2] / "testdata" / "contracts"
ISO_MS = re.compile(r"^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$")


def load(name):
    return json.loads((CONTRACTS / name).read_text())


def test_processes_contract_detections():
    msg = load("detections.json")
    out = CameraProcessor(msg["camera_id"]).process(msg)
    (ov,) = overlays(out)
    assert set(ov) == set(load("overlay.json"))
    assert ov["camera_id"] == msg["camera_id"] and ov["frame_seq"] == msg["frame_seq"]
    assert ov["timestamp"] == msg["timestamp"]
    json.dumps(out)


def test_output_structure_matches_contracts(proc, cam):
    roi = load("roi_config.json")      # Z1 dir 90 (left half), Z2 dir 270 (right half), L1 at y=0.6
    # moving up in Z1 (lane goes down): crosses L1 (in) and is wrong-way
    out = feed(proc, frames(cam, T0, T0 + 10.125, [Track(T0, T0 + 6, 300, 650, vy=-100)], roi=roi))
    json.dumps(out)

    ov_c, an_c = load("overlay.json"), load("analytics.json")
    ovs = [o for o in overlays(out) if o["tracks"]]
    assert ovs
    for o in overlays(out):
        assert set(o) == set(ov_c)
        assert ISO_MS.match(o["timestamp"])
    assert set(ovs[0]["tracks"][0]) == set(ov_c["tracks"][0])

    (win,) = windows(out)
    assert set(win) == set(an_c)
    assert ISO_MS.match(win["window_start"])
    assert win["counts"] and set(win["counts"][0]) == set(an_c["counts"][0])
    assert {o["zone_id"] for o in win["occupancy"]} == {"Z1", "Z2"}
    assert set(win["occupancy"][0]) == set(an_c["occupancy"][0])

    (ev,) = events(out, "wrong_way")
    assert set(ev) == set(an_c["events"][0])
    assert set(ev["bbox"]) == set(an_c["events"][0]["bbox"])
    assert ISO_MS.match(ev["time"])
    assert re.match(r"^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$", ev["id"])  # uuid4
