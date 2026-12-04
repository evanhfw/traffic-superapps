package metrics

import "github.com/prometheus/client_golang/prometheus"

// Sink holds the DB sink metrics (spec §9.2.9).
type Sink struct {
	Rows   *prometheus.CounterVec // label "table"
	Errors prometheus.Counter
	Lag    prometheus.Gauge
}

// NewSink creates and registers the DB sink metrics.
func NewSink(reg prometheus.Registerer) *Sink {
	m := &Sink{
		Rows:   prometheus.NewCounterVec(prometheus.CounterOpts{Name: "db_sink_rows_total", Help: "Rows inserted by the DB sink."}, []string{"table"}),
		Errors: prometheus.NewCounter(prometheus.CounterOpts{Name: "db_sink_errors_total", Help: "Failed batches and rejected messages in the DB sink."}),
		Lag:    prometheus.NewGauge(prometheus.GaugeOpts{Name: "db_sink_lag_seconds", Help: "Age of the oldest message in the last batch since JetStream publish."}),
	}
	reg.MustRegister(m.Rows, m.Errors, m.Lag)
	return m
}
