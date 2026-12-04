// Package sink persists JetStream analytics.* messages into TimescaleDB (spec §9.2.9).
package sink

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"

	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/metrics"
)

// Sink is the DB writer loop.
type Sink struct {
	pool    *pgxpool.Pool
	cons    jetstream.Consumer
	metrics *metrics.Sink
	log     *slog.Logger
}

// New returns a sink reading from cons (see broker.Setup).
func New(pool *pgxpool.Pool, cons jetstream.Consumer, m *metrics.Sink, log *slog.Logger) *Sink {
	return &Sink{pool: pool, cons: cons, metrics: m, log: log}
}

// Run processes batches until ctx is cancelled. The batch already fetched is still
// written before Run returns; everything else stays in the durable consumer.
func (s *Sink) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := s.step(context.WithoutCancel(ctx)); err != nil {
			s.log.Error("db sink fetch failed", "error", err)
			s.metrics.Errors.Inc()
			select {
			case <-ctx.Done():
			case <-time.After(time.Second):
			}
		}
	}
}

// step fetches and writes one batch. The returned error is a fetch error only.
func (s *Sink) step(ctx context.Context) error {
	batch, err := s.cons.Fetch(100, jetstream.FetchMaxWait(time.Second))
	if err != nil {
		return err
	}
	var (
		msgs   []jetstream.Msg
		parsed []domain.AnalyticsMsg
		oldest time.Time
	)
	for m := range batch.Messages() {
		if md, err := m.Metadata(); err == nil && (oldest.IsZero() || md.Timestamp.Before(oldest)) {
			oldest = md.Timestamp
		}
		var a domain.AnalyticsMsg
		if err := json.Unmarshal(m.Data(), &a); err != nil {
			s.log.Error("db sink dropped malformed message", "subject", m.Subject(), "error", err)
			s.metrics.Errors.Inc()
			if err := m.Term(); err != nil {
				s.log.Error("db sink term failed", "error", err)
			}
			continue
		}
		msgs, parsed = append(msgs, m), append(parsed, a)
	}
	if !oldest.IsZero() {
		s.metrics.Lag.Set(time.Since(oldest).Seconds())
	}
	if len(msgs) > 0 {
		s.persist(ctx, msgs, parsed)
	}
	return batch.Error()
}

func (s *Sink) persist(ctx context.Context, msgs []jetstream.Msg, parsed []domain.AnalyticsMsg) {
	rows, err := s.write(ctx, parsed)
	if err != nil {
		s.log.Error("db sink write failed", "messages", len(msgs), "error", err)
		s.metrics.Errors.Inc()
		for _, m := range msgs {
			if err := m.NakWithDelay(5 * time.Second); err != nil {
				s.log.Error("db sink nak failed", "error", err)
			}
		}
		return
	}
	for table, n := range rows {
		s.metrics.Rows.WithLabelValues(table).Add(float64(n))
	}
	for _, m := range msgs {
		// A lost ack only causes a redelivery, which the inserts ignore.
		if err := m.Ack(); err != nil {
			s.log.Error("db sink ack failed", "error", err)
		}
	}
}

// write inserts all rows of all messages in one transaction and returns the inserted rows per table.
func (s *Sink) write(ctx context.Context, parsed []domain.AnalyticsMsg) (map[string]int64, error) {
	// Must stay below the consumer AckWait of 30s.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	b := &pgx.Batch{}
	var tables []string
	queue := func(table, sql string, args ...any) {
		tables = append(tables, table)
		b.Queue(sql, args...)
	}
	for _, a := range parsed {
		for _, c := range a.Counts {
			queue("traffic_counts", `INSERT INTO traffic_counts
				(time, camera_id, line_id, vehicle_class, in_count, out_count, speed_sum, speed_n)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
				ON CONFLICT (camera_id, line_id, vehicle_class, time) DO NOTHING`,
				a.WindowStart, a.CameraID, c.LineID, c.VehicleClass, c.InCount, c.OutCount, c.SpeedSum, c.SpeedN)
		}
		for _, z := range a.Occupancy {
			queue("zone_occupancy", `INSERT INTO zone_occupancy
				(time, camera_id, zone_id, occupancy_avg, occupancy_max)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (camera_id, zone_id, time) DO NOTHING`,
				a.WindowStart, a.CameraID, z.ZoneID, z.OccupancyAvg, z.OccupancyMax)
		}
		for _, e := range a.Events {
			meta := e.Metadata
			if meta == nil {
				meta = map[string]any{}
			}
			// snapshot_key stays NULL until event snapshots exist (Tahap 4).
			queue("traffic_events", `INSERT INTO traffic_events
				(id, time, camera_id, frame_seq, event_type, zone_id, track_id, vehicle_class, speed_kmh, dwell_seconds, metadata)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
				ON CONFLICT (id, time) DO NOTHING`,
				e.ID, e.Time, a.CameraID, e.FrameSeq, e.EventType, e.ZoneID, e.TrackID, e.VehicleClass, e.SpeedKmh, e.DwellSeconds, meta)
		}
	}

	rows := map[string]int64{}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		res := tx.SendBatch(ctx, b)
		defer res.Close()
		for _, table := range tables {
			tag, err := res.Exec()
			if err != nil {
				return err
			}
			rows[table] += tag.RowsAffected()
		}
		return res.Close()
	})
	return rows, err
}
