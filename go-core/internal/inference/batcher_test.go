package inference

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/frames"
)

type fakeInfer struct {
	fail   bool
	cancel context.CancelFunc
	ctxErr error
}

// Infer returns one car per frame, spanning the 1280x720 letterbox content.
func (f *fakeInfer) Infer(ctx context.Context, input []byte, n int) ([]byte, error) {
	f.cancel() // shutdown requested while the batch is in flight
	f.ctxErr = ctx.Err()
	if f.fail {
		return nil, errors.New("boom")
	}
	rows := make([][]row, n)
	rows[0] = []row{{0, 140, 640, 500, 0.9, 2}}
	return encode(rows...), nil
}

type fakePub struct{ msgs []string }

func (p *fakePub) Publish(subject string, data []byte) error {
	p.msgs = append(p.msgs, subject+" "+string(data))
	return nil
}

func runOnce(t *testing.T, fail bool) (*fakeInfer, []string) {
	t.Helper()
	store := frames.NewStore()
	store.Add("cam")
	ts := time.Date(2026, 12, 4, 7, 55, 21, 471_900_000, time.UTC)
	for range 2 {
		store.Push(domain.Frame{CameraID: "cam", Timestamp: ts, FPS: 8, FrameW: 1280, FrameH: 720, RGB: make([]byte, frameBytes)})
	}
	ctx, cancel := context.WithCancel(context.Background())
	inf, pub := &fakeInfer{fail: fail, cancel: cancel}, &fakePub{}
	NewBatcher(store, inf, pub, func(string) json.RawMessage { return nil }).Run(ctx)
	return inf, pub.msgs
}

func TestBatcherPublishesAndFinishesInFlightBatch(t *testing.T) {
	inf, msgs := runOnce(t, false)
	if inf.ctxErr != nil {
		t.Fatalf("in-flight batch was canceled: %v", inf.ctxErr)
	}
	if len(msgs) != 2 {
		t.Fatalf("published %d messages", len(msgs))
	}
	want := `detections.cam {"camera_id":"cam","frame_seq":0,"timestamp":"2026-12-04T07:55:21.471Z","fps":8,"frame_w":1280,"frame_h":720,` +
		`"roi_config":{"lines":[],"zones":[],"homography":null},"boxes":[{"x1":0,"y1":0,"x2":1,"y2":1,`
	if !strings.HasPrefix(msgs[0], want) {
		t.Fatalf("message 0: %s", msgs[0])
	}
	if !strings.HasSuffix(msgs[1], `"boxes":[]}`) {
		t.Fatalf("message 1: %s", msgs[1])
	}
}

func TestBatcherDiscardsFailedBatch(t *testing.T) {
	if _, msgs := runOnce(t, true); len(msgs) != 0 {
		t.Fatalf("published %d messages after failure", len(msgs))
	}
}
