package frames

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"traffic/go-core/internal/domain"
)

func push(s *Store, id string, n int) {
	for range n {
		s.Push(domain.Frame{CameraID: id, RGB: []byte{0}})
	}
}

func keys(b []domain.Frame) string {
	out := ""
	for _, f := range b {
		out += fmt.Sprintf("%s%d ", f.CameraID, f.Seq)
	}
	return out
}

func next(t *testing.T, s *Store) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	b, err := s.NextBatch(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	return keys(b)
}

func TestRoundRobin(t *testing.T) {
	s := NewStore()
	s.Add("a")
	s.Add("b")
	push(s, "a", 5)
	push(s, "b", 1)
	if got := next(t, s); got != "a0 b0 a1 a2 " {
		t.Fatalf("first batch %q", got)
	}
	if got := next(t, s); got != "a3 a4 " {
		t.Fatalf("second batch %q", got)
	}
}

func TestFullQueueDropsNewFrameButRingKeepsIt(t *testing.T) {
	s := NewStore()
	s.Add("a")
	push(s, "a", QueueCap)
	seq, queued := s.Push(domain.Frame{CameraID: "a", RGB: []byte{0}})
	if queued || seq != QueueCap {
		t.Fatalf("seq=%d queued=%v", seq, queued)
	}
	if f, ok := s.Latest("a"); !ok || f.Seq != QueueCap {
		t.Fatalf("latest %d %v", f.Seq, ok)
	}
	if got := next(t, s); got != "a0 a1 a2 a3 " {
		t.Fatalf("oldest frames must survive, got %q", got)
	}
	if f, _ := s.Nearest("a", 0); f.Seq != 1 { // 0 was evicted by 64
		t.Fatalf("nearest(0) = %d", f.Seq)
	}
	if f, _ := s.Nearest("a", 10); f.Seq != 10 {
		t.Fatalf("nearest(10) = %d", f.Seq)
	}
}

func TestRemoveReAddKeepsSeq(t *testing.T) {
	s := NewStore()
	if _, queued := s.Push(domain.Frame{CameraID: "a"}); queued {
		t.Fatal("unknown camera accepted")
	}
	s.Add("a")
	push(s, "a", 3)
	s.Remove("a")
	if _, ok := s.Latest("a"); ok {
		t.Fatal("removed camera still has frames")
	}
	s.Add("a")
	if _, ok := s.Nearest("a", 0); ok {
		t.Fatal("ring not empty after re-add")
	}
	push(s, "a", 1)
	if got := next(t, s); got != "a3 " {
		t.Fatalf("got %q", got)
	}
}

func TestNextBatchWakesAndCancels(t *testing.T) {
	s := NewStore()
	s.Add("a")
	go func() { time.Sleep(20 * time.Millisecond); push(s, "a", 1) }()
	if got := next(t, s); got != "a0 " {
		t.Fatalf("got %q", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if _, err := s.NextBatch(ctx, 4); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
