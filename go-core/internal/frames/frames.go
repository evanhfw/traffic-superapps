// Package frames holds the per-camera frame queue and frame ring (spec §9.2.5)
// and the round-robin batch selection of spec §9.2.6.
package frames

import (
	"context"
	"slices"
	"sync"

	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/metrics"
)

const (
	// QueueCap is the frame queue capacity per camera.
	QueueCap = 64
	// RingSize is the number of most recent frames kept per camera.
	RingSize = 64
)

type camera struct {
	queue  []domain.Frame
	ring   [RingSize]domain.Frame // slot = Seq % RingSize; empty slots have nil RGB
	latest int64                  // Seq of the newest frame in the ring, -1 if empty
}

// Store owns the queues and rings of all cameras. It is safe for concurrent use.
type Store struct {
	mu      sync.Mutex
	cameras map[string]*camera
	order   []string         // round-robin order (order of Add)
	nextSeq map[string]int64 // survives Remove: frame_seq is per camera per process (spec §8.2)
	wake    chan struct{}    // signals NextBatch that a frame was queued
}

// NewStore returns an empty store.
func NewStore() *Store {
	return &Store{
		cameras: map[string]*camera{},
		nextSeq: map[string]int64{},
		wake:    make(chan struct{}, 1),
	}
}

// Add registers a camera. Adding an existing camera is a no-op.
func (s *Store) Add(cameraID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.cameras[cameraID]; ok {
		return
	}
	s.cameras[cameraID] = &camera{latest: -1}
	s.order = append(s.order, cameraID)
}

// Remove drops a camera with its queued and ring frames.
func (s *Store) Remove(cameraID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cameras, cameraID)
	s.order = slices.DeleteFunc(s.order, func(id string) bool { return id == cameraID })
}

// Push assigns the next frame_seq to f (f.Seq is overwritten), stores it in the
// ring and appends it to the queue. A full queue drops the new frame; it stays in
// the ring. queued is false if the frame was dropped or the camera is unknown.
func (s *Store) Push(f domain.Frame) (seq int64, queued bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cameras[f.CameraID]
	if !ok {
		return -1, false
	}
	f.Seq = s.nextSeq[f.CameraID]
	s.nextSeq[f.CameraID]++
	c.ring[f.Seq%RingSize] = f
	c.latest = f.Seq
	metrics.FramesDecoded.WithLabelValues(f.CameraID).Inc()
	if len(c.queue) >= QueueCap {
		metrics.FramesDropped.WithLabelValues(f.CameraID).Inc()
		return f.Seq, false
	}
	c.queue = append(c.queue, f)
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return f.Seq, true
}

// NextBatch blocks until at least one frame is queued, then returns up to max
// frames, taking the oldest frame of each camera in turn. It returns ctx.Err()
// once ctx is canceled. Only one goroutine may call it.
func (s *Store) NextBatch(ctx context.Context, max int) ([]domain.Frame, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if batch := s.take(max); len(batch) > 0 {
			return batch, nil
		}
		select {
		case <-ctx.Done():
		case <-s.wake:
		}
	}
}

// shortcut: every batch starts at the first camera; rotate the start if more than
// max cameras are ever allowed (the current limit is 2).
func (s *Store) take(max int) []domain.Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	var batch []domain.Frame
	for took := true; took && len(batch) < max; {
		took = false
		for _, id := range s.order {
			c := s.cameras[id]
			if len(c.queue) == 0 || len(batch) >= max {
				continue
			}
			batch = append(batch, c.queue[0])
			c.queue[0] = domain.Frame{} // release the pixel buffer
			c.queue = c.queue[1:]
			took = true
		}
	}
	return batch
}

// Latest returns the newest ring frame of a camera.
func (s *Store) Latest(cameraID string) (domain.Frame, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cameras[cameraID]
	if !ok || c.latest < 0 {
		return domain.Frame{}, false
	}
	return c.ring[c.latest%RingSize], true
}

// Nearest returns the ring frame whose frame_seq equals seq, or the closest one.
func (s *Store) Nearest(cameraID string, seq int64) (domain.Frame, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cameras[cameraID]
	if !ok {
		return domain.Frame{}, false
	}
	var best domain.Frame
	var bestDist int64
	for _, f := range c.ring {
		if f.RGB == nil {
			continue
		}
		d := max(f.Seq-seq, seq-f.Seq)
		if best.RGB == nil || d < bestDist {
			best, bestDist = f, d
		}
	}
	return best, best.RGB != nil
}
