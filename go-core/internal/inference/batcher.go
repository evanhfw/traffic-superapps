package inference

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"traffic/go-core/internal/domain"
	"traffic/go-core/internal/frames"
	"traffic/go-core/internal/metrics"
)

const (
	maxBatch     = 4
	inferTimeout = 5 * time.Second
	outputBytes  = ppRows * ppCols * 4 // raw output bytes per frame
)

const emptyROI = `{"lines":[],"zones":[],"homography":null}`

// Inferer runs one batch; *Client implements it.
type Inferer interface {
	Infer(ctx context.Context, input []byte, n int) ([]byte, error)
}

// Publisher publishes to NATS Core; *nats.Conn implements it.
type Publisher interface {
	Publish(subject string, data []byte) error
}

// Batcher is the single global batching loop (spec §9.2.6, §9.2.8).
type Batcher struct {
	store     *frames.Store
	infer     Inferer
	pub       Publisher
	roiConfig func(cameraID string) json.RawMessage
	buf       []byte // batch input, reused
}

// NewBatcher builds a batcher. roiConfig must be safe for concurrent use and
// returns the cached roi_config of a camera; an empty result means no ROI.
func NewBatcher(store *frames.Store, infer Inferer, pub Publisher, roiConfig func(cameraID string) json.RawMessage) *Batcher {
	return &Batcher{store: store, infer: infer, pub: pub, roiConfig: roiConfig,
		buf: make([]byte, 0, maxBatch*frameBytes)}
}

// Run processes batches until ctx is canceled. Only one inference request is in
// flight at a time; the running batch is finished before Run returns.
func (b *Batcher) Run(ctx context.Context) {
	for {
		batch, err := b.store.NextBatch(ctx, maxBatch)
		if err != nil {
			return
		}
		b.process(context.WithoutCancel(ctx), batch)
	}
}

func (b *Batcher) process(ctx context.Context, batch []domain.Frame) {
	b.buf = b.buf[:0]
	valid := batch[:0]
	for _, f := range batch {
		// A wrong sized frame would shift every following frame in the batch.
		if len(f.RGB) != frameBytes || f.FrameW <= 0 || f.FrameH <= 0 {
			slog.Error("invalid frame skipped", "camera_id", f.CameraID, "frame_seq", f.Seq, "bytes", len(f.RGB))
			continue
		}
		b.buf = append(b.buf, f.RGB...)
		valid = append(valid, f)
	}
	n := len(valid)
	if n == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, inferTimeout)
	defer cancel()
	metrics.InferBatchSize.Observe(float64(n))
	start := time.Now()
	raw, err := b.infer.Infer(ctx, b.buf, n)
	metrics.InferLatencySeconds.Observe(time.Since(start).Seconds())
	if err == nil && len(raw) != n*outputBytes {
		err = fmt.Errorf("inference: raw output is %d bytes, want %d for n=%d", len(raw), n*outputBytes, n)
	}
	if err != nil {
		metrics.InferErrors.Inc()
		for _, f := range valid {
			slog.Error("inference failed, frame discarded", "camera_id", f.CameraID, "frame_seq", f.Seq, "error", err)
		}
		return
	}

	// Each frame is post-processed on its own because cameras differ in letterbox.
	for i, f := range valid {
		dets, err := PostProcess(raw[i*outputBytes:(i+1)*outputBytes], 1, domain.NewLetterbox(f.FrameW, f.FrameH))
		if err != nil {
			metrics.InferErrors.Inc()
			slog.Error("post-process failed", "camera_id", f.CameraID, "frame_seq", f.Seq, "error", err)
			continue
		}
		b.publish(f, dets[0])
	}
}

func (b *Batcher) publish(f domain.Frame, boxes []domain.Detection) {
	roi := b.roiConfig(f.CameraID)
	if len(roi) == 0 {
		roi = json.RawMessage(emptyROI)
	}
	data, err := json.Marshal(domain.DetectionsMsg{
		CameraID:  f.CameraID,
		FrameSeq:  f.Seq,
		Timestamp: f.Timestamp.UTC().Format("2006-01-02T15:04:05.000Z"),
		FPS:       f.FPS,
		FrameW:    f.FrameW,
		FrameH:    f.FrameH,
		ROIConfig: roi,
		Boxes:     boxes,
	})
	if err == nil {
		err = b.pub.Publish("detections."+f.CameraID, data)
	}
	if err != nil {
		metrics.NATSPublishErrors.Inc()
		slog.Error("publish detections failed", "camera_id", f.CameraID, "frame_seq", f.Seq, "error", err)
	}
}
