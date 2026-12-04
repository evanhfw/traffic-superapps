# TECHNICAL SPECIFICATION: Real-Time Public CCTV Video Analytics Platform

## 1. Ringkasan Sistem & Target Infrastruktur
Sistem ini adalah *pipeline* analitik video *computer vision* terdistribusi untuk memproses aliran CCTV publik (`.m3u8` / HLS) secara *real-time* dengan latensi rendah, toleransi kegagalan tinggi (*fault-tolerant*), dan pemisahan tegas antara komputasi *stateless* (Go + Triton TensorRT) dan *stateful* (Python + TimescaleDB).

### Target Hardware Workstation
* **CPU:** AMD Ryzen 9 9900X (12 Cores / 24 Threads) — menangani seluruh *video decoding* FFmpeg, `go-core`, NATS, MinIO, dan database.
* **RAM:** 32 GB DDR5 — total alokasi seluruh stack Docker dikunci maksimal **~14–16 GB** agar host OS dan environment development tetap responsif.
* **GPU:** NVIDIA GTX 1660 Super (**6 GB VRAM**, arsitektur Turing / Compute Capability `7.5`).

### Aturan Ketat Alokasi Resource (Wajib Diterapkan di `docker-compose.yml`)
1. **CPU-Only FFmpeg:** Proses `ffmpeg` di `go-core` **WAJIB berjalan 100% di CPU** (dilarang menggunakan `-hwaccel cuda`) agar tidak memakan *overhead* CUDA context (~80 MB/kamera) dan menjaga 100% dari 6 GB VRAM tetap eksklusif untuk Triton.
2. **Single TensorRT FP16 Model:** NVIDIA Triton hanya memuat **1 model produksi (`yolo_prod`)** berformat **NVIDIA TensorRT (`model.plan`, FP16)** yang dikompilasi langsung di GPU target (GTX 1660 Super) untuk latensi inferensi terendah (~3–6 ms per batch).
3. **Hard Memory Limits (Total Budget ~15 GB dari 32 GB RAM):**
   * `go-core`: `mem_limit: 4g` dengan env `GOMEMLIMIT=3500MiB`.
   * `triton-server`: `mem_limit: 4g` dengan argumen `--pinned-memory-pool-byte-size=268435456` (256 MB) dan `--cuda-memory-pool-byte-size=0:1073741824` (1 GB).
   * `timescaledb`: `mem_limit: 4g` dengan tuning command `-c shared_buffers=1GB -c work_mem=32MB`.
   * `python-analytics`: Jalankan **2 replika** (`PARTITIONS="0,1"` dan `PARTITIONS="2,3"`), masing-masing `mem_limit: 1g`.
   * `nats`: `mem_limit: 512m` dengan batas keras stream `CV_DETECTIONS` `--storage=memory --max-age=10s --max-bytes=256MB`.
   * `minio`, `prometheus`, `grafana`: total `mem_limit` gabungan maksimal `2g`.

---

## 2. Arsitektur Tingkat Tinggi (Polyglot Microservices + Modular Monolith)

Sistem terdiri dari 7 layanan yang diorkestrasi melalui Docker Compose:
1. **`go-core` (Go Modular Monolith):** Menggabungkan REST API CRUD kamera + validasi `ffprobe`, *watchdog* & *subprocess* FFmpeg, *Latest-Frame-Wins Ring Buffer*, *Cross-Camera Dynamic Batcher* (`sync.Pool`), gRPC client ke Triton (`yolo_prod`), jembatan NATS (JetStream & Core), WebSocket Live Overlay Hub, *Async MinIO Uploader*, dan *Bulk DB Sink* ke TimescaleDB.
2. **`triton-server` (NVIDIA Triton Inference Server):** Server inferensi GPU terisolasi yang mengeksekusi **`yolo_prod`** menggunakan backend **TensorRT (`tensorrt_plan`)** melalui gRPC port `8001`.
3. **`nats` (NATS Server + JetStream):**
   * **JetStream (`Memory`, TTL 10s, Max 256 MB, 4 Partisi):** Menjamin urutan *frame* (*strict ordering*) per `camera_id` menuju `python-analytics` tanpa membebani disk dan tanpa menumpuk data basi.
   * **JetStream (`File`, WorkQueue):** Menjamin pengiriman andal (`Ack`) hasil agregasi analitik dari Python menuju *DB Sink* di `go-core`.
   * **NATS Core (Zero Persistence):** Memancarkan koordinat *tracking* secara *ephemeral* ke WebSocket Hub `go-core` untuk *overlay* browser.
4. **`python-analytics` (Stateless-IO Compute Worker — 2 Replika):** Service Python (`uv` + `asyncio` + `supervision`) yang menarik pesan deteksi dari 2 partisi per replika, menjalankan `ByteTrack`, `LineZone`, `PolygonZone`, serta deteksi perilaku kendaraan di memori tanpa koneksi langsung ke database.
5. **`timescaledb` (PostgreSQL 16 + TimescaleDB):** Menyimpan *registry* kamera, *hypertable* hitungan lalu lintas, peristiwa anomali/pelanggaran, serta *continuous aggregates* untuk analitik historis.
6. **`minio` (S3-Compatible Object Storage):** Menyimpan *hard-example frames* (bahan *active learning*), *snapshot* bukti kejadian, dan *thumbnail* terbaru tiap kamera (`latest.jpg`).
7. **`frontend` (React + Vite + TypeScript):** Dashboard *command center* yang memutar `.m3u8` asli via `hls.js` dengan *client-side* `<canvas>` *overlay* via WebSocket, editor ROI interaktif, grafik ECharts, dan galeri *active learning*.

### Alur Data End-to-End
```text
[Public .m3u8 URLs] ──────────────────────────────────────────────────────────────┐
       │ (HTTP Pull via FFmpeg CPU Decode -> 5 FPS, 640x640 MJPEG stdout)           │
       ▼                                                                            │
┌────────────────────────────────────────────────────────────────────────────┐      │
│ go-core (1 Go Modular Monolith, GOMEMLIMIT=3500MiB)                        │      │
│                                                                            │      │
│  [REST API CRUD] ──► [Orchestrator & FFmpeg Workers]                       │      │
│                            │ (Latest-Frame-Wins Ring Buffer, cap=1)        │      │
│                            ▼                                               │      │
│                    [Dynamic Batcher + sync.Pool] ──► [Async MinIO Worker]  │      │
│                            │            ▲            (Hard Examples &      │      │
│                            │            │             Thumbnails)          │      │
│                            │            └────── [Bulk DB Sink (CopyFrom)]  │      │
│                            │                            ▲                  │      │
│                            │                     [WS Overlay Hub]          │      │
└────────────────────────────┼────────────────────────────▲────────▲─────────┘      │
                             │ gRPC (:8001)               │        │                │
                             ▼                            │        │                │
          [NVIDIA Triton: yolo_prod (TensorRT FP16)]      │        │                │
                             │                            │        │                │
                             ▼                            │        │                │
           [NATS JetStream: detections.<cam_id>]          │        │                │
            (Memory, TTL 10s, Max 256MB, 4 Partisi)       │        │                │
                             │                            │        │                │
                             ▼                            │        │                │
     [python-analytics x2 (ByteTrack + Supervision)]      │        │                │
         ├─► NATS JetStream (File): analytics.<cam_id> ───┘        │                │
         └─► NATS Core (Ephemeral): overlay.<cam_id> ──────────────┘                │
                                                                   │                │
                                                                   ▼ (WS)           ▼ (HLS)
                                                       [Frontend: React + Vite + <canvas>]
```

---

## 3. Struktur Direktori Monorepo

```text
cv-analytics-platform/
├── docker-compose.yml
├── Makefile
├── scripts/
│   └── build_trt_engine.sh           # Export YOLO ONNX -> TensorRT model.plan FP16 di GPU lokal
├── deploy/
│   ├── postgres/
│   │   └── init.sql                  # DDL cameras, hypertables, & continuous aggregates
│   ├── nats/
│   │   └── init-streams.sh           # Setup stream CV_DETECTIONS & CV_ANALYTICS
│   └── prometheus/
│       └── prometheus.yml            # Scrape config go-core & triton-server
├── model_repository/
│   └── yolo_prod/
│       ├── config.pbtxt              # platform: "tensorrt_plan", max_batch_size: 16
│       └── 1/
│           └── model.plan            # TensorRT FP16 engine (di-generate di GPU GTX 1660 Super)
├── go-core/
│   ├── go.mod
│   ├── Dockerfile
│   ├── cmd/
│   │   └── server/
│   │       └── main.go               # Entrypoint: rakit seluruh modul & graceful shutdown
│   └── internal/
│       ├── config/
│       │   └── config.go             # Env loader
│       ├── domain/
│       │   └── models.go             # Struct Camera, FrameJob, DetectionEvent, AnalyticsEvent
│       ├── api/
│       │   └── camera_handler.go     # REST API CRUD kamera, query analytics, & validasi ffprobe
│       ├── ingestor/
│       │   ├── orchestrator.go       # Manajemen map[cameraID]CancelFunc
│       │   ├── worker.go             # Subprocess FFmpeg + exponential backoff watchdog
│       │   └── mjpeg_parser.go       # Parser byte SOI (0xFFD8) & EOI (0xFFD9) dari stdout
│       ├── batcher/
│       │   ├── tensor_pool.go        # Decode JPEG ke NCHW float32 [3,640,640] via sync.Pool
│       │   └── dynamic_batcher.go    # Max 8 frame / 10ms window + Load Shedding
│       ├── triton/
│       │   └── client.go             # gRPC ModelInfer (yolo_prod TensorRT) + post-processing/NMS
│       ├── broker/
│       │   └── nats_client.go        # JetStream (detections & analytics) + Core (overlay)
│       ├── ws/
│       │   └── overlay_hub.go        # WebSocket broadcaster per camera_id ke frontend
│       ├── storage/
│       │   └── minio_worker.go       # Async worker pool upload hard-examples, snapshots, thumbnails
│       └── repository/
│           └── postgres_repo.go      # CRUD cameras, query TimescaleDB, & pgx.CopyFrom bulk insert
├── python-analytics/
│   ├── pyproject.toml                # Dikelola menggunakan uv
│   ├── Dockerfile
│   └── src/
│       └── analytics_worker/
│           ├── main.py               # Asyncio loop, signal handler, multi-partition consumer
│           ├── processor.py          # ByteTrack, LineZone, PolygonZone per camera_id
│           └── behaviors.py          # Dwell time, wrong-way vector check, & homography speed
└── frontend/
    ├── package.json
    ├── vite.config.ts
    └── src/
        ├── types/
        │   └── telemetry.ts          # Kontrak JSON WebSocket & REST API
        ├── components/
        │   ├── HlsOverlayPlayer.tsx  # hls.js + <canvas> requestAnimationFrame delay-synced overlay
        │   ├── RoiEditorCanvas.tsx   # react-konva editor garis LineZone, PolygonZone, & arah lajur
        │   └── AnalyticsCharts.tsx   # Apache ECharts time-series, komposisi kelas, & heatmap
        └── pages/
            ├── Dashboard.tsx         # Grid kamera live (1x1, 2x2, 3x3) + alert feed
            └── ActiveLearning.tsx    # Review hard-examples & live thumbnails dari MinIO
```

---

## 4. Skema Database (`deploy/postgres/init.sql`)

Gunakan image `timescale/timescaledb:latest-pg16`.

```sql
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";
CREATE EXTENSION IF NOT EXISTS timescaledb;

-- 1. Tabel Registry Kamera & Konfigurasi Spasial (Control Plane)
CREATE TABLE IF NOT EXISTS cameras (
    id UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    name VARCHAR(120) NOT NULL,
    stream_url TEXT NOT NULL,
    target_fps INT NOT NULL DEFAULT 5,
    headers JSONB NOT NULL DEFAULT '{}'::jsonb,
    roi_config JSONB NOT NULL DEFAULT '{
        "line_start": [0, 360],
        "line_end": [640, 360],
        "polygon_zone": [[100, 200], [540, 200], [600, 600], [40, 600]],
        "lane_direction_deg": 180,
        "homography_points": []
    }'::jsonb,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. Hypertable Agregasi Hitungan & Kepadatan Lalu Lintas
CREATE TABLE IF NOT EXISTS traffic_counts (
    time TIMESTAMPTZ NOT NULL,
    camera_id UUID NOT NULL REFERENCES cameras(id) ON DELETE CASCADE,
    vehicle_class VARCHAR(32) NOT NULL,
    in_count INT NOT NULL DEFAULT 0,
    out_count INT NOT NULL DEFAULT 0,
    zone_occupancy INT NOT NULL DEFAULT 0,
    avg_speed_kmh REAL DEFAULT NULL
);

SELECT create_hypertable('traffic_counts', 'time', if_not_exists => TRUE);
CREATE INDEX IF NOT EXISTS idx_traffic_camera_time ON traffic_counts (camera_id, time DESC);

-- 3. Hypertable Peristiwa Perilaku & Anomali (Dwell Time, Wrong-Way, Congestion)
CREATE TABLE IF NOT EXISTS traffic_events (
    time TIMESTAMPTZ NOT NULL,
    camera_id UUID NOT NULL REFERENCES cameras(id) ON DELETE CASCADE,
    track_id INT NOT NULL,
    event_type VARCHAR(40) NOT NULL, -- 'stopped_vehicle' | 'wrong_way' | 'congestion_spike'
    vehicle_class VARCHAR(32) NOT NULL,
    speed_kmh REAL DEFAULT NULL,
    dwell_seconds REAL DEFAULT NULL,
    snapshot_key TEXT DEFAULT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);

SELECT create_hypertable('traffic_events', 'time', if_not_exists => TRUE);
CREATE INDEX IF NOT EXISTS idx_events_camera_time ON traffic_events (camera_id, time DESC);

-- 4. Continuous Aggregate 5 Menit untuk Dashboard & Peak-Hour Heatmap
CREATE MATERIALIZED VIEW IF NOT EXISTS traffic_5m_agg
WITH (timescaledb.continuous) AS
SELECT
    time_bucket('5 minutes', time) AS bucket,
    camera_id,
    vehicle_class,
    SUM(in_count) AS total_in,
    SUM(out_count) AS total_out,
    AVG(zone_occupancy) AS avg_occupancy,
    AVG(avg_speed_kmh) AS avg_speed
FROM traffic_counts
GROUP BY bucket, camera_id, vehicle_class
WITH NO DATA;

SELECT add_continuous_aggregate_policy('traffic_5m_agg',
    start_offset => INTERVAL '1 hour',
    end_offset   => INTERVAL '1 minute',
    schedule_interval => INTERVAL '1 minute',
    if_not_exists => TRUE
);
```

---

## 5. Kontrak Data & Konfigurasi Message Broker

### 5.1 Konfigurasi NATS JetStream (`deploy/nats/init-streams.sh`)
Jalankan server NATS dengan JetStream aktif (`-js`). Buat dua *stream* JetStream (jalur *overlay* memakai **NATS Core** tanpa *stream*):
1. **`CV_DETECTIONS` (Ephemeral Partitioned Stream):**
   * Subjects: `detections.*`
   * Subject Transform: `detections.* -> detections.{{partition(4,1)}}.*`
   * Storage: `memory`
   * Retention: `limits`, Max Age: `10s`, Max Bytes: `256MB`, Discard Policy: `old`
2. **`CV_ANALYTICS` (Durable WorkQueue Stream):**
   * Subjects: `analytics.*`
   * Storage: `file`
   * Retention: `workqueue`, Max Age: `1h`, Max Bytes: `512MB`

### 5.2 Payload JSON: `go-core` $\rightarrow$ `python-analytics` (`detections.<camera_id>`)
```json
{
  "camera_id": "0cb2c211-3639-41b9-80e5-6eb2315af128",
  "frame_seq": 1042,
  "timestamp": "2026-12-04T14:29:00.200Z",
  "roi_config": {
    "line_start": [0, 360],
    "line_end": [640, 360],
    "polygon_zone": [[100, 200], [540, 200], [600, 600], [40, 600]],
    "lane_direction_deg": 180,
    "homography_points": []
  },
  "boxes": [
    {
      "x1": 120.5,
      "y1": 210.0,
      "x2": 185.2,
      "y2": 260.8,
      "conf": 0.87,
      "class_id": 2,
      "class_name": "car"
    }
  ]
}
```

### 5.3 Payload JSON: `python-analytics` $\rightarrow$ `go-core DB Sink` (`analytics.<camera_id>`)
```json
{
  "time": "2026-12-04T14:29:00.200Z",
  "camera_id": "0cb2c211-3639-41b9-80e5-6eb2315af128",
  "counts": [
    {
      "vehicle_class": "car",
      "in_count": 1,
      "out_count": 0,
      "zone_occupancy": 4,
      "avg_speed_kmh": 34.5
    }
  ],
  "events": [
    {
      "track_id": 19,
      "event_type": "wrong_way",
      "vehicle_class": "motorcycle",
      "speed_kmh": 28.0,
      "dwell_seconds": 2.4,
      "metadata": { "heading_deg": 4.2 }
    }
  ]
}
```

### 5.4 Payload JSON: `python-analytics` $\rightarrow$ NATS Core (`overlay.<camera_id>`) $\rightarrow$ WebSocket
```json
{
  "camera_id": "0cb2c211-3639-41b9-80e5-6eb2315af128",
  "timestamp": "2026-12-04T14:29:00.200Z",
  "zone_occupancy": 4,
  "tracks": [
    {
      "track_id": 19,
      "x1": 120.5,
      "y1": 210.0,
      "x2": 185.2,
      "y2": 260.8,
      "conf": 0.87,
      "class_name": "motorcycle",
      "speed_kmh": 28.0,
      "dwell_seconds": 2.4,
      "alert": "wrong_way"
    }
  ]
}
```

---

## 6. Spesifikasi Detail Per Komponen

### 6.1 `go-core` (Modular Monolith)
1. **REST API & WebSocket (`internal/api`, `internal/ws`):**
   * CRUD Kamera: `POST /api/cameras`, `GET /api/cameras`, `PATCH /api/cameras/{id}`, `DELETE /api/cameras/{id}`.
   * Query Analitik: `GET /api/cameras/{id}/stats` (dari `traffic_5m_agg`), `GET /api/cameras/{id}/events`, `GET /api/hard-examples` (presigned URL MinIO), dan `GET /metrics` (Prometheus).
   * WebSocket Live Overlay: `GET /ws/detections/{camera_id}` meneruskan pesan NATS Core `overlay.<camera_id>` langsung ke browser yang berlangganan kamera tersebut.
   * Validasi `ffprobe`: Saat `POST /api/cameras`, jalankan `ffprobe` (menyertakan `User-Agent` dan `Referer` dari `headers`) dengan timeout 10 detik sebelum menyimpan ke DB dan memanggil `orchestrator.StartCamera()`.
2. **FFmpeg Worker & Watchdog (`internal/ingestor`):**
   * Image Docker wajib menginstal `ffmpeg` dan `ca-certificates`.
   * Susun flag `-user_agent` dan `-headers` (`Key: Value\r\n`) dari kolom JSONB `headers` (contoh untuk portal `.go.id`: `Referer: https://livepantau.semarangkota.go.id/`).
   * Argumen wajib `ffmpeg`:
     ```bash
     ffmpeg -hide_banner -loglevel error \
       -user_agent "<user_agent>" \
       -headers "<formatted_headers>" \
       -reconnect 1 -reconnect_streamed 1 -reconnect_delay_max 5 \
       -rw_timeout 10000000 \
       -live_start_index -1 \
       -i "<stream_url>" \
       -vf "fps=<target_fps>,scale=640:640" \
       -f image2pipe -vcodec mjpeg -q:v 5 -
     ```
   * **MJPEG Parser & Ring Buffer:** Potong stream `StdoutPipe()` berdasarkan marker JPEG `0xFFD8`..`0xFFD9`. Dorong ke channel kapasitas 1 milik kamera dengan pola *Latest-Frame-Wins* (buang frame lama jika penuh).
   * **Watchdog:** *Auto-reconnect* dengan *exponential backoff* (`1s, 2s, 4s, ..., max 30s`).
3. **Dynamic Batcher & `sync.Pool` (`internal/batcher`):**
   * Decode JPEG ke tensor NCHW `[]float32` `[3, 640, 640]` (normalisasi `0.0 - 1.0`) menggunakan `sync.Pool` untuk mencegah lonjakan GC.
   * **Load Shedding:** `jobChan` kapasitas `64`; jika penuh, buang frame masuk dan catat pada metrik `dropped_frames_total`.
   * **Cross-Camera Batching:** Kumpulkan hingga **8 frame** atau jendela waktu **10 ms**.
4. **Triton Client (`internal/triton`):**
   * Panggil gRPC `ModelInfer` ke **`yolo_prod`** dengan tensor `images` bertipe `FP32` berdimensi `[N, 3, 640, 640]`.
   * Jalankan *post-processing* (confidence filter & NMS IoU `0.45` jika engine TensorRT belum menyertakan plugin `EfficientNMS_TRT`), pecah hasil per `camera_id` dengan `frame_seq` monotonik, lalu kirim ke NATS JetStream (`detections.<camera_id>`) via `PublishAsync`.
5. **Async MinIO Storage Worker (`internal/storage`):**
   * Menggunakan buffered channel (kapasitas 32) + worker pool (2 goroutine) + *rate limiter* per kamera agar tidak pernah memblokir *Dynamic Batcher*:
     1. **Hard Examples (`hard-examples/<cam_id>/<date>/<seq>.jpg` + `.json`):** Simpan *raw* JPEG + prediksi JSON jika ada objek dengan `0.30 <= conf <= 0.55` (maksimal 1 sampel per kamera tiap 30 detik).
     2. **Live Thumbnail (`thumbnails/<cam_id>/latest.jpg`):** Timpa file thumbnail tiap 30 detik.
     3. **Event Snapshot (`events/<cam_id>/<date>/<event_id>.jpg`):** Simpan *frame* saat terjadi peristiwa `wrong_way` / `stopped_vehicle` / `congestion_spike`.
6. **Analytics DB Sink (`internal/repository`):**
   * `PullSubscribe("analytics.>", "go-db-writer")` menarik hingga 100 pesan atau timeout 1 detik, lalu menulis ke `traffic_counts` dan `traffic_events` via `pgx.CopyFrom` sebelum mengirim `msg.Ack()`.

### 6.2 `model_repository` & Build Engine TensorRT (`yolo_prod`)
* **Catatan Arsitektur TensorRT:** File `.plan` bersifat spesifik terhadap arsitektur GPU (`SM75` / GTX 1660 Super) dan versi TensorRT di dalam image Triton. Oleh karena itu, file `model_repository/yolo_prod/1/model.plan` **wajib di-build langsung di workstation target** menggunakan container yang sama (`nvcr.io/nvidia/tritonserver:24.08-py3`).
* **Script Build Engine (`scripts/build_trt_engine.sh`):**
  1. Ekspor model YOLO ke ONNX dinamis (`dynamic=True`, `opset=17`, input `images` `[batch, 3, 640, 640]`).
  2. Konversi ONNX ke TensorRT FP16 engine dengan profil *dynamic batch*:
     ```bash
     docker run --rm --gpus all \
       -v $(pwd)/model_repository/yolo_prod/1:/models \
       nvcr.io/nvidia/tritonserver:24.08-py3 \
       /usr/src/tensorrt/bin/trtexec \
         --onnx=/models/model.onnx \
         --saveEngine=/models/model.plan \
         --fp16 \
         --minShapes=images:1x3x640x640 \
         --optShapes=images:8x3x640x640 \
         --maxShapes=images:16x3x640x640 \
         --memPoolSize=workspace:1024M
     ```
* **Konfigurasi Triton (`model_repository/yolo_prod/config.pbtxt`):**
  ```protobuf
  name: "yolo_prod"
  platform: "tensorrt_plan"
  max_batch_size: 16
  default_model_filename: "model.plan"

  input [
    {
      name: "images"
      data_type: TYPE_FP32
      dims: [ 3, 640, 640 ]
    }
  ]

  output [
    {
      name: "output0"
      data_type: TYPE_FP32
      dims: [ 84, 8400 ]
    }
  ]

  instance_group [
    {
      count: 1
      kind: KIND_GPU
      gpus: [ 0 ]
    }
  ]
  ```
  *(Jangan tambahkan blok `dynamic_batching` di `config.pbtxt` karena batching sudah diatur oleh `go-core`).*

### 6.3 `python-analytics` (Stateful CV Engine — 2 Replika)
* Dikelola menggunakan `uv` (`pyproject.toml`: `nats-py`, `supervision`, `numpy`, `opencv-python-headless`).
* Dijalankan sebagai **2 replika container** di `docker-compose.yml` (`mem_limit: 1g` per replika):
  * `python-analytics-1`: `PARTITIONS="0,1"`
  * `python-analytics-2`: `PARTITIONS="2,3"`
* Setiap replika menjalankan single-threaded `asyncio` loop (tanpa `threading.Lock`) dengan concurrent pull task untuk masing-masing partisi di `PARTITIONS` (`detections.${p}.>`, `durable="analytics-worker-p${p}"`).
* Modul analitik per kamera (`CameraProcessor`):
  1. **Tracking (`sv.ByteTrack`):** Menjaga `track_id` lintas frame (`frame_rate=target_fps`).
  2. **Multi-Class Line Crossing (`sv.LineZone`):** Menghitung `in_count` dan `out_count` per kelas kendaraan (`car`, `motorcycle`, `bus`, `truck`).
  3. **Zone Density (`sv.PolygonZone`):** Menghitung okupansi kendaraan real-time di dalam poligon ROI.
  4. **Dwell Time & Stopped Vehicle (`behaviors.py`):** Melacak durasi tiap `track_id` berada di dalam zona atau berpindah < 5 piksel; memicu event `stopped_vehicle` jika melewati batas waktu (default `30s`).
  5. **Wrong-Way Detection (`behaviors.py`):** Menghitung vektor perpindahan centroid tiap `track_id` dan membandingkannya dengan `lane_direction_deg`; memicu event `wrong_way` jika deviasi sudut > `135°`.
  6. **Speed Estimation (`behaviors.py`):** Jika `homography_points` terisi (4 titik kalibrasi perspektif), transformasi koordinat piksel ke meter menggunakan `cv2.getPerspectiveTransform` untuk menghitung kecepatan rata-rata (`km/h`).
* Mengirim hasil agregasi periodik/event ke JetStream (`analytics.<camera_id>`) dan mengirim koordinat *tracking* tiap frame ke NATS Core (`overlay.<camera_id>`).

### 6.4 `frontend` (React + Vite + TypeScript)
* **Stack:** React 18+, Vite, TypeScript, `hls.js`, `react-konva`, Apache ECharts, Tailwind CSS + `shadcn/ui`.
* **Delay-Synced `<canvas>` Overlay (`HlsOverlayPlayer.tsx`):**
  * Memutar `stream_url` (`.m3u8`) langsung di `<video>` via `hls.js`.
  * Menerima paket WebSocket `/ws/detections/{camera_id}` ke dalam **`useRef` ring buffer** (bukan `useState` agar tidak memicu *re-render* React), lalu menggambar kotak deteksi, `track_id`, kecepatan, dan highlight merah untuk alert `wrong_way`/`stopped_vehicle` via `requestAnimationFrame` dengan offset kompensasi delay HLS (`~3–5 detik`).
* **Interactive ROI Editor (`RoiEditorCanvas.tsx`):**
  * Memungkinkan user menggeser titik garis `LineZone`, menarik sudut `PolygonZone`, menentukan panah arah lajur (`lane_direction_deg`), dan kalibrasi 4 titik kecepatan di atas gambar kamera, lalu menyimpannya lewat `PATCH /api/cameras/{id}`.
* **Analytics & Active Learning Views:**
  * Grafik Apache ECharts untuk arus lalu lintas, rasio jenis kendaraan, *heatmap* jam sibuk (dari `traffic_5m_agg`), dan deteksi lonjakan kemacetan ($\mu + 2\sigma$).
  * Halaman *Active Learning Gallery* untuk meninjau *hard-example frames* dan *thumbnail* terbaru dari MinIO.

---

## 7. Urutan Implementasi untuk Coding Agent

1. **Tahap 1 — Infrastruktur & Skema:**
   Buat `docker-compose.yml` lengkap dengan *hard memory limits* (total ~15 GB dari 32 GB RAM), `deploy/postgres/init.sql`, dan `deploy/nats/init-streams.sh` (`--max-bytes=256MB`). Verifikasi semua container infrastruktur menyala sehat.
2. **Tahap 2 — Build TensorRT Engine & Setup Triton:**
   Buat `scripts/build_trt_engine.sh` dan `model_repository/yolo_prod/config.pbtxt` (`platform: "tensorrt_plan"`). Jalankan kompilasi `model.plan` (FP16, dynamic shapes `1..8..16`) pada GPU GTX 1660 Super dan pastikan `triton-server` memuat model dengan status `READY`.
3. **Tahap 3 — `go-core` Modular Monolith:**
   Implementasikan seluruh modul `go-core` (`api`, `ingestor` dengan dukungan header `.go.id`, `batcher` `sync.Pool`, `triton` gRPC client untuk `yolo_prod`, `storage` MinIO async worker, `ws` overlay hub, dan `repository` `pgx.CopyFrom`). Uji dengan stream `https://livepantau.semarangkota.go.id/0cb2c211-3639-41b9-80e5-6eb2315af128/index.m3u8`.
4. **Tahap 4 — `python-analytics` (2 Replika):**
   Implementasikan `python-analytics` menggunakan `uv`, jalankan 2 replika (`PARTITIONS="0,1"` dan `"2,3"`), aktifkan `ByteTrack`, `LineZone`, `PolygonZone`, dan deteksi perilaku (`stopped_vehicle`, `wrong_way`, `speed_kmh`), lalu verifikasi data masuk ke TimescaleDB dan terpancar ke NATS Core `overlay.*`.
5. **Tahap 5 — `frontend` React + Vite:**
   Bangun aplikasi `frontend` lengkap dengan grid kamera `hls.js` + `<canvas>` WebSocket overlay, editor ROI `react-konva`, grafik analitik Apache ECharts, dan galeri *hard examples* MinIO.
