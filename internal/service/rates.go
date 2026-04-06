package service

import (
	"context"
	"fmt"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/itprodavets/grinex-rate-service/internal/domain"
	"github.com/itprodavets/grinex-rate-service/internal/observability"
)

// Fetcher pulls an order book snapshot from an upstream source.
type Fetcher interface {
	FetchDepth(ctx context.Context, market string) (domain.Snapshot, error)
}

// Storage persists a snapshot together with computed aggregations.
type Storage interface {
	SaveSnapshot(ctx context.Context, snap domain.Snapshot, aggs []domain.AggregationResult) (int64, error)
}

// RatesService orchestrates GetRates: fetch → aggregate → persist.
// Concurrent calls for the same market share a single HTTP fetch via singleflight.
type RatesService struct {
	fetcher        Fetcher
	storage        Storage
	metrics        *observability.Metrics
	defaultMarket  string
	requestTimeout time.Duration
	fetchGroup     singleflight.Group
}

type Options struct {
	DefaultMarket  string
	RequestTimeout time.Duration
}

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

type GetRatesInput struct {
	Market       string
	Aggregations []domain.Aggregation
}

type GetRatesOutput struct {
	Snapshot domain.Snapshot
	Results  []domain.AggregationResult
}

// GetRates fetches the order book, computes requested aggregations, persists
// the snapshot and returns results. DB write only happens after successful
// aggregation — no garbage rows on invalid input.
func (s *RatesService) GetRates(ctx context.Context, in GetRatesInput) (GetRatesOutput, error) {
	if len(in.Aggregations) == 0 {
		return GetRatesOutput{}, domain.ErrNoAggregations
	}

	ctx, cancel := context.WithTimeout(ctx, s.requestTimeout)
	defer cancel()

	market := in.Market
	if market == "" {
		market = s.defaultMarket
	}

	// Deduplicate concurrent fetches for the same market.
	// Use a detached context so that one caller's cancellation
	// doesn't abort the shared flight for everyone else.
	v, err, _ := s.fetchGroup.Do(market, func() (any, error) {
		fetchCtx, fetchCancel := context.WithTimeout(context.Background(), s.requestTimeout)
		defer fetchCancel()
		return s.fetchInstrumented(fetchCtx, market)
	})
	if err != nil {
		return GetRatesOutput{}, fmt.Errorf("fetch depth: %w", err)
	}
	snap := v.(domain.Snapshot)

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
