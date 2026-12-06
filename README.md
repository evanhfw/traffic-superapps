# traffic-superapps

[![ci](https://github.com/evanhfw/traffic-superapps/actions/workflows/ci.yml/badge.svg)](https://github.com/evanhfw/traffic-superapps/actions/workflows/ci.yml)

Real-time vehicle analytics on public CCTV (HLS) streams. YOLO26s runs on NVIDIA Triton
(TensorRT FP16), ByteTrack tracks vehicles, and a live bounding-box overlay is synced to the
video in the browser. Counts, zone occupancy and events go to TimescaleDB.

![Live overlay: YOLO26s detections with ByteTrack IDs on a public Semarang CCTV stream](docs/images/overlay.png)

**Highlights**

* **Polyglot pipeline:** Go for ingest, decode, batching and API; Python for tracking and
  behavior analytics; React for the UI. Services talk over NATS and JetStream.
* **Fast GPU inference:** TensorRT FP16 engine, batch 4 in 16.2 ms mean
  (253 frames/s) on a GTX 1660 SUPER. Triton output verified against ONNX Runtime (9/9 boxes,
  0.055 px max difference).
* **Overlay synced to video:** the browser plays a Go-rewritten HLS playlist and matches each
  overlay packet to the frame being shown, so boxes stay aligned despite player latency.
* **Spec-driven, test-first:** one specification ([`tech-specs.md`](tech-specs.md), in
  Indonesian) and a TDD suite with golden files (letterbox maths, Triton output, contracts).
* **Small, locked-down images:** go-core 51 MB (distroless, static ffmpeg built from the signed
  source), frontend 21.6 MB, no shell in the Go and Python runtimes.
* **Observability built in:** Prometheus, Grafana, NATS, Postgres and SeaweedFS exporters.

## Status

| Stage (spec §12) | State |
|---|---|
| 0: GPU engine build | done, see [`docs/benchmarks.md`](docs/benchmarks.md) |
| 1: infrastructure | done |
| 2: one camera end to end | backend verified; final 5-minute browser check by a human is open |
| 3: second camera, full API, resilience | not started |
| 4: zones and behaviors, snapshots, hard examples | not started (the Python behaviors already run) |
| 5: full UI and dashboards | not started |

## Architecture

```text
public HLS ──> go-core ──ffmpeg──> frames ──batch──> triton-server (YOLO26s, TensorRT)
                 │                                        │
                 │<──────────── detections ───────────────┘
                 ├── NATS detections.<id> ──> python-analytics (ByteTrack, lines, zones)
                 │<── NATS overlay.<id> ─────────┤
                 │<── JetStream analytics.<id> ──┘ ──> go-core DB sink ──> timescaledb
                 └── /hls + /ws/overlay ──> frontend (nginx) ──> browser
```

* `go-core` (Go): downloads the stream, decodes each segment, batches frames to Triton,
  serves its own HLS playlist, the overlay WebSocket and the REST API, writes to the database.
* `python-analytics`: tracking, line counts, zone occupancy, events, 10-second windows.
* `frontend` (React + Vite): plain Tahap 2 UI, meant to be redesigned. Matching and layout
  logic is in `frontend/src/lib/overlay.ts`, separate from presentation.
* Supporting: Triton, NATS, TimescaleDB, SeaweedFS (S3), Prometheus, Grafana, two exporters.

## What is exposed

All host ports bind to `127.0.0.1` only.

| URL / port | Service | Content |
|---|---|---|
| http://127.0.0.1:8080 | frontend | live players; proxies `/api`, `/hls`, `/files`, `/ws` to go-core |
| http://127.0.0.1:8090 | go-core | API, see below |
| http://127.0.0.1:3000 | Grafana | user `admin`, password `GRAFANA_ADMIN_PASSWORD`; datasources only, no dashboards yet |
| http://127.0.0.1:9090 | Prometheus | metrics and targets |
| 127.0.0.1:5432 | TimescaleDB | database `traffic`, user `traffic` |

Internal only (compose network): Triton 8000/8001/8002, NATS 4222/8222, SeaweedFS 8333/9327,
python-analytics metrics 9100, exporters 7777/9187.

### go-core endpoints available now

| Method and path | Auth | Description |
|---|---|---|
| `POST /api/cameras` | `Authorization: Bearer $API_TOKEN` | validate and add a camera (max 2 active) |
| `GET /api/cameras` | none | active cameras with `status` |
| `GET /hls/{id}/index.m3u8`, `/hls/{id}/init/{n}.mp4`, `/hls/{id}/seg/{seq}.{ext}` | none | browser HLS |
| `GET /ws/overlay/{id}` | same Origin | overlay messages (spec §8.3) |
| `GET /healthz` | none | 200 when DB, NATS and Triton are reachable |
| `GET /metrics` | none | Prometheus metrics |

The other endpoints of spec §9.2.2 (detail, `PATCH`, `DELETE`, stats, events, thumbnails,
hard examples, `/files`) are not implemented yet.

Data tables: `cameras`, `traffic_counts`, `zone_occupancy`, `traffic_events`, and the views
`traffic_counts_5m`, `zone_occupancy_5m`.

## Tech stack

| Area | Tools |
|---|---|
| Ingest and API | Go, ffmpeg 7.1.5, gRPC, WebSocket |
| Inference | NVIDIA Triton 26.04, TensorRT, YOLO26s |
| Analytics | Python 3.12, ByteTrack (supervision), NumPy, pytest |
| Messaging | NATS with JetStream |
| Storage | TimescaleDB (continuous aggregates), SeaweedFS (S3) |
| Frontend | React, TypeScript, Vite, nginx |
| Ops | Docker Compose, Prometheus, Grafana |

## Repository layout

```text
go-core/             Go service: ingest, decode, batching, HLS proxy, WebSocket, REST, DB sink
python-analytics/    Tracking, line counts, zones, events, 10 s windows
frontend/            React UI and overlay matching logic
model_repository/    Triton model config (model.onnx / model.plan are generated)
deploy/              Postgres schema, Prometheus, Grafana, SeaweedFS config
scripts/             ONNX export, TensorRT engine build
testdata/            Golden files, contracts, sample stream
docs/                Benchmarks, GPU setup
```

## Requirements

* NVIDIA GPU with compute capability 7.5 or newer, driver 580 or newer (tested: GTX 1660 SUPER).
* Docker with Compose and GPU support (`docker run --gpus all ...` must work).

## First run

```bash
cp .env.example .env                       # replace every change-me value
cp deploy/seaweedfs/s3.json.example deploy/seaweedfs/s3.json   # same S3 keys as .env
mkdir -p model_repository/yolo_prod/1
make export-model                          # model.onnx (CPU)
make build-engine                          # model.plan, valid only for this GPU and Triton version
make up
```

Add a camera:

```bash
set -a; . ./.env; set +a
curl -X POST http://127.0.0.1:8090/api/cameras \
  -H "Authorization: Bearer $API_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Semarang","stream_url":"https://livepantau.semarangkota.go.id/0cb2c211-3639-41b9-80e5-6eb2315af128/index.m3u8"}'
```

Then open http://127.0.0.1:8080. **Boxes appear about 20-25 seconds after the page loads**:
the player runs about 26 s behind the live edge, and the overlay socket only delivers
messages published after it connects.

`make logs` follows logs, `make down` stops the stack. `docker compose down -v` also deletes
all data.

## Tests

See spec §15.3. Go tests need ffmpeg 7.1.5; integration tests skip unless
`TEST_DATABASE_URL`, `TEST_NATS_URL` or `NATS_URL` are set (use `-p 1`, and not while the
services are processing live data). Frontend: `cd frontend && npm test && npm run build`.

## Images

Smaller than the base images fixed in spec §3 (deliberate deviation):

| Image | Runtime base | Size on disk |
|---|---|---|
| go-core | distroless/static + static ffmpeg/ffprobe 7.1.5 | 51 MB |
| python-analytics | distroless/cc | 1.02 GB |
| frontend | nginx-unprivileged alpine-slim | 21.6 MB |

Base images are pinned by digest and ffmpeg by checksum, so security updates are manual.
The minimal ffmpeg supports only H.264/HEVC in fMP4 or MPEG-TS; anything else needs a matching
`--enable-*` in `go-core/Dockerfile`. There is no shell in go-core or python-analytics.

## Development environment

The reference workstation is NixOS on WSL2 with a GTX 1660 SUPER. The GPU passthrough
configuration is in [`docs/nixos-wsl2-gpu.md`](docs/nixos-wsl2-gpu.md).

## License

[MIT](LICENSE)
