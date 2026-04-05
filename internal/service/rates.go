// Package service is the thin orchestration layer between the gRPC transport
// and external dependencies (Grinex HTTP + PostgreSQL).
//
// All cross-cutting concerns (timing, metrics, error wrapping) live here so
// neither the handler nor the repository has to know about observability.
package service

import (
	"context"
	"fmt"
	"time"

	"github.com/itprodavets/grinex-rate-service/internal/domain"
	"github.com/itprodavets/grinex-rate-service/internal/observability"
)

// Fetcher pulls an order book snapshot from an upstream source.
// Defined as an interface so the service is unit-testable with a fake.
type Fetcher interface {
	FetchDepth(ctx context.Context, market string) (domain.Snapshot, error)
}

// Storage persists a snapshot together with the aggregations returned to the caller.
type Storage interface {
	SaveSnapshot(ctx context.Context, snap domain.Snapshot, aggs []domain.AggregationResult) (int64, error)
}

// RatesService is the orchestrator of the GetRates use case.
type RatesService struct {
	fetcher        Fetcher
	storage        Storage
	metrics        *observability.Metrics
	defaultMarket  string
	requestTimeout time.Duration
}

// Options configures RatesService. Zero-value fields fall back to sane defaults.
type Options struct {
	DefaultMarket  string
	RequestTimeout time.Duration // hard upper bound per GetRates call; 0 = no override
}

// New constructs a RatesService. defaultMarket is used when the caller
// does not provide one in the request. requestTimeout caps the total
// fetch+aggregate+save duration — if the incoming ctx has no deadline
// (e.g. a naive client) we still bound the work the server performs.
func New(f Fetcher, s Storage, m *observability.Metrics, opts Options) *RatesService {
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = 10 * time.Second
	}
	return &RatesService{
		fetcher:        f,
		storage:        s,
		metrics:        m,
		defaultMarket:  opts.DefaultMarket,
		requestTimeout: opts.RequestTimeout,
	}
}

// GetRatesInput carries the inbound request data in transport-agnostic form.
type GetRatesInput struct {
	Market       string
	Aggregations []domain.Aggregation
}

// GetRatesOutput is the computed result returned to the transport layer.
type GetRatesOutput struct {
	Snapshot domain.Snapshot
	Results  []domain.AggregationResult
}

// GetRates is the main use case: fetch → aggregate → persist → return.
//
// Persistence happens AFTER aggregation with the original ctx: if the
// upstream fetch fails, we never touch the DB; if aggregation fails on
// invalid input, we also don't touch the DB (nothing useful to save).
func (s *RatesService) GetRates(ctx context.Context, in GetRatesInput) (GetRatesOutput, error) {
	if len(in.Aggregations) == 0 {
		return GetRatesOutput{}, domain.ErrNoAggregations
	}

	// Apply a hard ceiling on per-request work. If the caller already set a
	// tighter deadline, `WithTimeout` honours whichever is shorter.
	ctx, cancel := context.WithTimeout(ctx, s.requestTimeout)
	defer cancel()

	market := in.Market
	if market == "" {
		market = s.defaultMarket
	}

	snap, err := s.fetchInstrumented(ctx, market)
	if err != nil {
		return GetRatesOutput{}, fmt.Errorf("fetch depth: %w", err)
	}

	results := make([]domain.AggregationResult, 0, len(in.Aggregations))
	for _, agg := range in.Aggregations {
		res, err := agg.Apply(snap)
		if err != nil {
			return GetRatesOutput{}, fmt.Errorf("apply aggregation %v: %w", agg, err)
		}
		results = append(results, res)
	}

	if err := s.saveInstrumented(ctx, snap, results); err != nil {
		return GetRatesOutput{}, fmt.Errorf("save snapshot: %w", err)
	}
	return GetRatesOutput{Snapshot: snap, Results: results}, nil
}

func (s *RatesService) fetchInstrumented(ctx context.Context, market string) (domain.Snapshot, error) {
	start := time.Now()
	snap, err := s.fetcher.FetchDepth(ctx, market)
	status := "ok"
	if err != nil {
		status = "error"
	}
	if s.metrics != nil {
		s.metrics.GrinexRequests.WithLabelValues(status).Inc()
		s.metrics.GrinexDuration.WithLabelValues(status).Observe(time.Since(start).Seconds())
	}
	return snap, err
}

func (s *RatesService) saveInstrumented(
	ctx context.Context,
	snap domain.Snapshot,
	results []domain.AggregationResult,
) error {
	start := time.Now()
	_, err := s.storage.SaveSnapshot(ctx, snap, results)
	if s.metrics != nil {
		s.metrics.DBInsertDuration.Observe(time.Since(start).Seconds())
	}
	return err
}
