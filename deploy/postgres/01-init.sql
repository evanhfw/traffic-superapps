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
