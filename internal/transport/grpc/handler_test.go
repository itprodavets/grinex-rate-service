package grpc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ratesv1 "github.com/itprodavets/grinex-rate-service/gen/go/rates/v1"
	"github.com/itprodavets/grinex-rate-service/internal/domain"
	"github.com/itprodavets/grinex-rate-service/internal/service"
)

type stubService struct {
	out service.GetRatesOutput
	err error

	seenMarket string
	seenAggs   []domain.Aggregation
}

func (s *stubService) GetRates(_ context.Context, in service.GetRatesInput) (service.GetRatesOutput, error) {
	s.seenMarket = in.Market
	s.seenAggs = in.Aggregations
	return s.out, s.err
}

func TestHandler_GetRates_Happy(t *testing.T) {
	fetchedAt := time.Now().UTC()
	stub := &stubService{
		out: service.GetRatesOutput{
			Snapshot: domain.Snapshot{Market: "usdta7a5", FetchedAt: fetchedAt},
			Results: []domain.AggregationResult{
				{
					Spec: domain.Aggregation{Kind: domain.AggregationTopN, N: 1},
					Ask:  decimal.RequireFromString("100.1"),
					Bid:  decimal.RequireFromString("99.9"),
				},
			},
		},
	}
	h := NewHandler(stub, zap.NewNop())

	resp, err := h.GetRates(context.Background(), &ratesv1.GetRatesRequest{
		Market: "usdta7a5",
		Aggregations: []*ratesv1.AggregationSpec{
			{Kind: &ratesv1.AggregationSpec_TopN{TopN: &ratesv1.TopN{Position: 1}}},
		},
	})
	if err != nil {
		t.Fatalf("GetRates: %v", err)
	}
	if resp.GetMarket() != "usdta7a5" {
		t.Errorf("market = %s", resp.GetMarket())
	}
	if len(resp.GetResults()) != 1 {
		t.Fatalf("results = %d", len(resp.GetResults()))
	}
	if resp.GetResults()[0].GetAsk() != "100.1" {
		t.Errorf("ask = %s", resp.GetResults()[0].GetAsk())
	}
	if stub.seenMarket != "usdta7a5" {
		t.Errorf("service did not receive market")
	}
	if len(stub.seenAggs) != 1 || stub.seenAggs[0].N != 1 {
		t.Errorf("service did not receive aggregations: %+v", stub.seenAggs)
	}
}

func TestHandler_GetRates_EmptyAggregations_InvalidArgument(t *testing.T) {
	h := NewHandler(&stubService{}, zap.NewNop())
	_, err := h.GetRates(context.Background(), &ratesv1.GetRatesRequest{})
	if code := status.Code(err); code != codes.InvalidArgument {
		t.Errorf("code = %v, want InvalidArgument", code)
	}
}

func TestHandler_GetRates_NotEnoughLevels_FailedPrecondition(t *testing.T) {
	h := NewHandler(&stubService{err: domain.ErrNotEnoughLevels}, zap.NewNop())
	_, err := h.GetRates(context.Background(), &ratesv1.GetRatesRequest{
		Aggregations: []*ratesv1.AggregationSpec{
			{Kind: &ratesv1.AggregationSpec_TopN{TopN: &ratesv1.TopN{Position: 100}}},
		},
	})
	if code := status.Code(err); code != codes.FailedPrecondition {
		t.Errorf("code = %v, want FailedPrecondition", code)
	}
}

func TestHandler_GetRates_UnknownError_Internal(t *testing.T) {
	h := NewHandler(&stubService{err: errors.New("boom")}, zap.NewNop())
	_, err := h.GetRates(context.Background(), &ratesv1.GetRatesRequest{
		Aggregations: []*ratesv1.AggregationSpec{
			{Kind: &ratesv1.AggregationSpec_TopN{TopN: &ratesv1.TopN{Position: 1}}},
		},
	})
	if code := status.Code(err); code != codes.Internal {
		t.Errorf("code = %v, want Internal", code)
	}
}

func TestHandler_GetRates_InvalidSpec(t *testing.T) {
	h := NewHandler(&stubService{}, zap.NewNop())
	_, err := h.GetRates(context.Background(), &ratesv1.GetRatesRequest{
		Aggregations: []*ratesv1.AggregationSpec{
			{Kind: &ratesv1.AggregationSpec_AvgNm{AvgNm: &ratesv1.AvgNM{From: 5, To: 2}}},
		},
	})
	if code := status.Code(err); code != codes.InvalidArgument {
		t.Errorf("code = %v, want InvalidArgument", code)
	}
}
