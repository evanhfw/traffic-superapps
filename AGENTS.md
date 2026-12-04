# AGENTS.md — working state (not a spec)

**tech-specs.md is the only source of truth.** Read it first (all of it, or the cited
sections). On any conflict, tech-specs.md wins and you must ask the human instead of
guessing. Never edit tech-specs.md, tests, or testdata to make something pass.

Last updated: 2026-12-04. Working tree is uncommitted.

## Done and verified locally (no GPU) — 2026-12-04

- All §15 stubs implemented; signatures kept. Green:
  - `cd go-core && go test ./...` (6 packages; decode test needs ffmpeg 7.1.5 on PATH)
  - `python-analytics`: `pytest tests -q` → 102 passed
- `python-analytics/src/analytics_worker/main.py` + `Dockerfile` implemented.
  Smoke test against real NATS 2.15.3: overlay published per frame, SIGTERM flushes the
  open 10 s window to JetStream `analytics.*`, worker exits 0.
- Infra/config files created per spec: `docker-compose.yml`, `.env.example`, `Makefile`,
  `model_repository/yolo_prod/config.pbtxt`, `deploy/**`, `scripts/build_trt_engine.sh`.
  `docker compose config -q` exits 0.
- `model_repository/yolo_prod/1/model.onnx` (git-ignored) matches §9.1.1:
  `images uint8 [batch,640,640,3]` → `output0 float [batch,300,6]`; output on frame 0 is
  byte-identical to `testdata/golden/frame_0_output0.f32le` (max abs diff 0.0).

## Not done (blocked by GPU/workstation, see §12 Tahap 0–1)

- `model.plan`, Triton READY, V1–V5, latency benchmarks (`docs/benchmarks.md`).
- `go-core` service wiring: config, hls fetcher, frames, batcher, Triton client +
  generated `internal/inference/tritonpb` (protoc not installed on the dev laptop),
  broker, sink, storage, ws, REST API, `cmd/server/main.go`, Dockerfile.
- `frontend/**`, Grafana dashboard JSONs.

Do not start Tahap 2 code before Tahap 0/1 completion is proven (§0.5, §12).

## Local environment quirks (NixOS dev laptop; not the target workstation)

- Canonical test commands are §15.3 (docker `golang:1.27-trixie` + ffmpeg,
  `python:3.12-slim-trixie` + libgl1/libglib2.0-0/libxcb1). Use them when in doubt.
- On this host only: ffmpeg 7.1.5 lives in the nix store; prepend its `bin` to PATH and
  its `-lib/lib` to LD_LIBRARY_PATH for the decode test and the Python venv
  (cv2 needs glib). Ask the human for current store paths; do not hardcode them in code.
- Text stored in the repo (logs, comments, identifiers) is English (§0.7).

## Known gaps / gotchas

- `docker-compose.yml` healthchecks call `curl`; the `debian:trixie-slim` go-core runtime
  from §3 has no `curl` yet — add it in `go-core/Dockerfile` (or use an equivalent probe).
- Empty slices in domain messages must be initialized to non-nil or they marshal as
  `null`; contracts require `[]`.
- Agents share one git worktree (no per-agent worktrees). Keep file ownership disjoint.
- `deploy/seaweedfs/s3.json` and `.env` are git-ignored; only the `.example` files are
  committed. Secrets stay local.
