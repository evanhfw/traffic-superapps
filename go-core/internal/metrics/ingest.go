package metrics

import (
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// HLS ingest metrics (spec §9.2.4).
var (
	IngestSegments = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ingest_segments_total", Help: "HLS segments processed successfully.",
	}, []string{"camera_id"})
	IngestErrors = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "ingest_errors_total", Help: "Failed ingest rounds by stage (playlist, download, decode).",
	}, []string{"camera_id", "stage"})
	IngestUp = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Name: "ingest_up", Help: "1 if the last ingest round succeeded, else 0.",
	}, []string{"camera_id"})
	IngestSegmentAge = newAgeCollector()
)

// AgeCollector exports ingest_segment_age_seconds, computed at scrape time so
// that it keeps growing while ingest is stalled or blocked.
type AgeCollector struct {
	desc *prometheus.Desc
	mu   sync.Mutex
	pdt  map[string]time.Time
}

func newAgeCollector() *AgeCollector {
	c := &AgeCollector{
		desc: prometheus.NewDesc("ingest_segment_age_seconds", "Now minus the PDT of the last processed segment.", []string{"camera_id"}, nil),
		pdt:  map[string]time.Time{},
	}
	prometheus.MustRegister(c)
	return c
}

// Set records the PDT of the last processed segment of a camera.
func (c *AgeCollector) Set(cameraID string, pdt time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pdt[cameraID] = pdt
}

// Delete removes the series of a camera.
func (c *AgeCollector) Delete(cameraID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.pdt, cameraID)
}

// Describe implements prometheus.Collector.
func (c *AgeCollector) Describe(ch chan<- *prometheus.Desc) { ch <- c.desc }

// Collect implements prometheus.Collector.
func (c *AgeCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, pdt := range c.pdt {
		ch <- prometheus.MustNewConstMetric(c.desc, prometheus.GaugeValue, time.Since(pdt).Seconds(), id)
	}
}
