package observability

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics holds application-level Prometheus counters and histograms.
// Uses an isolated registry (not the global default) for clean testing.
type Metrics struct {
	Registry *prometheus.Registry

	GrinexRequests    *prometheus.CounterVec
	GrinexDuration    *prometheus.HistogramVec
	DBInsertDuration  prometheus.Histogram
	GRPCRatesRequests *prometheus.CounterVec
}

func NewMetrics() *Metrics {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)
	factory := promauto.With(reg)

	return &Metrics{
		Registry: reg,
		GrinexRequests: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "grinex_requests_total",
			Help: "Grinex API requests by status.",
		}, []string{"status"}),
		GrinexDuration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "grinex_request_duration_seconds",
			Help:    "Grinex API request duration.",
			Buckets: prometheus.DefBuckets,
		}, []string{"status"}),
		DBInsertDuration: factory.NewHistogram(prometheus.HistogramOpts{
			Name:    "db_rates_insert_duration_seconds",
			Help:    "Duration of rates table INSERTs.",
			Buckets: prometheus.DefBuckets,
		}),
		GRPCRatesRequests: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "grpc_rates_requests_total",
			Help: "GetRates gRPC calls by status code.",
		}, []string{"code"}),
	}
}
