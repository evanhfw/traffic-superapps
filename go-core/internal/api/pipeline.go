package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"sync"
	"time"

	"traffic/go-core/internal/decode"
	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/frames"
	"traffic/go-core/internal/hls"
	"traffic/go-core/internal/metrics"
)

const (
	statusStopped   = "stopped"
	validateTimeout = 20 * time.Second // spec §9.2.2
)

// CameraStore is the part of repository.Cameras the API and pipelines use.
type CameraStore interface {
	Insert(ctx context.Context, c domain.Camera) (domain.Camera, error)
	Get(ctx context.Context, id string) (domain.Camera, error)
	ListActive(ctx context.Context) ([]domain.Camera, error)
	Update(ctx context.Context, c domain.Camera) (domain.Camera, error)
	CountActive(ctx context.Context) (int, error)
}

// Validator runs the spec §9.2.3 validation.
type Validator func(ctx context.Context, streamURL string, headers map[string]string) (*StreamInfo, error)

// Manager runs one fetcher -> decoder -> frame store pipeline per camera.
type Manager struct {
	cameras  CameraStore
	store    *frames.Store
	validate Validator

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu        sync.RWMutex
	pipelines map[string]*pipeline
}

type pipeline struct {
	fetcher *hls.Fetcher
	roi     json.RawMessage
}

// NewManager returns a manager without running pipelines.
func NewManager(cameras CameraStore, store *frames.Store, validate Validator) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{cameras: cameras, store: store, validate: validate,
		ctx: ctx, cancel: cancel, pipelines: map[string]*pipeline{}}
}

// Start runs the pipeline of c. It does nothing if it already runs or after Stop.
func (m *Manager) Start(c domain.Camera) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.pipelines[c.ID]; ok || m.ctx.Err() != nil {
		return
	}
	w := &worker{m: m, cam: c, log: slog.Default().With("camera_id", c.ID)}
	p := &pipeline{roi: c.ROIConfig, fetcher: hls.NewFetcher(hls.Config{
		CameraID: c.ID, Headers: c.Headers, Revalidate: w.revalidate, Process: w.process,
	})}
	m.store.Add(c.ID)
	m.pipelines[c.ID] = p
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		p.fetcher.Run(m.ctx)
	}()
}

// Stop cancels all fetchers and decoders and waits for them.
func (m *Manager) Stop() {
	m.mu.Lock()
	m.cancel() // under the lock so that no Start can slip in before Wait
	m.mu.Unlock()
	m.wg.Wait()
}

// Fetcher returns the fetcher of a running camera, or nil.
func (m *Manager) Fetcher(cameraID string) *hls.Fetcher {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if p := m.pipelines[cameraID]; p != nil {
		return p.fetcher
	}
	return nil
}

// ROIConfig returns the cached roi_config of a camera (spec §9.2.8).
func (m *Manager) ROIConfig(cameraID string) json.RawMessage {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if p := m.pipelines[cameraID]; p != nil {
		return p.roi
	}
	return nil
}

func (m *Manager) status(cameraID string) string {
	if f := m.Fetcher(cameraID); f != nil {
		return f.Status()
	}
	return statusStopped
}

// worker holds the stream parameters of one pipeline. Only the fetcher goroutine
// calls its methods.
type worker struct {
	m   *Manager
	cam domain.Camera
	log *slog.Logger
	fps int
	lb  domain.Letterbox
}

// revalidate reruns spec §9.2.3 and persists changed stream parameters (spec §9.2.4).
func (w *worker) revalidate(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, validateTimeout)
	defer cancel()
	info, err := w.m.validate(ctx, w.cam.StreamURL, w.cam.Headers)
	if err != nil {
		return "", err
	}
	if info.SourceFPS != w.cam.SourceFPS || info.Width != w.cam.FrameWidth || info.Height != w.cam.FrameHeight {
		c, err := w.m.cameras.Get(ctx, w.cam.ID)
		if err != nil {
			return "", fmt.Errorf("load camera: %w", err)
		}
		c.SourceFPS, c.FrameWidth, c.FrameHeight = info.SourceFPS, info.Width, info.Height
		if _, err := w.m.cameras.Update(ctx, c); err != nil {
			return "", fmt.Errorf("save stream parameters: %w", err)
		}
		w.cam.SourceFPS, w.cam.FrameWidth, w.cam.FrameHeight = info.SourceFPS, info.Width, info.Height
		w.log.Info("stream parameters changed", "source_fps", info.SourceFPS, "frame_width", info.Width, "frame_height", info.Height)
	}
	w.fps = min(w.cam.TargetFPS, info.SourceFPS) // spec §9.2.5
	w.lb = domain.NewLetterbox(info.Width, info.Height)
	return info.VariantURL, nil
}

// process decodes one segment into the frame store (spec §9.2.5).
func (w *worker) process(ctx context.Context, s hls.Segment) error {
	start := time.Now()
	raw, err := decode.Decode(ctx, s.Data, w.fps, w.lb)
	metrics.DecodeSeconds.Observe(time.Since(start).Seconds())
	var exit *exec.ExitError
	if err != nil && (len(raw) == 0 || errors.As(err, &exit)) {
		return err
	}
	if len(raw) == 0 {
		return errors.New("decode: segment produced no frames")
	}
	if err != nil {
		// Trailing partial frame: keep the complete ones; retrying the segment would duplicate them.
		metrics.IngestErrors.WithLabelValues(w.cam.ID, "decode").Inc()
		w.log.Error("decode error", "seq", s.Seq, "error", err)
	}
	for i, rgb := range raw {
		w.m.store.Push(domain.Frame{
			CameraID: w.cam.ID, Timestamp: decode.FrameTimestamp(s.PDT, i, w.fps), FPS: w.fps,
			FrameW: w.cam.FrameWidth, FrameH: w.cam.FrameHeight, RGB: rgb,
		})
	}
	return nil
}
