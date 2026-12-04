# TECHNICAL SPECIFICATION v3: Real-Time Public CCTV Traffic Analytics

> Dokumen ini adalah **satu-satunya sumber kebenaran**. v1 disimpan di `tech-specs.v1.md` hanya sebagai arsip; **jangan** dipakai.
> Tanggal verifikasi: **4 Desember 2026**.

---

## 0. Aturan untuk Coding Agent (baca dulu)

1. **Ikuti dokumen ini persis.** Jangan menambah fitur, layanan, library, endpoint, kolom, atau konfigurasi yang tidak tertulis di sini.
2. **Pakai versi yang tertulis di §3.** Jangan memakai tag `latest`. Jangan "meng-upgrade" versi.
3. **Angka di dokumen ini adalah nilai final.** Pakai apa adanya, kecuali bagian itu jelas ditandai "boleh disetel".
4. **Jika ada yang ambigu atau bertentangan, berhenti dan tanya manusia.** Jangan menebak.
5. Kerjakan **tahap per tahap sesuai §12**, dengan TDD memakai test suite §15. Sebuah tahap baru boleh dimulai setelah semua kriteria "Selesai" tahap sebelumnya terbukti, dan **tunjukkan output perintah verifikasinya**.
6. Kata **WAJIB** berarti harus dilakukan. Kata **DILARANG** berarti tidak boleh dilakukan sama sekali.
7. Semua teks yang tersimpan (log, komentar kode, nama variabel) memakai bahasa Inggris. Dokumen ini berbahasa Indonesia.

---

## 1. Ringkasan & Lingkup

Sistem ini mengambil stream CCTV publik (HLS `.m3u8`), mendeteksi kendaraan dengan YOLO (COCO, tanpa *fine-tune*) di GPU lewat NVIDIA Triton, melacak kendaraan antar-frame, lalu menghasilkan:
* **Hitungan** kendaraan yang melintasi garis, per kelas, per arah (in/out).
* **Okupansi** kendaraan di dalam zona.
* **Peristiwa**: kendaraan berhenti (`stopped_vehicle`), lawan arah (`wrong_way`), lonjakan kepadatan (`congestion_spike`), dan kelas tidak stabil (`class_unstable`, bahan active learning).
* **Estimasi kecepatan**, hanya jika kamera sudah dikalibrasi homography.
* **Overlay live** di browser yang sinkron dengan video.
* **Dataset hard example** berformat YOLO untuk *fine-tune* berikutnya.
* **Observability**: Prometheus + Grafana.

### Lingkup fase ini
* **2 kamera** bersamaan. Kamera pertama: `https://livepantau.semarangkota.go.id/0cb2c211-3639-41b9-80e5-6eb2315af128/index.m3u8`. Kamera kedua diisi manusia lewat API dan wajib lolos validasi §9.2.3.
* Model: **YOLO26s** pretrained COCO.
* Jalan **searah** dan **dua arah** sama-sama didukung lewat beberapa zona yang masing-masing punya arah sendiri.
* Satu workstation, satu pengguna, semua port hanya di `127.0.0.1`.

### Target hardware (workstation produksi)
* CPU AMD Ryzen 9 9900X (12C/24T); RAM 32 GB (stack dibatasi **≤ 9 GB**); GPU **GTX 1660 Super 6 GB** (Turing, compute capability **7.5**, **tanpa Tensor Core**).
* **Penting:** mesin tempat spec ini diverifikasi (laptop Intel, tanpa GPU NVIDIA) **bukan** workstation target. Semua langkah GPU diverifikasi di Tahap 0 pada workstation (§12).

---

## 2. Fakta Terverifikasi (4 Des 2026)

Fakta-fakta ini sudah diuji langsung dan menjadi dasar desain. **Jangan diubah.**

| # | Fakta | Bukti | Dampak ke desain |
|---|---|---|---|
| F1 | Playlist Semarang adalah **master playlist** dengan 1 varian `video1_stream.m3u8`, H.264 1280×720. | `curl` | Ingest wajib bisa memilih varian dari master playlist. |
| F2 | Server Semarang mengirim `Access-Control-Allow-Origin: *`, dan **`Referer` tidak wajib**. | `curl` dengan/tanpa Referer: keduanya 200 | Header tetap didukung (portal lain mungkin wajib), tapi tidak perlu untuk kamera ini. |
| F3 | Segmen berformat **fMP4** (`#EXT-X-MAP` + `.mp4`), durasi **~6,24 detik**, `#EXT-X-TARGETDURATION:8`, `#EXT-X-VERSION:10`. | isi playlist | Satu segmen = satu unit decode. Overlay di browser tertinggal ±19 detik dari live edge, dan itu normal. |
| F4 | `#EXT-X-PROGRAM-DATE-TIME` (PDT) **hanya ada di sebagian segmen**. | isi playlist | `go-core` wajib menurunkan PDT untuk setiap segmen (§9.2.4), lalu menyisipkannya ke playlist yang dikirim ke browser. |
| F5 | Header stream menyatakan 25 fps, tapi **fps riil ≈ 8** (50 frame per segmen 6,24 detik). | `ffprobe -count_frames` | `fps` efektif = `min(target_fps, source_fps)`. Filter `fps` yang lebih tinggi dari sumber **dilarang** karena menduplikasi frame. Catatan: decode `seg30192` dengan filter `fps=8` (ffmpeg 7.1.5) menghasilkan **49** frame, bukan 50 (diuji di `TestDecodeSemarangSegment`). |
| F6 | Decode 1 segmen (6,24 detik, 720p) menjadi rawvideo 640×640 makan **~1,0 detik CPU (1 thread)** di Intel i3-1215U. | pengukuran | Decode per segmen dengan proses `ffmpeg` sekali jalan aman. |
| F7 | `ffmpeg` dapat membaca `init.mp4 + segmen.mp4` lewat stdin (dengan atau tanpa `-f mp4`) dan menghasilkan tepat `N × 1.228.800` byte. | uji di Debian trixie, ffmpeg 7.1.5 | Tidak perlu parser marker JPEG. |
| F8 | Export Ultralytics 8.4.226 dengan `dynamic=True` **tanpa** `nms=False` menghasilkan output `[N,84,8400]` (butuh NMS). Dengan `nms=False` hasilnya **`[N,300,6]`**, end-to-end, batch dinamis. | inspeksi ONNX | Export **WAJIB** memakai `nms=False`. |
| F9 | Format output `[N,300,6]`: kolom `x1,y1,x2,y2,conf,class_id` dalam **piksel ruang input 640×640**. Baris sudah terurut berdasarkan `conf` menurun, `class_id` berupa float bernilai bulat, dan baris kosong ber-`conf` ≈ 0. | inspeksi output ORT | Parser Go mengikuti ini. |
| F10 | Wrapper ONNX (input `uint8 [N,640,640,3]` lalu Cast, /255, Transpose) menghasilkan output **identik (selisih 0,0)** dengan preprocessing manual, dan identik dengan `YOLO("yolo26s.onnx").predict(...)` milik Ultralytics. | `onnxruntime` | Preprocessing berjalan di dalam model. Acuan kebenaran = prediksi Ultralytics **pada file ONNX**, bukan `.pt` (jalur `.pt` memberi hasil berbeda). |
| F11 | `supervision` 0.32.3 **tidak punya `sv.ByteTrack` lagi**. Tracker ada di paket **`trackers` 2.7.1** (`trackers.ByteTrackTracker`), yang mewajibkan `opencv-python` (bukan headless) dan library sistem `libgl1 libglib2.0-0 libxcb1`. | uji import | Lihat §9.3. |
| F12 | `ByteTrackTracker.update(detections, timestamp=<detik>)` mengembalikan `tracker_id = -1` untuk track yang belum terkonfirmasi. | simulasi | Deteksi dengan `tracker_id < 0` **WAJIB** dibuang sebelum dipakai. |
| F13 | `sv.LineZone(start, end)`: untuk garis dari kiri ke kanan, objek bergerak **ke bawah** dihitung **`out`** dan bergerak **ke atas** dihitung **`in`**. | simulasi | Konvensi §6.4. |
| F14 | `sv.PolygonZone(polygon=<int64 array piksel>)` dengan anchor default `BOTTOM_CENTER`. `LineZone.trigger()` mengembalikan `(crossed_in, crossed_out)` berupa array bool. | inspeksi signature | §9.3. |
| F15 | Skema SQL §7 berjalan tanpa error di `timescale/timescaledb:2.32.2-pg16`. View `timescaledb_information.job_stats` dan `job_errors` tersedia. TimescaleDB memberi peringatan untuk `VARCHAR`, jadi semua kolom teks memakai `TEXT`. | container uji | §7. |
| F16 | SeaweedFS 4.55: `weed server -dir=/data -s3 -s3.port=8333 -s3.config=<file> -metricsPort=9327` berjalan. Auth S3 aktif (kunci salah memberi `SignatureDoesNotMatch`), dan `/metrics` berisi metrik `SeaweedFS_*`. | uji `aws-cli` | §9.5. |
| F17 | `prometheus-nats-exporter` 0.20.3 dengan argumen `-varz -connz -jsz=all http://nats:8222` mengekspor metrik `gnatsd_*` dan `jetstream_*` di port 7777. `nats-server` 2.15.3 memakai flag `-js -m 8222`. | uji container | §9.5. |
| F18 | `postgres_exporter` v0.21.1 berjalan di `:9187`. | `--version` | §9.5. |
| F19 | Kode Go dari proto Triton tag `r26.04` (`grpc_service.proto`, `model_config.proto`) berhasil di-generate dan dikompilasi dengan perintah §9.2.7 (grpc v1.85.0, protobuf v1.36.12). | uji di `golang:1.27-trixie` | §9.2.7. |
| F20 | `hls.js` 1.7.4 menyediakan `hls.playingDate: Date \| null`, `hls.latency`, dan konfigurasi `liveSyncDurationCount`. | `hls.d.ts` | §9.4. |
| F21 | Triton `26.04-py3` = TensorRT **10.16.1.11** + CUDA **13.2.1**. TensorRT 10.x mendukung compute capability ≥ 7.5 (Turing). Mulai Triton 26.06 sudah memakai TensorRT 11. | release notes NVIDIA + support matrix TensorRT | Triton **dikunci ke 26.04**. Driver host wajib ≥ 580 (CUDA 13); dicek di Tahap 0. |

### Belum bisa diverifikasi (butuh GPU NVIDIA, dikerjakan di Tahap 0)
* V1: `trtexec` berhasil mem-build `model.onnx` (input UINT8, ops `TopK`/`GatherElements`/`Mod`/`ReduceMax`) menjadi FP16 di GTX 1660 Super.
* V2: Triton 26.04 memuat `yolo_prod` sampai status `READY`, dan outputnya cocok dengan ONNX Runtime.
* V3: Latensi inferensi batch 1/2/4.
* V4: Lokasi `trtexec` di dalam image (`/usr/src/tensorrt/bin/trtexec`).
* V5: Versi driver host dan nvidia-container-toolkit.

Rencana cadangan untuk setiap kegagalan ada di §13.

---

## 3. Versi Terkunci

| Komponen | Versi / tag |
|---|---|
| Triton | `nvcr.io/nvidia/tritonserver:26.04-py3` (TensorRT 10.16.1.11, CUDA 13.2.1) |
| TimescaleDB | `timescale/timescaledb:2.32.2-pg16` |
| NATS | `nats:2.15.3-alpine` |
| NATS exporter | `natsio/prometheus-nats-exporter:0.20.3` |
| Postgres exporter | `quay.io/prometheuscommunity/postgres-exporter:v0.21.1` |
| SeaweedFS | `chrislusf/seaweedfs:4.55` |
| Prometheus | `prom/prometheus:v3.16.0` |
| Grafana | `grafana/grafana:13.3.2` |
| go-core build | `golang:1.27-trixie` |
| go-core runtime | `debian:trixie-slim` + `apt-get install ffmpeg ca-certificates` (ffmpeg 7.1.5) |
| python-analytics | `python:3.12-slim-trixie` + `apt-get install libgl1 libglib2.0-0 libxcb1` |
| frontend build | `node:24-alpine` |
| frontend runtime | `nginx:1.29-alpine` |
| Go libs | `google.golang.org/grpc v1.85.0`, `google.golang.org/protobuf v1.36.12`, `github.com/jackc/pgx/v5`, `github.com/nats-io/nats.go` (paket `jetstream`), `github.com/minio/minio-go/v7`, `github.com/prometheus/client_golang`, `github.com/coder/websocket` |
| Python libs | `supervision==0.32.3`, `trackers==2.7.1`, `opencv-python` (dari dependensi `trackers`), `numpy`, `nats-py`, `prometheus-client` |
| Export model | `ultralytics==8.4.226`, `torch==2.15.0` (index CPU), `onnx==1.23.2`, `onnxruntime==1.32.0`, `onnxslim==0.1.99` |
| Frontend libs | `react@18`, `vite`, `typescript`, `hls.js@1.7.4`, `react-konva`, `echarts`, `tailwindcss`, `shadcn/ui` |

`opencv-python-headless` **DILARANG**, karena bentrok dengan `opencv-python` yang diwajibkan `trackers`.

---

## 4. Arsitektur

### 4.1 Layanan (Docker Compose, satu file `docker-compose.yml`)

| Service | Peran | `mem_limit` | Port host (`127.0.0.1`) | Port internal |
|---|---|---|---|---|
| `go-core` | Semua logika Go (§9.2) | `1g` + env `GOMEMLIMIT=800MiB` | `8090` | `8090` |
| `triton-server` | Inferensi GPU | `3g` | — | `8000` HTTP, `8001` gRPC, `8002` metrics |
| `nats` | Broker | `256m` | — | `4222`, `8222` monitoring |
| `python-analytics` | Tracking & perilaku (§9.3) | `1g` | — | `9100` metrics |
| `timescaledb` | Database | `2g` | `5432` (debug) | `5432` |
| `seaweedfs` | Object storage S3 | `512m` | — | `8333` S3, `9327` metrics |
| `prometheus` | Metrik | `512m` | `9090` | `9090` |
| `grafana` | Dashboard ops | `256m` | `3000` | `3000` |
| `nats-exporter` | Exporter | `64m` | — | `7777` |
| `postgres-exporter` | Exporter | `64m` | — | `9187` |
| `frontend` | UI (nginx static + reverse proxy) | `128m` | `8080` | `80` |
| **Total** | | **~8,8 GB** | | |

### 4.2 Alur data

```text
Portal HLS (.m3u8 + segmen fMP4/TS)
   │  HTTPS (satu-satunya yang menarik dari portal = go-core)
   ▼
go-core
 ├─ HLS Fetcher per kamera: poll playlist → unduh segmen baru → beri PDT kanonik → simpan di Segment Cache
 ├─ Decoder per kamera: ffmpeg (stdin = init+segmen) → rawvideo RGB 640×640 letterbox → Frame Queue (FIFO 64) + Frame Ring (64)
 ├─ Batcher (1 request in-flight): ≤ 4 frame, round-robin kamera → Triton gRPC (uint8)
 │      └─ hasil [N,300,6] → filter kelas & conf → un-letterbox ke 0..1 → NATS Core `detections.<cam>`
 ├─ HLS Server untuk browser: playlist buatan go-core (hanya segmen yang SUDAH diproses + PDT di setiap segmen)
 ├─ DB Sink: JetStream `analytics.*` → TimescaleDB (+ snapshot event ke SeaweedFS)
 ├─ WS Hub: NATS Core `overlay.<cam>` → WebSocket browser
 └─ Storage: thumbnail, snapshot, hard example → SeaweedFS (bucket `cctv`)

python-analytics: `detections.>` → ByteTrack + LineZone + PolygonZone + perilaku
   ├─ NATS Core `overlay.<cam>` (per frame)
   └─ JetStream `analytics.<cam>` (per jendela 10 detik + per event)

Browser (frontend): hls.js memutar /hls/<cam>/index.m3u8 dari go-core; overlay digambar berdasarkan hls.playingDate == timestamp frame.
Prometheus ← go-core, python-analytics, triton, seaweedfs, nats-exporter, postgres-exporter. Grafana ← Prometheus + TimescaleDB.
```

### 4.3 Kenapa HLS diambil oleh Go, bukan oleh ffmpeg
Ada tiga alasan, dan ketiganya **wajib** dipertahankan:
1. **Sinkronisasi overlay yang tepat.** Setiap frame diberi `timestamp` = PDT segmen + `i / fps`. Browser memutar playlist buatan `go-core` dengan PDT yang sama persis di setiap segmen, sehingga `hls.playingDate` dan `timestamp` frame berada di garis waktu yang sama (F3, F4).
2. **Satu kali tarik dari portal.** Browser dan analitik memakai segmen yang sama dari cache.
3. **Overlay selalu siap.** Playlist untuk browser hanya berisi segmen yang sudah selesai dianalisis.

---

## 5. Struktur Direktori

```text
traffic-superapps/
├── tech-specs.md
├── testdata/                    # §15: sampel Semarang, kontrak §8, golden ONNX Runtime
├── docker-compose.yml
├── .env.example                 # semua variabel §9.5.1, nilai contoh
├── .gitignore                   # .env, deploy/seaweedfs/s3.json, model_repository/**/model.onnx, **/model.plan, scripts/export/*.pt, scripts/export/*.onnx
├── Makefile                     # target: up, down, logs, export-model, build-engine, gen-proto
├── docs/
│   └── benchmarks.md            # hasil Tahap 0
├── scripts/
│   ├── export/
│   │   ├── pyproject.toml       # §9.1.1
│   │   └── export_onnx.py       # §9.1.1
│   └── build_trt_engine.sh      # §9.1.2
├── deploy/
│   ├── postgres/
│   │   ├── 01-init.sql          # §7
│   │   └── 02-grafana-ro.sh     # §9.5.4
│   ├── seaweedfs/s3.json        # §9.5.3
│   ├── prometheus/prometheus.yml            # §9.5.5
│   └── grafana/provisioning/
│       ├── datasources/datasources.yml      # §9.5.6
│       └── dashboards/
│           ├── dashboards.yml               # provider file
│           ├── ops.json
│           └── traffic.json
├── model_repository/yolo_prod/
│   ├── config.pbtxt             # §9.1.3
│   └── 1/model.plan             # hasil build (git-ignored)
├── go-core/
│   ├── Dockerfile
│   ├── go.mod                   # module traffic/go-core
│   ├── cmd/server/main.go
│   └── internal/
│       ├── config/              # baca env §9.5.1
│       ├── domain/              # struct: Camera, RoiConfig, Segment, Frame, Detection, payload NATS
│       ├── api/                 # REST §9.2.2 + validasi §9.2.3
│       ├── netsafe/             # http.Client yang menolak IP privat (§10)
│       ├── hls/                 # fetcher, parser playlist, PDT, segment cache, server playlist browser
│       ├── decode/              # menjalankan ffmpeg per segmen
│       ├── frames/              # Frame Queue + Frame Ring per kamera
│       ├── inference/           # batcher, client Triton, post-process
│       │   └── tritonpb/        # hasil generate proto (di-commit)
│       ├── broker/              # koneksi NATS, stream & consumer
│       ├── sink/                # DB sink
│       ├── storage/             # S3 SeaweedFS
│       ├── ws/                  # overlay hub
│       ├── metrics/             # definisi metrik Prometheus
│       └── repository/          # query pgx
├── python-analytics/
│   ├── Dockerfile
│   ├── pyproject.toml
│   └── src/analytics_worker/
│       ├── main.py              # koneksi NATS, loop pesan, metrics server
│       ├── processor.py         # CameraProcessor
│       ├── behaviors.py         # stopped, wrong-way, speed, congestion, class_unstable
│       └── geometry.py          # konversi koordinat, sudut, homography
└── frontend/
    ├── Dockerfile
    ├── nginx.conf               # static + proxy /api /hls /files /ws ke go-core:8090
    ├── vite.config.ts           # dev proxy path yang sama ke 127.0.0.1:8090
    └── src/
        ├── types/telemetry.ts
        ├── lib/api.ts
        ├── components/{HlsOverlayPlayer,RoiEditorCanvas,AnalyticsCharts}.tsx
        └── pages/{Dashboard,CameraDetail,ActiveLearning}.tsx
```

---

## 6. Konvensi (berlaku di semua layanan)

### 6.1 Koordinat
* Semua koordinat di NATS, database, API, dan frontend memakai **nilai ternormalisasi `0..1` terhadap frame asli kamera** (contoh: 1280×720).
* `(0,0)` = kiri-atas, `(1,1)` = kanan-bawah, sumbu `y` mengarah ke bawah.
* Hanya `go-core` yang mengenal ruang letterbox 640×640.
* Python mengubah ke piksel frame asli dengan `px = x * frame_w`, `py = y * frame_h` sebelum memanggil `supervision`/`trackers`.

### 6.2 Letterbox (hanya di `go-core`)
Hitung sekali per kamera dari `frame_w`, `frame_h` sumber:
```text
r  = min(640 / frame_w, 640 / frame_h)
nw = round_to_even(frame_w * r)      # bilangan genap terdekat
nh = round_to_even(frame_h * r)
px = (640 - nw) / 2                  # integer
py = (640 - nh) / 2                  # integer
```
Contoh **terverifikasi** untuk 1280×720: `nw=640, nh=360, px=0, py=140`.

Un-letterbox satu box (piksel 640) menjadi koordinat 0..1:
```text
x_norm = clamp((x_640 - px) / nw, 0, 1)
y_norm = clamp((y_640 - py) / nh, 0, 1)
```

### 6.3 Waktu
* `timestamp` frame = **PDT kanonik segmen + `i / fps`**, dengan `i` = indeks frame di dalam segmen (mulai 0). Format JSON: ISO-8601 UTC dengan milidetik, misalnya `2026-12-04T07:55:21.471Z`.
* **Semua logika waktu di Python (tracker, jendela 10 detik, dwell, kecepatan, cooldown) WAJIB memakai `timestamp` frame, DILARANG memakai jam dinding.** Frame datang berombongan (~50 frame per segmen dalam waktu ~1 detik), sehingga jam dinding akan memberi hasil salah.
* Jam dinding hanya dipakai untuk: polling playlist, timeout, metrik lag, dan `created_at`/`updated_at`.

### 6.4 Arah garis (in/out)
Untuk garis dari `start` ke `end`, bayangkan berdiri di `start` dan menghadap ke `end`. Kendaraan yang menyeberang ke **sisi kanan** dihitung **`out`**; kendaraan yang menyeberang ke **sisi kiri** dihitung **`in`** (F13).
* Contoh: `start=(0,0.6)`, `end=(1,0.6)`. Kendaraan bergerak ke bawah = `out`, bergerak ke atas = `in`.
* Untuk membalik arti in/out, cukup tukar `start` dan `end`. Editor ROI menampilkan label "IN" dan "OUT" di kedua sisi garis.

### 6.5 Sudut arah
* `direction_deg`: `0` = ke kanan, `90` = ke bawah, `180` = ke kiri, `270` = ke atas. Rentang `[0, 360)`.
* Heading kendaraan dihitung di **ruang piksel frame asli**: `heading = (degrees(atan2(dy, dx)) + 360) % 360`.
* Deviasi = `min(|heading - direction|, 360 - |heading - direction|)`, rentang `0..180`.

### 6.6 `roi_config` (JSON, disimpan di `cameras.roi_config`)
```json
{
  "lines": [
    { "id": "L1", "start": [0.0, 0.6], "end": [1.0, 0.6] }
  ],
  "zones": [
    { "id": "Z1", "polygon": [[0.0,0.45],[0.5,0.45],[0.5,1.0],[0.0,1.0]], "direction_deg": 90 },
    { "id": "Z2", "polygon": [[0.5,0.45],[1.0,0.45],[1.0,1.0],[0.5,1.0]], "direction_deg": 270 }
  ],
  "homography": null
}
```
* Jalan searah: 1 zona dengan `direction_deg`. Jalan dua arah: 1 zona per lajur, masing-masing dengan arahnya. Zona tanpa cek lawan arah: `"direction_deg": null`.
* `homography` = `null` atau `{ "src": [[x,y],[x,y],[x,y],[x,y]], "dst_m": [[X,Y],[X,Y],[X,Y],[X,Y]] }`. `src` dalam 0..1, `dst_m` dalam meter pada bidang jalan, dan urutan titik `src[i]` harus berpasangan dengan `dst_m[i]`.
* Aturan validasi (ditolak dengan HTTP 400 jika dilanggar):
  * `id` unik di dalam `lines` dan unik di dalam `zones`; pola `^[A-Za-z0-9_-]{1,16}$`.
  * Semua koordinat bernilai `0..1`.
  * `start != end`.
  * Polygon berisi 3–32 titik.
  * `direction_deg` = `null` atau angka `0 ≤ d < 360`.
  * `homography` berisi tepat 4 titik di `src` dan 4 di `dst_m`.
  * Maksimal 8 garis dan 8 zona.

---

## 7. Skema Database (`deploy/postgres/01-init.sql`)

Dijalankan otomatis oleh entrypoint image TimescaleDB saat volume database masih kosong. Env container: `POSTGRES_DB=traffic`, `POSTGRES_USER=traffic`, `POSTGRES_PASSWORD` (dari `.env`). Command tambahan container: `-c shared_buffers=512MB -c work_mem=16MB -c timescaledb.telemetry_level=off`.

```sql
CREATE EXTENSION IF NOT EXISTS timescaledb;

-- 1. Registry kamera
CREATE TABLE IF NOT EXISTS cameras (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    stream_url    TEXT NOT NULL,
    headers       JSONB NOT NULL DEFAULT '{}'::jsonb,       -- hanya kunci "User-Agent" dan "Referer"
    target_fps    INT  NOT NULL DEFAULT 10 CHECK (target_fps BETWEEN 1 AND 15),
    source_fps    INT,                                     -- hasil ukur saat validasi (F5)
    frame_width   INT,
    frame_height  INT,
    roi_config    JSONB NOT NULL DEFAULT '{
        "lines": [{"id": "L1", "start": [0.0, 0.6], "end": [1.0, 0.6]}],
        "zones": [{"id": "Z1", "polygon": [[0.05,0.4],[0.95,0.4],[0.95,0.98],[0.05,0.98]], "direction_deg": null}],
        "homography": null
    }'::jsonb,
    is_active     BOOLEAN NOT NULL DEFAULT TRUE,             -- DELETE di API = set FALSE
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. Hitungan per garis per jendela 10 detik
CREATE TABLE IF NOT EXISTS traffic_counts (
    time          TIMESTAMPTZ NOT NULL,                      -- awal jendela (kelipatan 10 detik UTC)
    camera_id     UUID NOT NULL REFERENCES cameras(id),
    line_id       TEXT NOT NULL,
    vehicle_class TEXT NOT NULL,                             -- bicycle | car | motorcycle | bus | truck
    in_count      INT  NOT NULL DEFAULT 0,
    out_count     INT  NOT NULL DEFAULT 0,
    speed_sum     REAL NOT NULL DEFAULT 0,                   -- jumlah km/h kendaraan melintas yang punya estimasi
    speed_n       INT  NOT NULL DEFAULT 0,
    UNIQUE (camera_id, line_id, vehicle_class, time)         -- idempoten saat redelivery
);
SELECT create_hypertable('traffic_counts', 'time', if_not_exists => TRUE);

-- 3. Okupansi per zona per jendela 10 detik
CREATE TABLE IF NOT EXISTS zone_occupancy (
    time          TIMESTAMPTZ NOT NULL,
    camera_id     UUID NOT NULL REFERENCES cameras(id),
    zone_id       TEXT NOT NULL,
    occupancy_avg REAL NOT NULL,
    occupancy_max INT  NOT NULL,
    UNIQUE (camera_id, zone_id, time)
);
SELECT create_hypertable('zone_occupancy', 'time', if_not_exists => TRUE);

-- 4. Peristiwa
CREATE TABLE IF NOT EXISTS traffic_events (
    id            UUID NOT NULL,                             -- dibuat Python (uuid4)
    time          TIMESTAMPTZ NOT NULL,                      -- timestamp frame pemicu
    camera_id     UUID NOT NULL REFERENCES cameras(id),
    frame_seq     BIGINT NOT NULL,
    event_type    TEXT NOT NULL CHECK (event_type IN ('stopped_vehicle','wrong_way','congestion_spike','class_unstable')),
    zone_id       TEXT,
    track_id      INT,                                       -- NULL untuk congestion_spike
    vehicle_class TEXT,
    speed_kmh     REAL,
    dwell_seconds REAL,
    snapshot_key  TEXT,                                      -- object key di bucket cctv, NULL jika gagal
    metadata      JSONB NOT NULL DEFAULT '{}'::jsonb,
    PRIMARY KEY (id, time)
);
SELECT create_hypertable('traffic_events', 'time', if_not_exists => TRUE);
CREATE INDEX IF NOT EXISTS idx_events_cam_time ON traffic_events (camera_id, time DESC);

-- 5. Continuous aggregate 5 menit
CREATE MATERIALIZED VIEW IF NOT EXISTS traffic_counts_5m
WITH (timescaledb.continuous) AS
SELECT time_bucket('5 minutes', time) AS bucket, camera_id, line_id, vehicle_class,
       SUM(in_count)  AS total_in,
       SUM(out_count) AS total_out,
       SUM(speed_sum) AS speed_sum,
       SUM(speed_n)   AS speed_n          -- rata-rata = speed_sum / NULLIF(speed_n, 0), dihitung saat query
FROM traffic_counts
GROUP BY bucket, camera_id, line_id, vehicle_class
WITH NO DATA;

CREATE MATERIALIZED VIEW IF NOT EXISTS zone_occupancy_5m
WITH (timescaledb.continuous) AS
SELECT time_bucket('5 minutes', time) AS bucket, camera_id, zone_id,
       AVG(occupancy_avg) AS occupancy_avg,
       MAX(occupancy_max) AS occupancy_max
FROM zone_occupancy
GROUP BY bucket, camera_id, zone_id
WITH NO DATA;

SELECT add_continuous_aggregate_policy('traffic_counts_5m',
    start_offset => INTERVAL '1 hour', end_offset => INTERVAL '5 minutes',
    schedule_interval => INTERVAL '1 minute', if_not_exists => TRUE);
SELECT add_continuous_aggregate_policy('zone_occupancy_5m',
    start_offset => INTERVAL '1 hour', end_offset => INTERVAL '5 minutes',
    schedule_interval => INTERVAL '1 minute', if_not_exists => TRUE);

-- 6. Kompresi & retensi (aggregate 5m disimpan tanpa batas)
ALTER TABLE traffic_counts SET (timescaledb.compress, timescaledb.compress_segmentby = 'camera_id');
ALTER TABLE zone_occupancy SET (timescaledb.compress, timescaledb.compress_segmentby = 'camera_id');
SELECT add_compression_policy('traffic_counts', INTERVAL '7 days', if_not_exists => TRUE);
SELECT add_compression_policy('zone_occupancy', INTERVAL '7 days', if_not_exists => TRUE);
SELECT add_retention_policy('traffic_counts', INTERVAL '90 days', if_not_exists => TRUE);
SELECT add_retention_policy('zone_occupancy', INTERVAL '90 days', if_not_exists => TRUE);
SELECT add_retention_policy('traffic_events', INTERVAL '90 days', if_not_exists => TRUE);
```

**Catatan untuk dev:** setelah init, log TimescaleDB boleh menampilkan `failed to launch job ... Columnstore Policy`. Itu terjadi karena entrypoint me-restart server di tengah init, dan job akan berjalan normal pada jadwal berikutnya. Ini **bukan** bug.

**Catatan migrasi:** file `01-init.sql` hanya dijalankan saat volume masih kosong. Jika skema diubah di fase ini, hapus volume (`docker compose down -v`), **karena itu menghapus semua data**.

---

## 8. Kontrak NATS & Payload

### 8.1 Subjek & stream

| Subjek | Jenis | Pengirim | Penerima |
|---|---|---|---|
| `detections.<camera_id>` | NATS Core | go-core | python-analytics (satu subscriber `detections.>`) |
| `overlay.<camera_id>` | NATS Core | python-analytics | go-core WS hub |
| `analytics.<camera_id>` | JetStream | python-analytics | go-core DB sink |

Stream **dibuat oleh `go-core` saat start** (idempoten, `CreateOrUpdateStream`). Tidak ada script `init-streams.sh`.
* Stream `CV_ANALYTICS`: `Subjects=["analytics.*"]`, `Storage=File`, `Retention=WorkQueue`, `MaxAge=24h`, `MaxBytes=512MiB`, `Discard=Old`.
* Consumer durable `go-db-writer`: pull, `AckPolicy=Explicit`, `AckWait=30s`, `MaxDeliver=10`, `MaxAckPending=1000`, `FilterSubject="analytics.>"`.

Python hanya mem-publish ke stream ini. Jika stream belum ada (go-core belum start), publish gagal lalu diulang (§9.3.7).

### 8.2 `detections.<camera_id>` (per frame)
```json
{
  "camera_id": "0cb2c211-3639-41b9-80e5-6eb2315af128",
  "frame_seq": 1042,
  "timestamp": "2026-12-04T07:55:21.471Z",
  "fps": 8,
  "frame_w": 1280,
  "frame_h": 720,
  "roi_config": { "lines": [], "zones": [], "homography": null },
  "boxes": [
    { "x1": 0.3468, "y1": 0.3875, "x2": 0.4005, "y2": 0.5214, "conf": 0.87, "class_id": 7, "class_name": "truck" }
  ]
}
```
* `frame_seq`: dimulai 0 per kamera per proses go-core, naik 1 per frame, tanpa celah.
* `fps`: fps efektif = `min(target_fps, source_fps)`.
* `roi_config`: salinan terbaru dari DB, dikirim di setiap frame. Perubahan lewat `PATCH` berlaku di frame berikutnya.
* `boxes`: hanya kelas `1 bicycle, 2 car, 3 motorcycle, 5 bus, 7 truck` dengan `conf ≥ 0.25`. Boleh kosong `[]`, dan **frame tanpa box tetap dikirim**.

### 8.3 `overlay.<camera_id>` (per frame)
```json
{
  "camera_id": "0cb2c211-3639-41b9-80e5-6eb2315af128",
  "frame_seq": 1042,
  "timestamp": "2026-12-04T07:55:21.471Z",
  "occupancy": { "Z1": 4, "Z2": 1 },
  "tracks": [
    { "track_id": 19, "x1": 0.41, "y1": 0.52, "x2": 0.46, "y2": 0.61, "conf": 0.81,
      "class_name": "motorcycle", "speed_kmh": 28.0, "dwell_seconds": null, "alert": "wrong_way" }
  ]
}
```
* `tracks` hanya berisi track terkonfirmasi (`track_id ≥ 0`). Frame tanpa track tetap dikirim dengan `tracks: []`.
* `alert` bernilai `null`, `"wrong_way"`, atau `"stopped_vehicle"`. Aturannya ada di §9.3.5.

### 8.4 `analytics.<camera_id>`
Ada dua jenis pesan dengan struktur yang sama:
* **Pesan jendela**: dikirim saat jendela 10 detik ditutup (`counts` + `occupancy` terisi, `events` kosong).
* **Pesan event**: dikirim segera saat event terjadi (`counts` dan `occupancy` kosong).

```json
{
  "camera_id": "0cb2c211-3639-41b9-80e5-6eb2315af128",
  "window_start": "2026-12-04T07:55:20.000Z",
  "counts": [
    { "line_id": "L1", "vehicle_class": "car", "in_count": 3, "out_count": 1, "speed_sum": 102.5, "speed_n": 3 }
  ],
  "occupancy": [
    { "zone_id": "Z1", "occupancy_avg": 4.2, "occupancy_max": 6 }
  ],
  "events": [
    {
      "id": "7f1c2a9e-5d0b-4c3e-9a51-2b8f6d3e1a40",
      "time": "2026-12-04T07:55:23.346Z",
      "frame_seq": 1057,
      "event_type": "wrong_way",
      "zone_id": "Z2",
      "track_id": 19,
      "vehicle_class": "motorcycle",
      "speed_kmh": 28.0,
      "dwell_seconds": null,
      "bbox": { "x1": 0.41, "y1": 0.52, "x2": 0.46, "y2": 0.61 },
      "metadata": { "heading_deg": 4.2, "lane_deg": 180 }
    }
  ]
}
```
* `window_start` diisi di pesan jendela; di pesan event bernilai `null`.
* `counts` hanya memuat baris yang `in_count + out_count > 0`.
* `occupancy` memuat **semua** zona, termasuk yang bernilai 0.
* `bbox` untuk `congestion_spike` = `null`.

---

## 9. Spesifikasi Komponen

### 9.1 Model & Triton

#### 9.1.1 Export ONNX (CPU, boleh di mesin mana saja)
`scripts/export/pyproject.toml`:
```toml
[project]
name = "export"
version = "0"
requires-python = ">=3.12,<3.13"
dependencies = ["ultralytics==8.4.226", "torch==2.15.0", "torchvision", "onnx==1.23.2", "onnxruntime==1.32.0", "onnxslim==0.1.99"]

[tool.uv.sources]
torch = { index = "pytorch-cpu" }
torchvision = { index = "pytorch-cpu" }

[[tool.uv.index]]
name = "pytorch-cpu"
url = "https://download.pytorch.org/whl/cpu"
explicit = true
```

`scripts/export/export_onnx.py` (isi referensi ini **sudah diuji** dan menghasilkan F8–F10):
```python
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
```

Perintah (target `make export-model`), dijalankan dari root repo:
```bash
docker run --rm -v "$(pwd)/scripts/export:/w" -w /w \
  -e UV_PROJECT_ENVIRONMENT=/opt/venv -e UV_LINK_MODE=copy \
  python:3.12-slim-trixie sh -c '
    apt-get update -qq && apt-get install -y -qq libglib2.0-0 libgl1 >/dev/null &&
    pip install -q uv && uv sync -q && uv run python export_onnx.py yolo26s.pt model.onnx'
cp scripts/export/model.onnx model_repository/yolo_prod/1/model.onnx
```
Bobot `yolo26s.pt` diunduh otomatis oleh Ultralytics saat pertama kali dijalankan.

**Kriteria benar:** input model `images` UINT8 `[batch,640,640,3]`; output `output0` FLOAT `[batch,300,6]`.

#### 9.1.2 Build engine TensorRT (WAJIB di workstation GTX 1660 Super)
`scripts/build_trt_engine.sh`:
```bash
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
```
`model.plan` hanya valid untuk GPU dan versi TensorRT yang sama. **DILARANG** menyalin `model.plan` dari mesin lain atau dari versi image lain.

#### 9.1.3 `model_repository/yolo_prod/config.pbtxt`
```protobuf
name: "yolo_prod"
platform: "tensorrt_plan"
max_batch_size: 4
default_model_filename: "model.plan"
input [
  { name: "images" data_type: TYPE_UINT8 dims: [ 640, 640, 3 ] }
]
output [
  { name: "output0" data_type: TYPE_FP32 dims: [ 300, 6 ] }
]
instance_group [ { count: 1 kind: KIND_GPU gpus: [ 0 ] } ]
```
* **DILARANG** menambahkan blok `dynamic_batching`, karena batching dikerjakan go-core.
* Model hasil *fine-tune* nanti diletakkan di `yolo_prod/2/model.plan`. Triton otomatis memakai versi tertinggi saat restart.

#### 9.1.4 Service `triton-server`
```text
command: tritonserver --model-repository=/models
         --pinned-memory-pool-byte-size=268435456
         --cuda-memory-pool-byte-size=0:536870912
         --log-verbose=0
volumes: ./model_repository:/models:ro
GPU:     deploy.resources.reservations.devices: [{ driver: nvidia, count: 1, capabilities: [gpu] }]
health:  curl -fs http://localhost:8000/v2/models/yolo_prod/ready
```

### 9.2 `go-core`

#### 9.2.1 Umum
* HTTP server: `net/http` dengan pola route Go 1.22+ (misalnya `mux.HandleFunc("GET /api/cameras/{id}", ...)`). Framework web **DILARANG**.
* Logging: `log/slog` format JSON. Setiap log yang berkaitan dengan kamera wajib memiliki atribut `camera_id`.
* Saat start, berurutan:
  1. Baca config.
  2. Koneksi DB.
  3. Koneksi NATS dan buat stream/consumer.
  4. Koneksi S3 dan buat bucket `cctv` jika belum ada.
  5. Tunggu Triton model ready (retry tiap 2 detik, maksimal 5 menit).
  6. Muat semua kamera `is_active=true` dan jalankan pipeline-nya.
  7. Buka HTTP.
* Graceful shutdown pada SIGTERM, berurutan:
  1. Tutup HTTP (timeout 10 detik).
  2. Hentikan semua fetcher dan decoder kamera.
  3. Selesaikan batch yang sedang berjalan.
  4. Flush DB sink.
  5. Tutup NATS dan DB.

#### 9.2.2 REST API
Semua respons JSON. Error memakai format `{"error": "<pesan>"}` dengan kode HTTP yang sesuai.
**Token:** `POST`, `PATCH`, dan `DELETE` **WAJIB** membawa header `Authorization: Bearer <API_TOKEN>`; jika tidak, balas 401. `GET` tidak memakai token karena semua port hanya terbuka di `127.0.0.1`.

| Method & path | Perilaku |
|---|---|
| `POST /api/cameras` | Body `{name, stream_url, headers?, target_fps?}`. Jalankan validasi §9.2.3 (maksimal 20 detik). Jika lolos, simpan ke DB beserta `source_fps`, `frame_width`, `frame_height`, jalankan pipeline kamera, lalu balas 201 berisi objek kamera. Jika gagal, balas 422 dengan alasan. Batas **2 kamera aktif**: kamera ketiga ditolak dengan 409. |
| `GET /api/cameras` | Semua kamera `is_active=true`, ditambah field `status`: `"running"`, `"retrying"`, atau `"stopped"`. |
| `GET /api/cameras/{id}` | Detail satu kamera + `status`. |
| `PATCH /api/cameras/{id}` | Field yang boleh diubah: `name`, `headers`, `target_fps`, `roi_config`, `is_active`. Perubahan `headers` atau `target_fps` me-restart pipeline. `roi_config` langsung dipakai di frame berikutnya tanpa restart. `is_active=false` menghentikan pipeline. Kolom `updated_at` selalu diperbarui. |
| `DELETE /api/cameras/{id}` | Set `is_active=false` dan hentikan pipeline. Balas 204. Data historis tetap disimpan. |
| `GET /api/cameras/{id}/stats?from=<iso>&to=<iso>` | Gabungan `traffic_counts_5m` dan `zone_occupancy_5m` pada rentang itu. Default 24 jam terakhir, maksimal 31 hari. Kecepatan rata-rata = `speed_sum / NULLIF(speed_n,0)`. |
| `GET /api/cameras/{id}/events?from&to&type&limit` | Dari `traffic_events`, urut `time DESC`, `limit` default 100 dan maksimal 500. |
| `GET /api/cameras/{id}/thumbnail` | Stream object `thumbnails/<id>.jpg` (`image/jpeg`). Balas 404 jika belum ada. |
| `GET /api/hard-examples?camera_id&cursor&limit` | Memakai `ListObjectsV2` dengan prefix `hard-examples/images/` (difilter dengan awalan `<camera_id>_` jika ada), `limit` default 50. Tiap item berisi `image_key`, `label_key`, `trigger`, `time`, dan `boxes` hasil parsing file label. `cursor` = `StartAfter`. |
| `GET /files/{key...}` | Stream object dari bucket `cctv`. Hanya prefix `thumbnails/`, `events/`, `hard-examples/` yang diizinkan; key mengandung `..` atau prefix lain dibalas 404. |
| `GET /hls/{id}/index.m3u8`, `GET /hls/{id}/init/{n}.mp4`, `GET /hls/{id}/seg/{seq}.{ext}` | HLS untuk browser (§9.2.10). |
| `GET /ws/overlay/{id}` | WebSocket overlay (§9.2.11). |
| `GET /metrics` | Prometheus. |
| `GET /healthz` | 200 jika DB, NATS, dan Triton terhubung; selain itu 503. |

#### 9.2.3 Validasi kamera (`POST`, dan diulang saat pipeline start/restart)
Urutan wajib. Jika satu langkah gagal, validasi berhenti dan alasannya dikembalikan.
1. `stream_url` memakai skema `https`, panjang ≤ 2048, dan tanpa userinfo (`user:pass@`).
2. `headers`: hanya kunci `User-Agent` dan `Referer`; nilai ≤ 512 karakter; **tidak boleh mengandung `\r` atau `\n`**.
3. Unduh playlist lewat HTTP client aman (§10) dengan timeout 10 detik.
4. Jika playlist berisi `#EXT-X-STREAM-INF` (master), pilih varian dengan `BANDWIDTH` tertinggi, lalu unduh playlist varian itu. URL relatif di-resolve terhadap URL playlist yang memuatnya.
5. Tolak jika playlist varian mengandung: `#EXT-X-KEY` dengan `METHOD` selain `NONE`, `#EXT-X-BYTERANGE`, `#EXT-X-ENDLIST` (bukan live), atau `#EXT-X-PLAYLIST-TYPE:VOD`.
6. Unduh segmen **terakhir** (beserta init dari `#EXT-X-MAP` jika ada).
7. Jalankan ffprobe dengan stdin = `init + segmen` (atau segmen saja untuk TS):
   ```bash
   ffprobe -v error -count_frames -select_streams v:0 \
     -show_entries stream=codec_name,width,height,nb_read_frames -of json -i pipe:0
   ```
8. Syarat lolos: `codec_name` = `h264` atau `hevc`, `width`/`height` > 0, `nb_read_frames` > 0.
9. `source_fps = round(nb_read_frames / EXTINF_segmen)`, dibatasi `1..30`. Untuk Semarang hasilnya `8` (F5).

#### 9.2.4 HLS Fetcher (satu goroutine per kamera)
State per kamera:
* `variantURL`
* `targetDuration`
* `lastSeq` (awal `-1`)
* `segments`: map `mediaSeq → {uri, duration, pdt, initID, ext, discontinuity}`
* `inits`: map `initID → bytes`
* `segment cache`: **10 segmen terakhir** (bytes)

Loop:
1. Unduh playlist varian. Timeout 10 detik.
2. Parse baris demi baris:
   * `#EXT-X-TARGETDURATION:<n>`
   * `#EXT-X-MEDIA-SEQUENCE:<n>`. Jika tag ini tidak ada, nilainya 0.
   * `#EXT-X-MAP:URI="..."`. Berlaku untuk segmen-segmen berikutnya. `initID` = indeks urut URI init unik.
   * `#EXT-X-PROGRAM-DATE-TIME:<iso>`. Berlaku untuk segmen berikutnya saja.
   * `#EXT-X-DISCONTINUITY`. Berlaku untuk segmen berikutnya.
   * `#EXTINF:<durasi>,`. Baris non-`#` berikutnya adalah URI segmen. Nomor urutnya = media sequence + indeks.
   * `ext` = `mp4` jika ada MAP aktif (fMP4), selain itu `ts`.
3. **PDT kanonik** (dihitung **sekali** per media sequence lalu disimpan; **DILARANG** diubah setelahnya):
   * Jika segmen punya tag PDT sendiri, pakai nilai itu.
   * Jika tidak ada, tetapi segmen sebelumnya (`seq-1`) sudah punya PDT kanonik: `pdt = pdt(seq-1) + duration(seq-1)`.
   * Jika tidak ada, tetapi ada segmen berikutnya di playlist yang sama ber-PDT: mundur, `pdt = pdt(berikutnya) − jumlah durasi di antaranya`.
   * Jika playlist sama sekali tidak punya PDT: segmen **terakhir** (live edge) dari playlist pertama yang pernah dilihat mendapat `pdt = waktu unduh playlist − duration(segmen itu)`. Segmen sebelumnya di playlist itu dihitung mundur, dan segmen berikutnya dirangkai maju.
4. **Segmen baru** = `seq > lastSeq`.
   * Pada putaran **pertama** setelah start, hanya segmen **terakhir** yang diproses; segmen lebih lama di-skip (mulai dari live edge).
   * Jika ada lebih dari 3 segmen baru sekaligus (misalnya setelah lag), proses hanya 3 terakhir dan tandai yang pertama dengan `discontinuity=true`.
5. Untuk setiap segmen baru, urut naik:
   1. Unduh init jika `initID` belum ada di cache, lalu unduh segmen. Timeout 20 detik, retry 2× dengan jeda 1 detik.
   2. Simpan ke segment cache.
   3. Kirim ke decoder (§9.2.5) **dan tunggu sampai selesai** (decode berurutan per kamera).
   4. Set `lastSeq = seq`.
6. Tidur `max(1s, targetDuration/2)`, lalu ulangi dari langkah 1.

**Watchdog / error:**
* Jika satu putaran gagal (HTTP error, parse error, decode error), tunggu dengan backoff `1s, 2s, 4s, 8s, 16s, 30s, 30s, …` lalu ulangi. Status kamera = `retrying`. Backoff di-reset setelah 60 detik berturut-turut tanpa error.
* Jika tidak ada segmen baru selama `3 × targetDuration`, anggap error dan masuk backoff.
* Setiap kali pipeline restart (atau setelah 5 error berturut-turut), jalankan ulang validasi §9.2.3. Jika resolusi atau `source_fps` berubah, perbarui DB dan hitung ulang letterbox.
* Metrik: `ingest_segments_total`, `ingest_errors_total{stage}` (`playlist|download|decode`), `ingest_up` (0/1), `ingest_segment_age_seconds` (umur = sekarang − PDT segmen terakhir yang diproses).

#### 9.2.5 Decoder (ffmpeg per segmen)
* Input stdin = `init bytes + segment bytes` untuk fMP4, atau `segment bytes` saja untuk TS.
* Perintah (urutan argumen **wajib** sama persis):
  ```bash
  ffmpeg -hide_banner -loglevel error -nostdin -threads 1 \
    -i pipe:0 \
    -filter_threads 1 \
    -vf "fps=<FPS>,scale=<NW>:<NH>,pad=640:640:<PX>:<PY>:color=0x727272" \
    -pix_fmt rgb24 -f rawvideo pipe:1
  ```
  * `<FPS>` = `min(target_fps, source_fps)`. Nilai di atas `source_fps` **DILARANG** (F5).
  * `<NW>,<NH>,<PX>,<PY>` dari §6.2. Contoh Semarang: `fps=8,scale=640:360,pad=640:640:0:140:color=0x727272` (sudah diuji).
* Baca stdout dengan `io.ReadFull` per **1.228.800 byte**. Frame ke-`i` (mulai 0) mendapat `timestamp = pdt + i/FPS` dan `frame_seq` berikutnya. Jika sisa byte di akhir tidak genap satu frame, buang dan catat sebagai error decode.
* Timeout proses 30 detik (`exec.CommandContext`). stderr ffmpeg (maksimal 4 KB) dicatat di log jika exit code ≠ 0.
* Frame **immutable** setelah dibuat (`[]byte` baru per frame, tanpa `sync.Pool`; GC + `GOMEMLIMIT` sudah cukup).
* Frame dimasukkan ke:
  1. **Frame Queue** kamera: FIFO kapasitas **64**. Jika penuh, frame **baru** dibuang dan `frames_dropped_total{camera_id}` bertambah.
  2. **Frame Ring** kamera: 64 frame terakhir berindeks `frame_seq`, dipakai untuk snapshot dan hard example.
* Metrik: `decode_seconds` (histogram), `frames_decoded_total`.

#### 9.2.6 Batcher (satu goroutine global)
```text
loop:
  tunggu sampai minimal satu Frame Queue berisi frame (atau context dibatalkan)
  ambil frame round-robin: dari tiap kamera ambil 1 frame TERTUA, ulangi putaran sampai 4 frame atau semua queue kosong
  salin frame ke satu buffer batch [N*1.228.800] (buffer ini dipakai ulang)
  panggil Triton (§9.2.7), timeout 5 detik
  jika error: log, metrik infer_errors_total++, buang batch ini, lanjut
  jika sukses: post-process per frame (§9.2.7), publish ke NATS (§9.2.8), lalu cek pemicu hard example A (§9.2.12)
```
* **Hanya satu request Triton yang sedang berjalan pada satu waktu.** Ini menjamin urutan frame per kamera.
* Metrik: `infer_latency_seconds` (histogram), `infer_batch_size` (histogram), `infer_errors_total`.

#### 9.2.7 Client Triton
Generate kode Go (target `make gen-proto`; hasilnya di-commit ke `internal/inference/tritonpb`; sudah diuji, F19):
```bash
git clone --depth 1 --branch r26.04 https://github.com/triton-inference-server/common.git /tmp/triton-common
P=traffic/go-core/internal/inference/tritonpb
protoc -I /tmp/triton-common/protobuf \
  --go_out=internal/inference/tritonpb --go_opt=paths=source_relative \
  --go_opt=Mgrpc_service.proto=$P --go_opt=Mmodel_config.proto=$P --go_opt=Mhealth.proto=$P \
  --go-grpc_out=internal/inference/tritonpb --go-grpc_opt=paths=source_relative \
  --go-grpc_opt=Mgrpc_service.proto=$P --go-grpc_opt=Mmodel_config.proto=$P --go-grpc_opt=Mhealth.proto=$P \
  grpc_service.proto model_config.proto
```
(Jalankan dari folder `go-core/`. `protoc-gen-go` dan `protoc-gen-go-grpc` di-install via `go install ...@latest`.)

Request:
```text
ModelInferRequest{
  ModelName: "yolo_prod",
  Inputs:  [{ Name: "images", Datatype: "UINT8", Shape: [N, 640, 640, 3] }],
  Outputs: [{ Name: "output0" }],
  RawInputContents: [ <N * 1.228.800 byte, frame berurutan> ],
}
```
* Koneksi gRPC: `grpc.WithTransportCredentials(insecure.NewCredentials())`, `grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(16<<20), grpc.MaxCallSendMsgSize(16<<20))`.
* Response: `RawOutputContents[0]` = `N × 300 × 6` float32 **little-endian**.

Post-process per frame `b`, baris `k`, dengan `row = out[b][k] = (x1,y1,x2,y2,conf,cls)`:
1. Jika `conf < 0.25`, lewati baris ini.
2. `class_id = int(round(cls))`. Jika bukan `1, 2, 3, 5, 7`, lewati.
3. Un-letterbox (§6.2). Jika lebar atau tinggi hasilnya ≤ 0, lewati.
4. `class_name`: `1:"bicycle"`, `2:"car"`, `3:"motorcycle"`, `5:"bus"`, `7:"truck"`.

#### 9.2.8 Publish deteksi
* Pakai NATS Core: `nc.Publish("detections."+cameraID, json)`. Jika gagal, naikkan `nats_publish_errors_total` dan lanjut (tidak di-retry).
* `roi_config` diambil dari cache in-memory per kamera yang diperbarui saat `PATCH`.

#### 9.2.9 DB Sink
Loop:
1. `Fetch(100, MaxWait 1s)` dari consumer `go-db-writer`.
2. Untuk setiap pesan event (§9.2.12), buat snapshot. Upload ke S3 dilakukan **sinkron** dengan timeout 5 detik. Jika gagal, `snapshot_key = NULL`.
3. Semua baris dari semua pesan ditulis dalam **satu transaksi** memakai `pgx.Batch`:
   * `INSERT INTO traffic_counts ... ON CONFLICT (camera_id, line_id, vehicle_class, time) DO NOTHING`
   * `INSERT INTO zone_occupancy ... ON CONFLICT (camera_id, zone_id, time) DO NOTHING`
   * `INSERT INTO traffic_events ... ON CONFLICT (id, time) DO NOTHING`
4. Jika commit sukses, `Ack()` semua pesan. Jika gagal, `NakWithDelay(5s)` semua pesan dan catat di log.
5. Pesan dengan JSON rusak: `Term()` (tidak dikirim ulang) dan catat di log.
6. Event `class_unstable` juga memicu hard example B (§9.2.12).

* `CopyFrom` **DILARANG** dipakai, karena tidak mendukung `ON CONFLICT` sehingga redelivery akan menggandakan data.
* Metrik: `db_sink_rows_total{table}`, `db_sink_errors_total`, `db_sink_lag_seconds` (= sekarang − waktu publish JetStream pesan tertua dalam batch).

#### 9.2.10 HLS untuk browser
`GET /hls/{id}/index.m3u8` **membangun playlist sendiri** dari state fetcher. Playlist hanya berisi **6 segmen terakhir yang sudah selesai di-decode dan dikirim ke batcher**:
```text
#EXTM3U
#EXT-X-VERSION:7
#EXT-X-TARGETDURATION:<targetDuration upstream>
#EXT-X-MEDIA-SEQUENCE:<seq segmen pertama yang dicantumkan>
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-MAP:URI="/hls/<id>/init/<initID>.mp4"          (hanya fMP4; tulis ulang setiap initID berubah)
#EXT-X-PROGRAM-DATE-TIME:<PDT kanonik, ISO ms Z>       (WAJIB di SETIAP segmen)
#EXTINF:<durasi 3 desimal>,
/hls/<id>/seg/<seq>.<ext>
...
```
* Sisipkan `#EXT-X-DISCONTINUITY` sebelum segmen yang `discontinuity=true`, sebelum segmen yang `initID`-nya berbeda dari segmen sebelumnya, atau jika ada celah nomor seq.
* Header respons: `Content-Type: application/vnd.apple.mpegurl`, `Cache-Control: no-cache`.
* `init` dan `seg` dilayani dari cache: content-type `video/mp4` atau `video/mp2t`, `Cache-Control: max-age=60`. Jika tidak ada di cache, balas 404.
* Browser **tidak pernah** mengakses portal secara langsung.

#### 9.2.11 WebSocket overlay hub
* Pakai `github.com/coder/websocket`. Hub subscribe NATS `overlay.<id>` saat klien pertama untuk kamera itu terhubung, dan unsubscribe saat klien terakhir terputus.
* Pesan NATS diteruskan apa adanya (teks JSON).
* Buffer kirim per klien = 256 pesan. Jika penuh, putus klien itu dengan status `1008`.
* Metrik: `ws_clients` (gauge).

#### 9.2.12 Storage (SeaweedFS lewat `minio-go`)
* Client: endpoint `seaweedfs:8333`, `Secure=false`, `BucketLookup=minio.BucketLookupPath`, credential dari env, region `us-east-1`.
* JPEG dibuat dari area **non-pad** frame (crop `x∈[px,px+nw)`, `y∈[py,py+nh)`), memakai `image/jpeg` kualitas 85. Hasilnya berukuran `nw×nh` dengan rasio aspek asli.
* **Upload async** (thumbnail dan hard example): channel kapasitas 32 dengan 2 worker. Jika channel penuh, buang upload dan naikkan `storage_upload_dropped_total`.

Layout object (bucket `cctv`):
```text
thumbnails/<camera_id>.jpg
events/<camera_id>/<yyyy-mm-dd>/<event_id>.jpg
hard-examples/images/<camera_id>_<yyyymmddTHHMMSSZ>_<frame_seq>.jpg
hard-examples/labels/<camera_id>_<yyyymmddTHHMMSSZ>_<frame_seq>.txt
```

1. **Thumbnail:** setiap 30 detik (jam dinding) per kamera, dari frame terbaru di Ring.
2. **Snapshot event:** dari Ring berdasarkan `frame_seq` event. Jika frame itu sudah tergeser, pakai frame dengan `frame_seq` terdekat. Jika Ring kosong, tanpa snapshot. `congestion_spike` memakai frame terbaru.
3. **Hard example:**
   * Pemicu A (di batcher): ada box dengan `0.30 ≤ conf ≤ 0.55`. Maksimal 1 per kamera per 5 menit.
   * Pemicu B (di DB sink): event `class_unstable`. Maksimal 1 per kamera per 5 menit, dengan penghitung terpisah dari A.
   * Image = JPEG dari frame tersebut. Label = **semua** box frame itu (`conf ≥ 0.25`, lima kelas kendaraan), satu baris per box: `<class_id> <cx> <cy> <w> <h>` dengan 6 desimal. `cx = (x1+x2)/2`, `w = x2−x1` (sudah 0..1). `class_id` = id COCO.
   * Untuk pemicu B, box frame diambil dari cache deteksi terakhir per `frame_seq` (simpan box untuk 64 frame terakhir di samping Ring).
   * Metadata object S3 `x-amz-meta-trigger: A|B`.
4. **Cleanup harian** (jam 03:00 waktu lokal container): hapus object `events/<cam>/<tanggal>/` yang lebih tua dari 90 hari. Hard example **tidak** dihapus.

Metrik: `storage_upload_total{kind}`, `storage_upload_errors_total{kind}`, `storage_upload_dropped_total`.

#### 9.2.13 Ringkasan metrik `go-core`
Seluruh metrik §9.2.4 sampai §9.2.12, ditambah runtime Go bawaan `client_golang`. Label `camera_id` dipakai hanya pada metrik per kamera.

### 9.3 `python-analytics`

#### 9.3.1 Struktur proses
* Satu proses, satu loop `asyncio`.
* Koneksi NATS `NATS_URL` dengan reconnect tanpa batas.
* `sub = await nc.subscribe("detections.>")`, lalu `async for msg in sub.messages:` memproses **satu per satu, berurutan**.
* `prometheus_client.start_http_server(9100)`.
* SIGTERM: berhenti menerima, flush semua jendela terbuka (§9.3.6), `await nc.drain()`, lalu keluar.

#### 9.3.2 State per kamera (`CameraProcessor`)
* Dibuat saat pesan pertama dari `camera_id` tersebut datang. Dihapus jika tidak ada pesan selama 5 menit (jam dinding); jendela yang masih terbuka di-flush dulu.
* **Reset penuh** (tracker, semua state perilaku, histori okupansi; jendela terbuka di-flush dulu) jika:
  * `frame_seq < last_seq` (go-core restart), **atau**
  * `timestamp − last_timestamp > 3 detik` (celah), **atau**
  * `frame_w`, `frame_h`, atau `fps` berubah.
* Frame dengan `frame_seq == last_seq` dibuang (duplikat) dan `analytics_frames_dropped_total{reason="duplicate"}` bertambah.
* Jika `roi_config` berubah (bandingkan JSON-nya), buat ulang objek `LineZone`/`PolygonZone`/homography. Hitungan jendela berjalan tetap dipertahankan untuk id yang masih ada.

#### 9.3.3 Per frame, berurutan
1. Ubah box ke piksel frame asli (§6.1) dan buat `sv.Detections(xyxy, confidence, class_id)`. Jika box kosong, pakai `sv.Detections.empty()`.
2. Tracking:
   ```python
   tracker = trackers.ByteTrackTracker(
       frame_rate=fps,
       lost_track_buffer=int(fps * 4),        # 4 detik
       track_activation_threshold=0.4,
       high_conf_det_threshold=0.4,
       minimum_consecutive_frames=2,
   )
   tracked = tracker.update(dets, timestamp=<timestamp frame dalam detik epoch>)
   tracked = tracked[tracked.tracker_id >= 0]   # F12, WAJIB
   ```
   (Ambang `0.4` *boleh disetel*. Ambang default library 0.6/0.7 terlalu tinggi untuk CCTV jarak jauh, sehingga banyak kendaraan tidak pernah dilacak.)
3. Riwayat per track (simpan maksimal 10 detik terakhir): `(timestamp, bottom_center_px, class_id)`. **Kelas track** = kelas mayoritas dari 10 entri terakhir; jika seri, pakai kelas terbaru.
4. **Garis:** untuk tiap garis, `crossed_in, crossed_out = line_zone.trigger(tracked)`. Untuk tiap index yang `True`, tambahkan 1 ke `in_count` atau `out_count` dari `(line_id, kelas track)` di jendela berjalan. Jika track punya kecepatan saat itu (§9.3.5), tambahkan ke `speed_sum` dan naikkan `speed_n`.
   * Pembuatan objek: `sv.LineZone(start=sv.Point(x1*W, y1*H), end=sv.Point(x2*W, y2*H))` dengan anchor default.
5. **Zona:** untuk tiap zona, `mask = polygon_zone.trigger(tracked)`; okupansi = `mask.sum()`.
   * Pembuatan objek: `sv.PolygonZone(polygon=np.round(np.array(poly) * [W, H]).astype(np.int64))`.
   * Simpan okupansi frame ini untuk agregasi jendela.
   * Zona sebuah track = zona **pertama** (urutan di `roi_config`) yang memuatnya, atau `None`.
6. Evaluasi perilaku (§9.3.5).
7. Publish overlay (§8.3). Kirim `x1..y2` kembali dalam bentuk 0..1.
8. Penutupan jendela (§9.3.6) dilakukan **sebelum langkah 1**: jika `window_start` frame ini lebih besar dari jendela berjalan, tutup jendela lama dulu. Frame ini (hitungan dan okupansinya) masuk ke jendela **baru**.

#### 9.3.4 Geometri
* `bottom_center = ((x1+x2)/2, y2)` dalam piksel frame asli.
* `diag = sqrt(W² + H²)`.
* Posisi track pada "t − Δ" = entri riwayat dengan timestamp terdekat ke `t − Δ`, asalkan selisihnya ≤ `0,5 × Δ`. Jika tidak ada, nilainya dianggap tidak tersedia.

#### 9.3.5 Perilaku (semua waktu memakai timestamp frame)
1. **`stopped_vehicle`**
   * Syarat stasioner: track berada di zona mana pun, umur track ≥ 3 detik, dan jarak bottom-center antara `t` dan `t−3s` < `0,01 × diag`.
   * Saat pertama kali stasioner, `stationary_since = t`. Saat syarat tidak terpenuhi, `stationary_since = None`.
   * `dwell_seconds = t − stationary_since` (atau `null`).
   * Event dipicu saat `dwell_seconds ≥ 30`, **sekali per track**.
   * `alert = "stopped_vehicle"` selama `dwell_seconds ≥ 30`.
2. **`wrong_way`**
   * Hanya untuk track yang berada di zona dengan `direction_deg ≠ null`.
   * Vektor = bottom-center `t` − bottom-center `t−1s`. Abaikan jika panjangnya < `0,03 × diag` (bergerak terlalu pelan).
   * Hitung deviasi (§6.5). Jika deviasi > 135°, `wrong_count += 1`; selain itu `wrong_count = 0`.
   * Event dipicu saat `wrong_count` mencapai **5**, **sekali per track**. Sertakan `metadata = {heading_deg, lane_deg}`.
   * `alert = "wrong_way"` selama `wrong_count ≥ 5`. Jika kedua alert aktif, `wrong_way` yang dipakai.
3. **Kecepatan (estimasi)**
   * Hanya jika `homography ≠ null`.
   * `M = cv2.getPerspectiveTransform(src_px.astype(np.float32), dst_m.astype(np.float32))`, dengan `src_px` = `src × [W,H]`.
   * Proyeksikan bottom-center `t` dan `t−1s` memakai `cv2.perspectiveTransform`, lalu `v = jarak_meter / Δt × 3.6`.
   * Abaikan sampel jika `Δt < 0,5` atau `v > 200`.
   * `speed_kmh` track = median dari 5 sampel terakhir (minimal 3 sampel; jika kurang, `null`).
4. **`congestion_spike`** (per zona)
   * Histori = `occupancy_avg` dari 180 jendela terakhir (30 menit).
   * Aktif setelah ada ≥ 90 jendela.
   * Event dipicu jika jendela yang baru ditutup memenuhi `occupancy_avg > μ + 2σ` **dan** `occupancy_avg ≥ 3`, dengan `μ`, `σ` dihitung dari histori **sebelum** jendela itu. `σ` = standar deviasi **populasi** (`np.std`, `ddof=0`).
   * Cooldown 5 menit (timestamp) per zona.
   * Event: `track_id=null`, `vehicle_class=null`, `bbox=null`, `metadata={occupancy_avg, mean, std}`, `frame_seq` = frame terakhir jendela.
5. **`class_unstable`**
   * Dipicu jika umur track ≥ 2 detik dan, dalam 10 entri kelas terakhir, kelas berganti (`kelas[i] ≠ kelas[i-1]`) ≥ 3 kali.
   * **Sekali per track.**

Semua event: `id = str(uuid4())`, `time` = timestamp frame pemicu, `frame_seq` frame pemicu, `vehicle_class` = kelas track, dan `bbox` dalam 0..1. Event langsung di-publish sebagai pesan event (§8.4).

#### 9.3.6 Jendela 10 detik
* `window_start = floor(timestamp_epoch / 10) × 10` (UTC).
* Saat frame pertama dengan `window_start` lebih besar dari jendela berjalan datang, tutup jendela berjalan:
  * `counts`: baris yang tidak nol.
  * `occupancy`: per zona, `occupancy_avg` = rata-rata okupansi semua frame di jendela itu dan `occupancy_max` = maksimumnya. Zona tanpa frame tidak dikirim.
  * Evaluasi `congestion_spike` lalu publish.
* Flush paksa saat reset, saat processor dihapus, dan saat shutdown.

#### 9.3.7 Publish
* Overlay: `await nc.publish("overlay."+cam, json)`.
* Analytics: `await js.publish("analytics."+cam, json)` dan tunggu ack. Jika gagal, retry 3× dengan jeda 1/2/4 detik; setelah itu log error dan naikkan `analytics_publish_errors_total`.

#### 9.3.8 Metrik Python
* `analytics_frames_total{camera_id}`
* `analytics_frames_dropped_total{camera_id,reason}` (`duplicate`)
* `analytics_resets_total{camera_id,reason}` (`seq|gap|params`)
* `analytics_process_seconds` (histogram per frame)
* `analytics_detection_lag_seconds` (gauge per kamera = sekarang − timestamp frame)
* `analytics_active_tracks{camera_id}`
* `analytics_events_total{camera_id,event_type}`
* `analytics_publish_errors_total`

#### 9.3.9 Dockerfile
```dockerfile
FROM python:3.12-slim-trixie
RUN apt-get update && apt-get install -y --no-install-recommends libgl1 libglib2.0-0 libxcb1 && rm -rf /var/lib/apt/lists/*
RUN pip install --no-cache-dir uv
WORKDIR /app
COPY pyproject.toml uv.lock ./
RUN uv sync --frozen --no-dev
COPY src ./src
ENV PYTHONUNBUFFERED=1
CMD ["uv", "run", "--frozen", "python", "-m", "analytics_worker.main"]
```

### 9.4 `frontend`

#### 9.4.1 Umum
* React 18 + Vite + TypeScript + Tailwind + shadcn/ui; grafik ECharts; editor `react-konva`; video `hls.js@1.7.4`.
* **Same-origin.** Semua request ke path relatif `/api`, `/hls`, `/files`, `/ws`.
  * Produksi: `nginx.conf` mem-proxy keempat path itu ke `go-core:8090` (untuk `/ws`, sertakan header `Upgrade`/`Connection`).
  * Dev: `vite.config.ts` `server.proxy` ke `http://127.0.0.1:8090` (`/ws` dengan `ws: true`).
* Token API untuk POST/PATCH/DELETE diisi user di halaman Settings sederhana dan disimpan di `localStorage`.

#### 9.4.2 `HlsOverlayPlayer.tsx` (komponen terpenting)
* `new Hls({ liveSyncDurationCount: 3, lowLatencyMode: false })`, lalu `loadSource('/hls/<id>/index.m3u8')`. `<video muted autoplay playsinline>`.
* WebSocket `/ws/overlay/<id>`. Setiap pesan di-parse lalu dimasukkan ke **ring buffer di `useRef`** (bukan `useState`), urut `timestamp`. Buang paket yang lebih tua dari 60 detik relatif ke paket terbaru.
* Loop `requestAnimationFrame`:
  1. `const now = hls.playingDate` (F20). Jika `null`, bersihkan canvas.
  2. Cari paket dengan `|paket.timestamp − now|` terkecil. Jika selisihnya > `max(150, 600 / fps)` ms, bersihkan canvas dan jangan gambar apa pun.
  3. Hitung area konten video (`object-fit: contain`): `s = min(elW/vw, elH/vh)`, `ox = (elW − vw·s)/2`, `oy = (elH − vh·s)/2`, dengan `vw = video.videoWidth`, `vh = video.videoHeight`. Koordinat layar = `ox + x·vw·s`, `oy + y·vh·s`.
  4. Gambar setiap track: kotak (hijau, atau **merah** jika `alert ≠ null`), label `#<track_id> <class_name>`, plus `<speed> km/h` jika tersedia.
  5. Pojok kiri atas: okupansi per zona.
* Canvas mengikuti ukuran elemen video (`ResizeObserver`) dan `devicePixelRatio`.
* Saat unmount: `hls.destroy()`, tutup WebSocket, `cancelAnimationFrame`.
* Reconnect WebSocket otomatis dengan backoff 1–10 detik.

#### 9.4.3 `RoiEditorCanvas.tsx`
* Latar belakang = `/api/cameras/<id>/thumbnail` (dimuat ulang dengan tombol "refresh"). Koordinat disimpan dalam 0..1.
* Fitur:
  * Tambah/hapus/geser garis, dengan label **IN**/**OUT** di kedua sisi sesuai §6.4 dan tombol "tukar arah".
  * Tambah/hapus zona, geser titik, serta tambah/hapus titik.
  * Per zona: toggle "cek lawan arah", lalu panah arah yang bisa diputar (snap 5°).
  * Mode homography: 4 titik berlabel 1–4, masing-masing dengan input X/Y meter.
* Tombol "Simpan" mengirim `PATCH /api/cameras/<id>` dengan `roi_config`. Validasi §6.6 juga dijalankan di sisi klien sebelum kirim.

#### 9.4.4 Halaman
* **`Dashboard`**:
  * Grid 1×1 / 2×1 berisi `HlsOverlayPlayer` untuk kamera aktif.
  * Panel alert berisi 20 event terbaru dari `/api/cameras/<id>/events` (polling 10 detik) dengan thumbnail snapshot (`/files/<snapshot_key>`).
  * Status kamera dari `GET /api/cameras`.
* **`CameraDetail`**: player, `RoiEditorCanvas`, form edit (nama, header, target fps), dan `AnalyticsCharts`.
* **`AnalyticsCharts`** (data dari `/stats`):
  * Arus in/out per garis per kelas (stacked bar per 5 menit).
  * Komposisi kelas (donut).
  * Kecepatan rata-rata (line, hanya jika ada data).
  * Okupansi per zona (line).
  * Heatmap jam × hari (total kendaraan) untuk 7 hari terakhir.
  * Label kecepatan selalu "Estimasi".
* **`ActiveLearning`**: galeri dari `/api/hard-examples` dengan box label digambar di atas gambar, filter kamera dan trigger, serta pagination via `cursor`.
* **`Settings`**: input API token.

### 9.5 Infrastruktur

#### 9.5.1 `.env.example`
```dotenv
POSTGRES_PASSWORD=change-me
GRAFANA_RO_PASSWORD=change-me
API_TOKEN=change-me-long-random
S3_ACCESS_KEY=gocore
S3_SECRET_KEY=change-me-long-random
GRAFANA_ADMIN_PASSWORD=change-me
```
Env `go-core` (diset di compose):
* `DATABASE_URL=postgres://traffic:${POSTGRES_PASSWORD}@timescaledb:5432/traffic?sslmode=disable`
* `NATS_URL=nats://nats:4222`
* `TRITON_GRPC_ADDR=triton-server:8001`
* `S3_ENDPOINT=seaweedfs:8333`
* `S3_ACCESS_KEY`, `S3_SECRET_KEY`
* `S3_BUCKET=cctv`
* `API_TOKEN`
* `HTTP_ADDR=:8090`
* `GOMEMLIMIT=800MiB`

Env `python-analytics`: `NATS_URL=nats://nats:4222`, `METRICS_PORT=9100`.

#### 9.5.2 Ringkasan `docker-compose.yml`
* Semua service: `restart: unless-stopped`, `mem_limit` sesuai §4.1, dan **semua `ports` diawali `127.0.0.1:`**.
* `nats`: `command: ["-js", "-sd", "/data", "-m", "8222"]`, volume `nats-data:/data`.
* `timescaledb`: volume `pg-data`, `./deploy/postgres:/docker-entrypoint-initdb.d:ro`, healthcheck `pg_isready -U traffic`.
* `seaweedfs`: `command: ["server", "-dir=/data", "-s3", "-s3.port=8333", "-s3.config=/etc/seaweedfs/s3.json", "-metricsPort=9327", "-master.volumeSizeLimitMB=1024", "-volume.max=0"]`, volume `seaweed-data:/data` dan `./deploy/seaweedfs:/etc/seaweedfs:ro`.
* `nats-exporter`: `command: ["-varz", "-connz", "-jsz=all", "http://nats:8222"]`.
* `postgres-exporter`: env `DATA_SOURCE_URI=timescaledb:5432/traffic?sslmode=disable`, `DATA_SOURCE_USER=grafana_ro`, `DATA_SOURCE_PASS=${GRAFANA_RO_PASSWORD}`.
* `prometheus`: `command: ["--config.file=/etc/prometheus/prometheus.yml", "--storage.tsdb.retention.time=15d", "--storage.tsdb.retention.size=2GB"]`, volume `prom-data`.
* `grafana`: env `GF_SECURITY_ADMIN_PASSWORD=${GRAFANA_ADMIN_PASSWORD}`, `GRAFANA_RO_PASSWORD`; volume `./deploy/grafana/provisioning:/etc/grafana/provisioning:ro` dan `grafana-data`.
* `depends_on` (dengan `condition: service_healthy` jika service punya healthcheck):
  * `go-core` → `timescaledb`, `nats`, `seaweedfs`, `triton-server`
  * `python-analytics` → `nats`, `go-core`
  * `frontend` → `go-core`
* Healthcheck `go-core`: `GET /healthz`.

#### 9.5.3 `deploy/seaweedfs/s3.json`
```json
{
  "identities": [
    {
      "name": "go-core",
      "credentials": [{ "accessKey": "<S3_ACCESS_KEY>", "secretKey": "<S3_SECRET_KEY>" }],
      "actions": ["Admin", "Read", "Write", "List", "Tagging"]
    }
  ]
}
```
Nilai kunci harus sama dengan `.env`. File ini berisi rahasia, jadi masukkan ke `.gitignore` dan sediakan `s3.json.example`.

#### 9.5.4 `deploy/postgres/02-grafana-ro.sh`
```bash
#!/bin/bash
set -euo pipefail
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<EOSQL
CREATE ROLE grafana_ro LOGIN PASSWORD '${GRAFANA_RO_PASSWORD}';
GRANT CONNECT ON DATABASE ${POSTGRES_DB} TO grafana_ro;
GRANT USAGE ON SCHEMA public TO grafana_ro;
GRANT SELECT ON ALL TABLES IN SCHEMA public TO grafana_ro;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT ON TABLES TO grafana_ro;
GRANT pg_monitor TO grafana_ro;
EOSQL
```
Container `timescaledb` wajib menerima env `GRAFANA_RO_PASSWORD`. File harus executable (`chmod +x`).

#### 9.5.5 `deploy/prometheus/prometheus.yml`
```yaml
global:
  scrape_interval: 15s
scrape_configs:
  - job_name: go-core
    static_configs: [{ targets: ["go-core:8090"] }]
  - job_name: python-analytics
    static_configs: [{ targets: ["python-analytics:9100"] }]
  - job_name: triton
    static_configs: [{ targets: ["triton-server:8002"] }]
  - job_name: seaweedfs
    static_configs: [{ targets: ["seaweedfs:9327"] }]
  - job_name: nats
    static_configs: [{ targets: ["nats-exporter:7777"] }]
  - job_name: postgres
    static_configs: [{ targets: ["postgres-exporter:9187"] }]
```

#### 9.5.6 Grafana provisioning
`datasources/datasources.yml`:
```yaml
apiVersion: 1
datasources:
  - name: Prometheus
    uid: prometheus
    type: prometheus
    url: http://prometheus:9090
    isDefault: true
  - name: TimescaleDB
    uid: timescaledb
    type: grafana-postgresql-datasource
    url: timescaledb:5432
    user: grafana_ro
    jsonData: { database: traffic, sslmode: disable, timescaledb: true, postgresVersion: 1600 }
    secureJsonData: { password: $GRAFANA_RO_PASSWORD }
```
`dashboards/dashboards.yml`: satu provider tipe `file` yang membaca `/etc/grafana/provisioning/dashboards`.

Dashboard `ops.json`:
* fps per kamera (`rate(frames_decoded_total[1m])`)
* `ingest_up`, `ingest_segment_age_seconds`
* latensi inferensi p50/p95
* utilisasi GPU dan VRAM (metrik Triton `nv_gpu_utilization`, `nv_gpu_memory_used_bytes`)
* `analytics_detection_lag_seconds`, `db_sink_lag_seconds`
* backlog stream `CV_ANALYTICS` (metrik `jetstream_stream_total_messages`)
* koneksi dan cache hit PostgreSQL
* status job TimescaleDB (query SQL ke `timescaledb_information.job_stats`, kolom `last_run_status`, `total_failures`)
* upload S3 gagal/dibuang
* frame dibuang

Dashboard `traffic.json` (datasource TimescaleDB, dari view 5 menit): arus per garis/kelas, okupansi zona, kecepatan rata-rata, dan jumlah event per jenis.

Alert (Grafana alerting, tanpa notifikasi eksternal):
* `ingest_up == 0` selama 2 menit
* `ingest_segment_age_seconds > 60`
* p95 inferensi > 100 ms
* `analytics_detection_lag_seconds > 30`
* `db_sink_lag_seconds > 60`
* backlog `CV_ANALYTICS` > 1000
* ada job TimescaleDB dengan `last_run_status = 'Failed'`

> Ambang lag deteksi 30 detik (bukan 2 detik) karena frame diproses per segmen 6,24 detik (F3).

---

## 10. Keamanan & Privasi

* **SSRF:** semua request HTTP keluar dari `go-core` (playlist, init, segmen) WAJIB memakai `http.Client` dari paket `netsafe`. Pada `net.Dialer.Control`, client menolak koneksi ke IP loopback, privat (RFC1918, `fc00::/7`), link-local, CGNAT `100.64.0.0/10`, multicast, dan `0.0.0.0/8`. Pengecekan dilakukan **pada IP hasil resolve saat connect** (aman terhadap DNS rebinding). Redirect maksimal 3 kali, dan setiap hop juga dicek. Ukuran respons dibatasi: playlist 1 MiB (`1<<20` byte), segmen 20 MiB (`20<<20` byte). Tepat di batas diterima; lebih dari batas = **error** (respons ditolak, tidak dipotong).
* ffmpeg/ffprobe **hanya membaca stdin**. DILARANG memberi URL ke ffmpeg.
* Header kamera dibatasi (§9.2.3 langkah 2) untuk mencegah injeksi header.
* Semua port hanya di `127.0.0.1`. Port SeaweedFS, Triton, dan NATS tidak dipublikasikan ke host.
* Rahasia hanya di `.env` dan `deploy/seaweedfs/s3.json` (keduanya masuk `.gitignore`).
* **Privasi:** frame dapat memuat wajah dan pelat nomor (data pribadi menurut UU 27/2022 tentang Pelindungan Data Pribadi). Snapshot event disimpan maksimal 90 hari. Hard example hanya dipakai internal untuk *training* dan tidak dibagikan.

---

## 11. Batas Kinerja yang Diharapkan

| Besaran | Nilai untuk 2 kamera Semarang |
|---|---|
| Frame dianalisis | ~16 fps total (8 fps × 2) |
| CPU decode | ~0,2 core per kamera (F6, lebih cepat di Ryzen 9900X) |
| Lag analitik (live edge → event di DB) | ~7–15 detik (segmen 6,24 detik + polling + proses) |
| Posisi pemutaran browser | ~19 detik di belakang live edge (`liveSyncDurationCount: 3`) |
| RAM go-core | Queue 2×64 frame + Ring 2×64 frame ≈ 315 MB + cache segmen ≈ 35 MB |

---

## 12. Tahapan Implementasi

Sebuah tahap selesai **hanya** jika semua kriteria "Selesai" terpenuhi **dan** output verifikasinya ditunjukkan.

### Tahap 0: Persiapan di workstation GPU
1. `nvidia-smi` harus menampilkan GTX 1660 Super dengan driver **≥ 580**. Jika driver lebih rendah, update driver dulu.
2. `docker run --rm --gpus all nvcr.io/nvidia/tritonserver:26.04-py3 nvidia-smi` berhasil (nvidia-container-toolkit terpasang).
3. `docker run --rm nvcr.io/nvidia/tritonserver:26.04-py3 ls /usr/src/tensorrt/bin/trtexec` berhasil (V4).
4. `make export-model` menghasilkan `model.onnx` dengan kriteria §9.1.1.
5. `scripts/build_trt_engine.sh` sukses (V1). Catat ringkasan latensi `trtexec` untuk batch 1, 2, dan 4 (jalankan ulang dengan `--loadEngine` dan `--shapes=images:Nx640x640x3`) ke `docs/benchmarks.md` (V3).
- **Selesai:** `model.plan` ada, dan latensi batch 4 tercatat. Jika latensi batch 4 > 60 ms, tanyakan ke manusia sebelum lanjut.

### Tahap 1: Infrastruktur
1. Buat `docker-compose.yml`, semua file `deploy/`, `config.pbtxt`, dan `.env` dari contoh.
2. `docker compose up -d` untuk semua service **kecuali** `go-core`, `python-analytics`, dan `frontend`.
- **Selesai:**
  * `docker compose ps` menunjukkan semuanya healthy/running.
  * `curl -fs localhost:8000/v2/models/yolo_prod/ready` dari dalam container triton (V2) → 200.
  * `psql` menampilkan tabel `cameras`, `traffic_counts`, `zone_occupancy`, `traffic_events` serta 2 view 5 menit.
  * Prometheus `/targets`: `triton`, `seaweedfs`, `nats`, `postgres` berstatus `UP`.
  * Grafana terbuka di `127.0.0.1:3000` dengan kedua datasource bertanda "working".

### Tahap 2: Satu kamera, end-to-end
1. `go-core`: config, netsafe, validasi, HLS fetcher, decoder, frames, batcher, client Triton, publish deteksi, HLS untuk browser, WS hub, broker (stream/consumer), DB sink (tanpa snapshot), dan metrik.
2. Kamera Semarang dimasukkan via `POST /api/cameras`.
3. `python-analytics`: tracking, garis, zona, jendela 10 detik, overlay, metrik. **Tanpa** perilaku.
4. Frontend: `HlsOverlayPlayer` di halaman sederhana.
5. **Uji ketepatan model (V2):** ambil 1 frame dari Ring (dump ke file), bandingkan output Triton dengan ONNX Runtime pada frame yang sama. Selisih koordinat harus < 2 piksel dan himpunan kelas harus sama (FP16 boleh sedikit berbeda).
- **Selesai:**
  * Kotak overlay menempel pada kendaraan di browser selama 5 menit pengamatan.
  * `traffic_counts` dan `zone_occupancy` bertambah tiap 10 detik.
  * Metrik `ingest_up=1` dan fps ≈ 8.
  * Membunuh `python-analytics` 1 menit lalu menyalakannya lagi tidak menghentikan go-core, dan data pulih.

### Tahap 3: Kamera kedua, API lengkap, ketahanan
1. Endpoint CRUD lengkap, token, batas 2 kamera, `status`, restart saat `PATCH`.
2. Watchdog, backoff, dan re-validasi.
- **Selesai:**
  * Dua kamera berjalan bersamaan.
  * Memblokir jaringan keluar container go-core selama 2 menit (`docker network disconnect` atau aturan firewall) membuat status `retrying`, dan setelah jaringan pulih status kembali `running` tanpa intervensi.
  * `POST` dengan `stream_url` `https://127.0.0.1/...` atau `https://192.168.1.1/...` ditolak 422.

### Tahap 4: Multi-zona & perilaku
1. Validasi `roi_config` §6.6.
2. Semua perilaku §9.3.5, snapshot event, dan hard example A & B.
- **Selesai:**
  * Pada kamera dua arah dengan 2 zona berarah, tidak ada `wrong_way` yang jelas salah selama 1 jam (diperiksa manual dari snapshot).
  * Setiap event memiliki snapshot yang benar.
  * Ada minimal 1 hard example di `hard-examples/`.

### Tahap 5: UI lengkap & observability lengkap
1. Editor ROI, grafik, galeri, Settings.
2. Dashboard `ops.json` + `traffic.json` + alert.
3. Cleanup harian.
- **Selesai:**
  * Mengubah ROI dari UI langsung berpengaruh pada hitungan.
  * Semua panel Grafana menampilkan data.
  * Folder `hard-examples/` dapat di-sync (`aws s3 sync s3://cctv/hard-examples ./dataset --endpoint-url http://127.0.0.1:8333`, setelah port 8333 dibuka sementara) dan dibuka di Label Studio sebagai dataset YOLO.

---

## 13. Rencana Cadangan (jika verifikasi GPU gagal)

| Masalah | Tindakan |
|---|---|
| Driver < 580 dan tidak bisa di-update | Turunkan Triton ke versi terakhir berbasis CUDA 12.x yang memakai TensorRT 10.x, lalu catat versinya di §3. **Tanya manusia dulu.** |
| `trtexec` menolak input UINT8 atau op `Cast` | Export ulang **tanpa** wrapper preprocessing (input FP32 `[N,3,640,640]`). Go mengubah RGB HWC uint8 menjadi float32 CHW /255 sebelum dikirim (`Datatype: "FP32"`), dan `config.pbtxt` input berubah menjadi `TYPE_FP32 dims [3,640,640]`. Ukur ulang latensi. |
| `trtexec` gagal pada op end-to-end (`TopK`, `GatherElements`, `Mod`) | **Tanya manusia.** Opsi: export `nms=True` (output berbeda) atau NMS di Go dengan output `[N,84,8400]`. Jangan dipilih sendiri. |
| Latensi batch 4 > 60 ms | Pakai `yolo26n` (export ulang dengan `yolo26n.pt`). Format output sama, jadi tidak ada perubahan lain. |
| Hasil Triton berbeda jauh dari ONNX Runtime | Periksa urutan channel (harus RGB), layout (NHWC), dan endianness. Jika masih berbeda, build ulang engine tanpa `--fp16` untuk membandingkan. |
| Portal kamera lain mewajibkan `Referer` | Isi `headers.Referer` saat `POST`. Tidak ada perubahan kode. |
| Kamera lain memakai segmen TS (tanpa `#EXT-X-MAP`) | Sudah didukung (`ext=ts`, stdin = segmen saja, content-type `video/mp2t`). |

---

## 14. Ditunda (bukan fase ini)

| Item | Kapan dipertimbangkan |
|---|---|
| *Fine-tune* model (kelas lokal: angkot, bajaj, dll.) | Setelah hard example terkumpul dan dilabel |
| Partisi NATS + multi-replika Python | Jika > ~10 kamera atau CPU Python > 70% |
| Shared memory Triton, INT8 | Jika gRPC/GPU terbukti jadi bottleneck |
| Login/multi-user | Jika aplikasi dibuka di luar `127.0.0.1` |

---

## 15. Test Suite (TDD)

Test suite sudah ditulis **sebelum** implementasi dan menjadi definisi "benar" untuk kode yang dicakupnya. Saat ini semua test **gagal** karena kode yang dites masih berupa stub (`panic("not implemented")` di Go, `NotImplementedError` di Python). Test suite sudah dibuktikan lulus 100% terhadap implementasi referensi sekali pakai (dibuang setelahnya).

### 15.1 Aturan untuk coding agent
1. Ganti isi stub sampai test lulus. Signature fungsi/tipe di stub **WAJIB** dipertahankan (nama paket, nama fungsi, parameter, tipe kembalian).
2. **DILARANG** mengubah, melemahkan, menghapus, atau men-skip test. Jika sebuah test tampak bertentangan dengan dokumen ini, berhenti dan tanya manusia.
3. Test boleh **ditambah** untuk kode baru, tapi tidak boleh menggantikan test yang ada.
4. Sebuah tahap §12 hanya selesai jika test yang mencakup tahap itu lulus, dan output `go test` / `pytest` ditunjukkan.
5. Isi `testdata/` **DILARANG** diubah, kecuali golden diregenerasi dengan perintah §15.4 atas instruksi manusia.

### 15.2 Cakupan

| Lokasi | Mengetes | Spec |
|---|---|---|
| `go-core/internal/domain/letterbox_test.go` | `NewLetterbox`, `Unletterbox` | §6.2 |
| `go-core/internal/domain/contract_test.go` | round-trip `DetectionsMsg`, `OverlayMsg`, `AnalyticsMsg` vs `testdata/contracts` | §8 |
| `go-core/internal/api/roi_test.go` | `ValidateRoiConfig` | §6.6 |
| `go-core/internal/netsafe/netsafe_test.go` | IP terlarang, client, redirect, batas ukuran | §10 |
| `go-core/internal/hls/playlist_test.go` | `ParseMedia`, `ParseMaster`, `CheckLive`, `PDTTracker` | §9.2.3 langkah 4–5, §9.2.4 |
| `go-core/internal/hls/browser_test.go` | `BuildBrowserPlaylist` | §9.2.10 |
| `go-core/internal/decode/decode_test.go` | `Args`, `SplitFrames`, `FrameTimestamp`, `Decode` segmen asli (skip jika tidak ada `ffmpeg`) | §9.2.5 |
| `go-core/internal/inference/postprocess_test.go` | `PostProcess` (golden + sintetis) | §9.2.7 |
| `python-analytics/tests/test_geometry.py` | heading, deviasi, `position_at`, homography | §6.5, §9.3.4 |
| `python-analytics/tests/test_behaviors_units.py` | kelas track, `class_changes`, kecepatan, `congestion_spike`, `window_start` | §9.3.3, §9.3.5, §9.3.6 |
| `python-analytics/tests/test_processor.py` | `CameraProcessor` end-to-end dengan track sintetis | §6.4, §9.3.2–§9.3.6 |
| `python-analytics/tests/test_contracts.py` | struktur output = kontrak | §8 |

Kontrak Python: `CameraProcessor.process(msg)` dan `flush()` mengembalikan daftar `(subject, payload)` berurutan sesuai urutan publish; `main.py` yang melakukan publish. Metrik §9.3.8 didefinisikan di `processor.py`.

Belum dicakup test (tetap wajib dikerjakan sesuai spec): validasi URL/header §9.2.3 langkah 1–2, pemilihan segmen baru §9.2.4 langkah 4, penghapusan processor setelah 5 menit, `main.py`, REST API, DB sink, storage, frontend.

### 15.3 Menjalankan
* Go: `cd go-core && go test ./...`. Test decode butuh `ffmpeg` 7.1.5 (sama dengan runtime §3), misalnya di `golang:1.27-trixie` + `apt-get install ffmpeg`.
* Python (butuh `libgl1 libglib2.0-0 libxcb1`, F11):
  ```bash
  docker run --rm -v "$(pwd):/repo" -w /repo/python-analytics \
    -e UV_PROJECT_ENVIRONMENT=/opt/venv -e PYTHONDONTWRITEBYTECODE=1 python:3.12-slim-trixie sh -c '
      apt-get update -qq && apt-get install -y -qq --no-install-recommends libgl1 libglib2.0-0 libxcb1 >/dev/null &&
      pip install -q uv && uv sync -q --frozen && uv run --frozen pytest -q'
  ```

### 15.4 Testdata & golden
* `testdata/semarang/`: playlist, init, segmen `30192`, frame 0 (PNG asli dan letterbox RGB). Checksum di `SHA256SUMS`.
* `testdata/contracts/`: contoh §6.6 dan §8, verbatim.
* `testdata/golden/`: output ONNX Runtime 1.32.0 untuk frame 0 (`.npy`, `.f32le` little-endian seperti `RawOutputContents[0]`, `.json` berisi output mentah + `expected_detections`). Regenerasi setelah `make export-model`:
  `uv run --python 3.12 --with onnxruntime==1.32.0 --with numpy python testdata/golden/make_golden.py model_repository/yolo_prod/1/model.onnx`

### 15.5 Temuan terbuka (tanya manusia sebelum memutuskan)
1. `trackers` 2.7.1 dengan `frame_rate ≤ 2` **tidak pernah** mengonfirmasi track (`tracker_id` selalu `-1`), padahal `target_fps` boleh 1–2. Test memakai fps 4 dan 8.
2. Playlist browser §9.2.10 tidak memakai `#EXT-X-DISCONTINUITY-SEQUENCE`; saat tag `#EXT-X-DISCONTINUITY` tergeser keluar jendela 6 segmen, player bisa kehilangan sinkron.
3. Dengan toleransi `0,5 × Δ` (§9.3.4), posisi `t − 1s` sudah tersedia saat umur track 0,5 detik, sehingga `wrong_way` bisa terpicu ±1,1 detik setelah track muncul. Test mengikuti aturan ini apa adanya.
