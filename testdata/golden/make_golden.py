"""Regenerate testdata/golden from model.onnx (spec §9.1.1) and frame_0.

Usage (repo root):
  uv run --python 3.12 --with onnxruntime==1.32.0 --with numpy \
    python testdata/golden/make_golden.py model_repository/yolo_prod/1/model.onnx
"""
import hashlib
import json
import pathlib
import sys

import numpy as np
import onnxruntime as ort

ROOT = pathlib.Path(__file__).resolve().parents[2]
MODEL = pathlib.Path(sys.argv[1])
FRAME = ROOT / "testdata/semarang/frame_0_letterbox_640x640.rgb"
OUT = ROOT / "testdata/golden"

raw = FRAME.read_bytes()
x = np.frombuffer(raw, dtype=np.uint8).reshape(1, 640, 640, 3)
sess = ort.InferenceSession(str(MODEL), providers=["CPUExecutionProvider"])
assert [i.name for i in sess.get_inputs()] == ["images"]
(out,) = sess.run(["output0"], {"images": x})
assert out.shape == (1, 300, 6) and out.dtype == np.float32

np.save(OUT / "frame_0_output0.npy", out)
# Raw little-endian bytes exactly as Triton RawOutputContents[0] would carry them.
(OUT / "frame_0_output0.f32le").write_bytes(out.astype("<f4").tobytes())

# Expected post-process (spec §9.2.7 + §6.2, 1280x720: nw=640 nh=360 px=0 py=140),
# computed in float64 from the float32 rows.
NAMES = {1: "bicycle", 2: "car", 3: "motorcycle", 5: "bus", 7: "truck"}
nw, nh, px, py = 640, 360, 0, 140
clamp = lambda v: min(max(v, 0.0), 1.0)
expected = []
for x1, y1, x2, y2, conf, cls in out[0].astype(np.float64).tolist():
    if conf < 0.25:
        continue
    cid = int(round(cls))
    if cid not in NAMES:
        continue
    b = dict(x1=clamp((x1 - px) / nw), y1=clamp((y1 - py) / nh),
             x2=clamp((x2 - px) / nw), y2=clamp((y2 - py) / nh))
    if b["x2"] - b["x1"] <= 0 or b["y2"] - b["y1"] <= 0:
        continue
    expected.append({**b, "conf": conf, "class_id": cid, "class_name": NAMES[cid]})

meta = {
    "model_sha256": hashlib.sha256(MODEL.read_bytes()).hexdigest(),
    "input": "testdata/semarang/frame_0_letterbox_640x640.rgb",
    "input_sha256": hashlib.sha256(raw).hexdigest(),
    "onnxruntime": ort.__version__,
    "shape": list(out.shape),
    "output0": out[0].tolist(),
    "expected_detections": expected,
}
(OUT / "frame_0_output0.json").write_text(json.dumps(meta, indent=1) + "\n")
print(len(expected), "expected detections;", [d["class_name"] for d in expected])
