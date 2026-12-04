# AGENTS.md — working state (not a spec)

**tech-specs.md is the only source of truth.** Read it first (all of it, or the cited
sections). On any conflict, tech-specs.md wins and you must ask the human instead of
guessing. Never edit tech-specs.md, tests, or testdata to make something pass.

Last updated: 2026-12-04. User-facing overview, ports and endpoints: `README.md`.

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

## Tahap 0 and 1: proven on 2026-12-04 (this machine IS the target workstation, via WSL2)

- `model.onnx` exported; `model.plan` built; latencies in `docs/benchmarks.md` (batch 4 mean 16.2 ms).
- Triton `yolo_prod` READY (ready=200); Prometheus targets triton/seaweedfs/nats/postgres UP;
  both Grafana datasources OK; tables and 5-minute views present. §15.3 suites green in docker.

## Tahap 2 backend: verified on 2026-12-04

- go-core Tahap 2 wiring runs end to end with the registered Semarang camera (ingest_up=1,
  about 8 fps, rows growing, WebSocket overlay and /hls proxied through nginx on :8080).
  `go test ./...` green with the image's static ffmpeg.
- `frontend/` is a plain Tahap 2 UI served by nginx-unprivileged; the human will redesign it.
- Image deviation from §3 (human decision, smallest images): go-core = distroless/static +
  static ffmpeg/ffprobe 7.1.5 built from the signed source release (rawvideo and ffprobe
  JSON identical to Debian trixie 7.1.5 on Semarang and synthetic H.264/HEVC samples);
  python-analytics = distroless/cc; frontend runtime = nginx-unprivileged alpine-slim.
  No shell or curl in go-core: the healthcheck is `server healthcheck`.
- A new codec, container or filter needs a matching `--enable-*` in `go-core/Dockerfile`.

## Open

- Human: 5-minute overlay check in a browser at http://127.0.0.1:8080 (gates Tahap 3).
  Reported by the human: overlay "sometimes shows, sometimes disappears". Headless Chrome,
  180 s: no boxes for the first ~21 s after load (player ~26 s behind live, the socket has no
  replay); afterwards 313/313 samples matched a packet. Not reproduced beyond that; per-vehicle
  detection/tracking dropouts and background-tab behaviour were not checked.
- Triton vs ONNX Runtime on a Ring frame (§12 Tahap 2.5): passed (9/9 boxes, 0.055 px).
- `tech-specs.md` §3 / §9.3.9 still describe the old base images; only the human edits it.
- Later stages (§12 Tahap 3+): storage, remaining REST API, full UI, Grafana dashboard JSONs.

## Spec gaps to ask the human before Tahap 3

- One unwritable analytics message fails its whole batch; after MaxDeliver=10 redelivery stops.
- An upstream media sequence reset stalls the fetcher until a pipeline restart.
- Frames dropped from a full queue still consume `frame_seq` (§8.2 says no gaps).
- Python behaviors (Tahap 4) already run; `class_unstable` volume looks high.
- HTTP shutdown (10 s) equals Docker's default stop grace; no `stop_grace_period` in compose.

## Local environment quirks

- Workstation (NixOS on WSL2): Docker + NVIDIA CDI are configured in `/etc/nixos/configuration.nix`.
  Use `sg docker -c '...'` if the shell lacks the docker group. No host Go/ffmpeg: use containers.
- The bullet about host nix-store ffmpeg below applies to the NixOS dev laptop only.
- Canonical test commands are §15.3 (docker `golang:1.27-trixie` + ffmpeg,
  `python:3.12-slim-trixie` + libgl1/libglib2.0-0/libxcb1). Use them when in doubt.
- On this host only: ffmpeg 7.1.5 lives in the nix store; prepend its `bin` to PATH and
  its `-lib/lib` to LD_LIBRARY_PATH for the decode test and the Python venv
  (cv2 needs glib). Ask the human for current store paths; do not hardcode them in code.
- Text stored in the repo (logs, comments, identifiers) is English (§0.7).

## Known gaps / gotchas

- Empty slices in domain messages must be initialized to non-nil or they marshal as
  `null`; contracts require `[]`.
- Agents share one git worktree (no per-agent worktrees). Keep file ownership disjoint.
- `deploy/seaweedfs/s3.json` and `.env` are git-ignored; only the `.example` files are
  committed. Secrets stay local.
