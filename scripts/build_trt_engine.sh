#!/usr/bin/env bash
set -euo pipefail
IMAGE="nvcr.io/nvidia/tritonserver:26.04-py3"
DIR="$(cd "$(dirname "$0")/.." && pwd)/model_repository/yolo_prod/1"
docker run --rm --gpus all -v "$DIR:/models" "$IMAGE" \
  /usr/src/tensorrt/bin/trtexec \
    --onnx=/models/model.onnx \
    --saveEngine=/models/model.plan \
    --fp16 \
    --minShapes=images:1x640x640x3 \
    --optShapes=images:2x640x640x3 \
    --maxShapes=images:4x640x640x3 \
    --memPoolSize=workspace:1024M
