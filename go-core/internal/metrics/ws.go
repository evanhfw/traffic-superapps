// Package metrics defines the go-core Prometheus metrics (spec §9.2.13).
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// WSClients is the number of connected overlay WebSocket clients (spec §9.2.11).
var WSClients = promauto.NewGauge(prometheus.GaugeOpts{
	Name: "ws_clients",
	Help: "Connected overlay WebSocket clients.",
})
