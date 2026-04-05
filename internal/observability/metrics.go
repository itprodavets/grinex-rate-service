package observability

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics is the set of application-specific Prometheus metrics.
//
// We intentionally DO NOT use the global prometheus.DefaultRegisterer in
// production wiring — keeping the registry explicit makes tests straightforward
// (each test can create an isolated registry) and avoids global collisions.
type Metrics struct {
	Registry *prometheus.Registry

	GrinexRequests    *prometheus.CounterVec
	GrinexDuration    *prometheus.HistogramVec
	DBInsertDuration  prometheus.Histogram
	GRPCRatesRequests *prometheus.CounterVec
}

// NewMetrics creates a fresh registry populated with service metrics and
// the standard Go runtime + process collectors.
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
			Help: "Number of Grinex API requests performed, labelled by status.",
		}, []string{"status"}),
		GrinexDuration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "grinex_request_duration_seconds",
			Help:    "Duration of Grinex API requests.",
			Buckets: prometheus.DefBuckets,
		}, []string{"status"}),
		DBInsertDuration: factory.NewHistogram(prometheus.HistogramOpts{
			Name:    "db_rates_insert_duration_seconds",
			Help:    "Duration of rates table INSERTs.",
			Buckets: prometheus.DefBuckets,
		}),
		GRPCRatesRequests: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "grpc_rates_requests_total",
			Help: "Number of GetRates gRPC calls, labelled by status code.",
		}, []string{"code"}),
	}
}
