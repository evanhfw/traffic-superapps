package ws

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nats-io/nats.go"
	dto "github.com/prometheus/client_model/go"

	"traffic/go-core/internal/metrics"
)

func TestRejectsWildcardID(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("GET /ws/overlay/{id}", NewHub(nil))
	for _, id := range []string{"*", "%3E", "a.b", "a%20b"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/ws/overlay/"+id, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d", id, rec.Code)
		}
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timeout waiting for " + what)
		}
	}
}

func clients() float64 {
	var m dto.Metric
	if err := metrics.WSClients.Write(&m); err != nil {
		panic(err)
	}
	return m.GetGauge().GetValue()
}

// Needs a real server: NATS_URL=nats://host:4222.
func TestHubWithNATS(t *testing.T) {
	url := os.Getenv("NATS_URL")
	if url == "" {
		t.Skip("NATS_URL not set")
	}
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	hub := NewHub(nc)
	mux := http.NewServeMux()
	mux.Handle("GET /ws/overlay/{id}", hub)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	dial := func() *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/overlay/cam1", nil)
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadLimit(-1)
		return c
	}
	subs := func() int { return nc.NumSubscriptions() }
	publish := func(b []byte) {
		if err := nc.Publish("overlay.cam1", b); err != nil {
			t.Fatal(err)
		}
	}

	a, b := dial(), dial()
	waitFor(t, "2 clients", func() bool { return clients() == 2 })
	if subs() != 1 {
		t.Fatalf("subscriptions = %d, want 1", subs())
	}
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}
	publish([]byte(`{"x": 1}`))
	for _, c := range []*websocket.Conn{a, b} {
		typ, data, err := c.Read(ctx)
		if err != nil || typ != websocket.MessageText || string(data) != `{"x": 1}` {
			t.Fatalf("read %v %q %v", typ, data, err)
		}
	}
	a.Close(websocket.StatusNormalClosure, "")
	b.Close(websocket.StatusNormalClosure, "")
	waitFor(t, "unsubscribe", func() bool { return clients() == 0 && subs() == 0 })

	slow := dial()
	defer slow.CloseNow()
	waitFor(t, "slow client", func() bool { return clients() == 1 })
	if err := nc.Flush(); err != nil {
		t.Fatal(err)
	}
	big := bytes.Repeat([]byte("a"), 256<<10)
	for i := 0; i < 2000 && clients() == 1; i++ {
		publish(big)
		time.Sleep(time.Millisecond)
	}
	waitFor(t, "slow client dropped", func() bool { return clients() == 0 && subs() == 0 })
	for {
		if _, _, err := slow.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("close error = %v, want 1008", err)
			}
			return
		}
	}
}
