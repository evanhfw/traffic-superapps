package broker

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
)

func TestSetupIntegration(t *testing.T) {
	url := os.Getenv("TEST_NATS_URL")
	if url == "" {
		t.Skip("TEST_NATS_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	nc, js, err := Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()

	_, err = js.Stream(ctx, StreamName)
	existed := err == nil
	if err != nil && !errors.Is(err, jetstream.ErrStreamNotFound) {
		t.Fatal(err)
	}
	defer func() {
		if !existed {
			if err := js.DeleteStream(context.Background(), StreamName); err != nil {
				t.Error(err)
			}
		}
	}()

	var cons jetstream.Consumer
	for range 2 { // idempotent
		if cons, err = Setup(ctx, js); err != nil {
			t.Fatal(err)
		}
	}
	s, err := js.Stream(ctx, StreamName)
	if err != nil {
		t.Fatal(err)
	}
	sc, cc := s.CachedInfo().Config, cons.CachedInfo().Config
	if len(sc.Subjects) != 1 || sc.Subjects[0] != "analytics.*" || sc.Storage != jetstream.FileStorage ||
		sc.Retention != jetstream.WorkQueuePolicy || sc.MaxAge != 24*time.Hour || sc.MaxBytes != 512<<20 || sc.Discard != jetstream.DiscardOld {
		t.Fatalf("stream config: %+v", sc)
	}
	if cc.Durable != ConsumerName || cc.DeliverSubject != "" || cc.AckPolicy != jetstream.AckExplicitPolicy || cc.AckWait != 30*time.Second ||
		cc.MaxDeliver != 10 || cc.MaxAckPending != 1000 || cc.FilterSubject != "analytics.>" {
		t.Fatalf("consumer config: %+v", cc)
	}
}
