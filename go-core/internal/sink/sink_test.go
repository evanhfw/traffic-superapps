package sink

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"traffic/go-core/internal/broker"
	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/metrics"
	"traffic/go-core/internal/repository"
)

func TestSinkIntegration(t *testing.T) {
	dbURL, natsURL := os.Getenv("TEST_DATABASE_URL"), os.Getenv("TEST_NATS_URL")
	if dbURL == "" || natsURL == "" {
		t.Skip("TEST_DATABASE_URL and TEST_NATS_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	nc, js, err := broker.Connect(natsURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(nc.Close)

	// Never consume or purge somebody else's messages.
	stream, err := js.Stream(ctx, broker.StreamName)
	existed := err == nil
	if err != nil && !errors.Is(err, jetstream.ErrStreamNotFound) {
		t.Fatal(err)
	}
	if existed && stream.CachedInfo().State.Msgs > 0 {
		t.Skip("analytics stream holds messages; not touching it")
	}
	cons, err := broker.Setup(ctx, js)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !existed {
			if err := js.DeleteStream(context.Background(), broker.StreamName); err != nil {
				t.Error(err)
			}
		}
	})

	cam, err := repository.NewCameras(pool).Insert(ctx, domain.Camera{Name: "__test__sink", StreamURL: "https://example.invalid/x.m3u8"})
	if err != nil {
		t.Fatal(err)
	}
	const ghost = "00000000-0000-4000-8000-00000000dead" // no such camera: foreign key violation
	t.Cleanup(func() {
		bg := context.Background()
		for _, q := range []string{
			`DELETE FROM traffic_counts WHERE camera_id = $1`,
			`DELETE FROM zone_occupancy WHERE camera_id = $1`,
			`DELETE FROM traffic_events WHERE camera_id = $1`,
			`DELETE FROM cameras WHERE id = $1`,
		} {
			if _, err := pool.Exec(bg, q, cam.ID); err != nil {
				t.Error(err)
			}
		}
		if s, err := js.Stream(bg, broker.StreamName); err == nil {
			for _, id := range []string{cam.ID, ghost} {
				if err := s.Purge(bg, jetstream.WithPurgeSubject("analytics."+id)); err != nil {
					t.Error(err)
				}
			}
		}
	})

	reg := prometheus.NewRegistry()
	m := metrics.NewSink(reg)
	value := func(name, table string) float64 {
		families, err := reg.Gather()
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range families {
			for _, x := range f.GetMetric() {
				if f.GetName() == name && (table == "" || x.GetLabel()[0].GetValue() == table) {
					return x.GetCounter().GetValue()
				}
			}
		}
		return 0
	}
	s := New(pool, cons, m, slog.New(slog.NewJSONHandler(os.Stderr, nil)))

	publish := func(id string, data []byte) {
		if _, err := js.Publish(ctx, "analytics."+id, data); err != nil {
			t.Fatal(err)
		}
	}
	// Use the contract example, retargeted at the test camera and the current time.
	src, err := os.ReadFile("../../../testdata/contracts/analytics.json")
	if err != nil {
		t.Fatal(err)
	}
	var win domain.AnalyticsMsg
	if err := json.Unmarshal(src, &win); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(10 * time.Second).Format("2006-01-02T15:04:05.000Z")
	win.CameraID, win.WindowStart = cam.ID, &now
	ev := win.Events[0]
	ev.Time = now
	win.Events = []domain.Event{}
	spike := ev // nullable columns and absent metadata
	spike.ID, spike.EventType = "7f1c2a9e-5d0b-4c3e-9a51-2b8f6d3e1a41", "congestion_spike"
	spike.TrackID, spike.VehicleClass, spike.SpeedKmh, spike.BBox, spike.Metadata = nil, nil, nil, nil, nil
	evMsg := domain.AnalyticsMsg{CameraID: cam.ID, Counts: []domain.LineCount{}, Occupancy: []domain.ZoneOccupancy{}, Events: []domain.Event{ev, spike}}
	winJSON, _ := json.Marshal(win)
	evJSON, _ := json.Marshal(evMsg)

	count := func() (c, z, e, snap int) {
		err := pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM traffic_counts WHERE camera_id = $1),
			(SELECT count(*) FROM zone_occupancy WHERE camera_id = $1),
			(SELECT count(*) FROM traffic_events WHERE camera_id = $1),
			(SELECT count(snapshot_key) FROM traffic_events WHERE camera_id = $1)`, cam.ID).Scan(&c, &z, &e, &snap)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	pending := func() (uint64, int) {
		st, err := js.Stream(ctx, broker.StreamName)
		if err != nil {
			t.Fatal(err)
		}
		ci, err := cons.Info(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return st.CachedInfo().State.Msgs, ci.NumAckPending
	}
	drain := func() {
		if err := s.step(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(300 * time.Millisecond) // acks are asynchronous
	}

	for round := 1; round <= 2; round++ { // round 2 is a redelivery of identical payloads
		publish(cam.ID, winJSON)
		publish(cam.ID, evJSON)
		publish(cam.ID, []byte(`{broken`))
		drain()
		if c, z, e, snap := count(); c != 1 || z != 1 || e != 2 || snap != 0 {
			t.Fatalf("round %d: counts=%d occupancy=%d events=%d snapshots=%d", round, c, z, e, snap)
		}
		if msgs, ack := pending(); msgs != 0 || ack != 0 {
			t.Fatalf("round %d: stream msgs=%d ack pending=%d", round, msgs, ack)
		}
	}
	for _, table := range []string{"traffic_counts", "zone_occupancy", "traffic_events"} {
		want := 1.0
		if table == "traffic_events" {
			want = 2
		}
		if got := value("db_sink_rows_total", table); got != want {
			t.Fatalf("db_sink_rows_total{%s} = %v, want %v", table, got, want)
		}
	}
	if got := value("db_sink_errors_total", ""); got != 2 {
		t.Fatalf("errors after broken messages = %v", got)
	}

	// Commit failure: whole transaction rolls back, every message is redelivered after 5s.
	bad := win
	bad.CameraID = ghost
	later := time.Now().UTC().Add(10 * time.Second).Truncate(10 * time.Second).Format("2006-01-02T15:04:05.000Z")
	good := win
	good.WindowStart = &later
	goodJSON, _ := json.Marshal(good)
	badJSON, _ := json.Marshal(bad)
	publish(cam.ID, goodJSON)
	publish(ghost, badJSON)
	drain()
	if c, _, _, _ := count(); c != 1 {
		t.Fatalf("partial commit: counts=%d", c)
	}
	if msgs, _ := pending(); msgs != 2 {
		t.Fatalf("messages after nak = %d", msgs)
	}
	st, err := js.Stream(ctx, broker.StreamName)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Purge(ctx, jetstream.WithPurgeSubject("analytics."+ghost)); err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	s.Run(runCtx)
	if c, z, _, _ := count(); c != 2 || z != 2 {
		t.Fatalf("after redelivery: counts=%d occupancy=%d", c, z)
	}
	if msgs, ack := pending(); msgs != 0 || ack != 0 {
		t.Fatalf("end: stream msgs=%d ack pending=%d", msgs, ack)
	}
}
