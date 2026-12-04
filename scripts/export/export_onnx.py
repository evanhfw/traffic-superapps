import sys
import onnx
from onnx import TensorProto, compose, helper
from ultralytics import YOLO

WEIGHTS = sys.argv[1] if len(sys.argv) > 1 else "yolo26s.pt"
OUT = sys.argv[2] if len(sys.argv) > 2 else "model.onnx"

# End-to-end (tanpa NMS eksternal), batch dinamis. nms=False WAJIB (F8).
core_path = YOLO(WEIGHTS).export(format="onnx", opset=17, imgsz=640, dynamic=True,
                                 nms=False, simplify=True, verbose=False)
core = onnx.load(core_path)

# Preprocessing di dalam graph: uint8 NHWC RGB -> float32 NCHW / 255.
pre = helper.make_graph(
    [helper.make_node("Cast", ["images_u8"], ["f"], to=TensorProto.FLOAT),
     helper.make_node("Div", ["f", "c255"], ["n"]),
     helper.make_node("Transpose", ["n"], ["images"], perm=[0, 3, 1, 2])],
    "preprocess",
    [helper.make_tensor_value_info("images_u8", TensorProto.UINT8, ["batch", 640, 640, 3])],
    [helper.make_tensor_value_info("images", TensorProto.FLOAT, ["batch", 3, 640, 640])],
    [helper.make_tensor("c255", TensorProto.FLOAT, [], [255.0])])
pre_m = helper.make_model(pre, opset_imports=core.opset_import, ir_version=core.ir_version)
merged = compose.merge_models(pre_m, core, io_map=[("images", "images")], prefix1="pre_")

# Nama input akhir tetap "images" (kontrak Triton).
for n in merged.graph.node:
    n.input[:] = ["images" if i == "pre_images_u8" else i for i in n.input]
merged.graph.input[0].name = "images"
onnx.checker.check_model(merged, full_check=True)
onnx.save(merged, OUT)
print("saved", OUT)
