package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/itprodavets/grinex-rate-service/internal/domain"
)

type fakeFetcher struct {
	snap domain.Snapshot
	err  error
}

func (f *fakeFetcher) FetchDepth(context.Context, string) (domain.Snapshot, error) {
	return f.snap, f.err
}

type fakeStorage struct {
	mu     sync.Mutex
	saved  int
	lastID int64
	err    error
}

func (s *fakeStorage) SaveSnapshot(_ context.Context, _ domain.Snapshot, _ []domain.AggregationResult) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return 0, s.err
	}
	s.saved++
	s.lastID++
	return s.lastID, nil
}

func levels(prices ...string) []domain.Level {
	out := make([]domain.Level, 0, len(prices))
	for _, p := range prices {
		out = append(out, domain.Level{
			Price:  decimal.RequireFromString(p),
			Volume: decimal.NewFromInt(1),
		})
	}
	return out
}

func TestRatesService_GetRates_Happy(t *testing.T) {
	fetcher := &fakeFetcher{snap: domain.Snapshot{
		Market: "usdta7a5",
		Asks:   levels("100", "101", "102"),
		Bids:   levels("99", "98", "97"),
	}}
	storage := &fakeStorage{}
	svc := New(fetcher, storage, nil, Options{DefaultMarket: "usdta7a5"})

	out, err := svc.GetRates(context.Background(), GetRatesInput{
		Aggregations: []domain.Aggregation{
			{Kind: domain.AggregationTopN, N: 1},
			{Kind: domain.AggregationAvgNM, N: 1, M: 3},
		},
	})
	if err != nil {
		t.Fatalf("GetRates: %v", err)
	}
	if len(out.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(out.Results))
	}
	if out.Results[0].Ask.String() != "100" {
		t.Errorf("top1 ask = %s", out.Results[0].Ask)
	}
	if out.Results[1].Ask.String() != "101" {
		t.Errorf("avg ask = %s", out.Results[1].Ask)
	}
	if storage.saved != 1 {
		t.Errorf("saved = %d, want 1", storage.saved)
	}
}

func TestRatesService_GetRates_MarketOverride(t *testing.T) {
	var seenMarket string
	fetcher := &fakeFetcherFunc{fn: func(_ context.Context, m string) (domain.Snapshot, error) {
		seenMarket = m
		return domain.Snapshot{Market: m, Asks: levels("1"), Bids: levels("1")}, nil
	}}
	svc := New(fetcher, &fakeStorage{}, nil, Options{DefaultMarket: "default"})

	_, err := svc.GetRates(context.Background(), GetRatesInput{
		Market:       "custom",
		Aggregations: []domain.Aggregation{{Kind: domain.AggregationTopN, N: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if seenMarket != "custom" {
		t.Errorf("market = %s, want custom", seenMarket)
	}

	_, err = svc.GetRates(context.Background(), GetRatesInput{
		Aggregations: []domain.Aggregation{{Kind: domain.AggregationTopN, N: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if seenMarket != "default" {
		t.Errorf("market = %s, want default (fallback)", seenMarket)
	}
}

func TestRatesService_GetRates_NoAggregations(t *testing.T) {
	svc := New(&fakeFetcher{}, &fakeStorage{}, nil, Options{DefaultMarket: "x"})
	_, err := svc.GetRates(context.Background(), GetRatesInput{})
	if !errors.Is(err, domain.ErrNoAggregations) {
		t.Fatalf("err = %v, want ErrNoAggregations", err)
	}
}

func TestRatesService_GetRates_FetchError(t *testing.T) {
	wantErr := errors.New("network broke")
	svc := New(&fakeFetcher{err: wantErr}, &fakeStorage{}, nil, Options{DefaultMarket: "x"})
	_, err := svc.GetRates(context.Background(), GetRatesInput{
		Aggregations: []domain.Aggregation{{Kind: domain.AggregationTopN, N: 1}},
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want network broke", err)
	}
}

func TestRatesService_GetRates_AggregationError_NoSave(t *testing.T) {
	fetcher := &fakeFetcher{snap: domain.Snapshot{
		Market: "x",
		Asks:   levels("100"),
		Bids:   levels("99"),
	}}
	storage := &fakeStorage{}
	svc := New(fetcher, storage, nil, Options{DefaultMarket: "x"})

	// position beyond available levels
	_, err := svc.GetRates(context.Background(), GetRatesInput{
		Aggregations: []domain.Aggregation{{Kind: domain.AggregationTopN, N: 5}},
	})
	if !errors.Is(err, domain.ErrNotEnoughLevels) {
		t.Fatalf("err = %v, want ErrNotEnoughLevels", err)
	}
	if storage.saved != 0 {
		t.Errorf("expected no save on aggregation failure, saved = %d", storage.saved)
	}
}

type fakeFetcherFunc struct {
	fn func(context.Context, string) (domain.Snapshot, error)
}

func (f *fakeFetcherFunc) FetchDepth(ctx context.Context, m string) (domain.Snapshot, error) {
	return f.fn(ctx, m)
}

func TestRatesService_GetRates_Singleflight(t *testing.T) {
	var fetchCount atomic.Int32
	gate := make(chan struct{}) // barrier to synchronise goroutines
	slow := &fakeFetcherFunc{fn: func(_ context.Context, _ string) (domain.Snapshot, error) {
		fetchCount.Add(1)
		time.Sleep(50 * time.Millisecond)
		return domain.Snapshot{
			Market: "usdta7a5",
			Asks:   levels("80"),
			Bids:   levels("79"),
		}, nil
	}}
	svc := New(slow, &fakeStorage{}, nil, Options{DefaultMarket: "usdta7a5"})

	const concurrency = 10
	var wg sync.WaitGroup
	errs := make([]error, concurrency)

	wg.Add(concurrency)
	for i := range concurrency {
		go func(idx int) {
			defer wg.Done()
			<-gate // wait until all goroutines are ready
			_, errs[idx] = svc.GetRates(context.Background(), GetRatesInput{
				Aggregations: []domain.Aggregation{{Kind: domain.AggregationTopN, N: 1}},
			})
		}(i)
	}
	close(gate) // release all goroutines at once
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: %v", i, err)
		}
	}
	if n := fetchCount.Load(); n != 1 {
		t.Errorf("fetch called %d times, want 1 (singleflight should deduplicate)", n)
	}
}

func TestRatesService_GetRates_RequestTimeout(t *testing.T) {
	// Fetcher that sleeps longer than the service-level timeout.
	slow := &fakeFetcherFunc{fn: func(ctx context.Context, _ string) (domain.Snapshot, error) {
		select {
		case <-time.After(200 * time.Millisecond):
			return domain.Snapshot{Asks: levels("1"), Bids: levels("1")}, nil
		case <-ctx.Done():
			return domain.Snapshot{}, ctx.Err()
		}
	}}
	svc := New(slow, &fakeStorage{}, nil, Options{
		DefaultMarket:  "x",
		RequestTimeout: 20 * time.Millisecond,
	})
	_, err := svc.GetRates(context.Background(), GetRatesInput{
		Aggregations: []domain.Aggregation{{Kind: domain.AggregationTopN, N: 1}},
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
}
