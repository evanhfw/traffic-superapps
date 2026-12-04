// Package metrics defines the Prometheus metrics of go-core (spec §9.2.13).
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Decoder and frame queue metrics (spec §9.2.5).
var (
	DecodeSeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "decode_seconds", Help: "Duration of one ffmpeg segment decode.",
	})
	FramesDecoded = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "frames_decoded_total", Help: "Decoded frames handed to the frame store.",
	}, []string{"camera_id"})
	FramesDropped = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "frames_dropped_total", Help: "Frames dropped because the camera frame queue was full.",
	}, []string{"camera_id"})
)

// Batcher and publish metrics (spec §9.2.6, §9.2.8).
var (
	InferLatencySeconds = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "infer_latency_seconds", Help: "Duration of one Triton inference request.",
		Buckets: []float64{.005, .01, .02, .03, .04, .05, .06, .08, .1, .15, .25, .5, 1, 2.5, 5},
	})
	InferBatchSize = promauto.NewHistogram(prometheus.HistogramOpts{
		Name: "infer_batch_size", Help: "Frames per Triton inference request.",
		Buckets: []float64{1, 2, 3, 4},
	})
	InferErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "infer_errors_total", Help: "Batches discarded because inference or post-processing failed.",
	})
	NATSPublishErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "nats_publish_errors_total", Help: "Failed detection publishes (not retried).",
	})
)
