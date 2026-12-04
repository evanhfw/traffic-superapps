.PHONY: up down logs export-model build-engine gen-proto

up:
	docker compose up -d --build

down:
	docker compose down

logs:
	docker compose logs -f

export-model:
	docker run --rm -v "$(CURDIR)/scripts/export:/w" -w /w \
	  -e UV_PROJECT_ENVIRONMENT=/opt/venv -e UV_LINK_MODE=copy \
	  python:3.12-slim-trixie sh -c '\
	    apt-get update -qq && apt-get install -y -qq libglib2.0-0 libgl1 >/dev/null && \
	    pip install -q uv && uv sync -q && uv run python export_onnx.py yolo26s.pt model.onnx'
	cp scripts/export/model.onnx model_repository/yolo_prod/1/model.onnx

build-engine:
	bash scripts/build_trt_engine.sh

gen-proto:
	git clone --depth 1 --branch r26.04 https://github.com/triton-inference-server/common.git /tmp/triton-common
	cd go-core && P=traffic/go-core/internal/inference/tritonpb && protoc -I /tmp/triton-common/protobuf \
	  --go_out=internal/inference/tritonpb --go_opt=paths=source_relative \
	  --go_opt=Mgrpc_service.proto=$$P --go_opt=Mmodel_config.proto=$$P --go_opt=Mhealth.proto=$$P \
	  --go-grpc_out=internal/inference/tritonpb --go-grpc_opt=paths=source_relative \
	  --go-grpc_opt=Mgrpc_service.proto=$$P --go-grpc_opt=Mmodel_config.proto=$$P --go-grpc_opt=Mhealth.proto=$$P \
	  grpc_service.proto model_config.proto
