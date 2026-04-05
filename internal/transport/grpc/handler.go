// Package grpc maps protobuf messages to the service layer and back.
// It is the only place where proto types are allowed to appear.
package grpc

import (
	"context"
	"errors"

	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	ratesv1 "github.com/itprodavets/grinex-rate-service/gen/go/rates/v1"
	"github.com/itprodavets/grinex-rate-service/internal/domain"
	"github.com/itprodavets/grinex-rate-service/internal/service"
)

// Service is the contract the handler needs from the business layer.
// Kept as an interface so the handler is trivially unit-testable.
type Service interface {
	GetRates(ctx context.Context, in service.GetRatesInput) (service.GetRatesOutput, error)
}

// Handler implements ratesv1.RatesServiceServer.
type Handler struct {
	ratesv1.UnimplementedRatesServiceServer

	svc Service
	log *zap.Logger
}

// NewHandler wires the service and logger into a gRPC handler.
func NewHandler(svc Service, log *zap.Logger) *Handler {
	return &Handler{svc: svc, log: log}
}

// GetRates is the only RPC exposed by this service.
func (h *Handler) GetRates(ctx context.Context, req *ratesv1.GetRatesRequest) (*ratesv1.GetRatesResponse, error) {
	if req == nil || len(req.GetAggregations()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "at least one aggregation must be supplied")
	}

	aggs, err := fromProtoAggregations(req.GetAggregations())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid aggregation: %v", err)
	}

	out, err := h.svc.GetRates(ctx, service.GetRatesInput{
		Market:       req.GetMarket(),
		Aggregations: aggs,
	})
	if err != nil {
		return nil, toGRPCError(err, h.log)
	}

	return toProtoResponse(out), nil
}

// fromProtoAggregations translates wire-format aggregation specs into the
// internal domain representation with validation.
func fromProtoAggregations(specs []*ratesv1.AggregationSpec) ([]domain.Aggregation, error) {
	out := make([]domain.Aggregation, 0, len(specs))
	for i, s := range specs {
		if s == nil {
			return nil, errIndexed(i, errors.New("spec is nil"))
		}
		switch k := s.GetKind().(type) {
		case *ratesv1.AggregationSpec_TopN:
			a := domain.Aggregation{Kind: domain.AggregationTopN, N: k.TopN.GetPosition()}
			if err := a.Validate(); err != nil {
				return nil, errIndexed(i, err)
			}
			out = append(out, a)
		case *ratesv1.AggregationSpec_AvgNm:
			a := domain.Aggregation{
				Kind: domain.AggregationAvgNM,
				N:    k.AvgNm.GetFrom(),
				M:    k.AvgNm.GetTo(),
			}
			if err := a.Validate(); err != nil {
				return nil, errIndexed(i, err)
			}
			out = append(out, a)
		default:
			return nil, errIndexed(i, errors.New("unknown aggregation kind"))
		}
	}
	return out, nil
}

func toProtoResponse(out service.GetRatesOutput) *ratesv1.GetRatesResponse {
	resp := &ratesv1.GetRatesResponse{
		FetchedAt: timestamppb.New(out.Snapshot.FetchedAt),
		Market:    out.Snapshot.Market,
		Results:   make([]*ratesv1.AggregationResult, 0, len(out.Results)),
	}
	if !out.Snapshot.SourceTS.IsZero() {
		resp.SourceTs = timestamppb.New(out.Snapshot.SourceTS)
	}
	for _, r := range out.Results {
		resp.Results = append(resp.Results, &ratesv1.AggregationResult{
			Spec: toProtoSpec(r.Spec),
			Ask:  r.Ask.String(),
			Bid:  r.Bid.String(),
		})
	}
	return resp
}

func toProtoSpec(a domain.Aggregation) *ratesv1.AggregationSpec {
	switch a.Kind {
	case domain.AggregationTopN:
		return &ratesv1.AggregationSpec{
			Kind: &ratesv1.AggregationSpec_TopN{TopN: &ratesv1.TopN{Position: a.N}},
		}
	case domain.AggregationAvgNM:
		return &ratesv1.AggregationSpec{
			Kind: &ratesv1.AggregationSpec_AvgNm{AvgNm: &ratesv1.AvgNM{From: a.N, To: a.M}},
		}
	default:
		return &ratesv1.AggregationSpec{}
	}
}

// toGRPCError translates domain/service errors into gRPC status codes.
// InvalidArgument for user-caused issues, Unavailable for upstream failures,
// Internal as a safe default.
func toGRPCError(err error, log *zap.Logger) error {
	switch {
	case errors.Is(err, domain.ErrNoAggregations),
		errors.Is(err, domain.ErrInvalidRange),
		errors.Is(err, domain.ErrInvalidPosition),
		errors.Is(err, domain.ErrNotEnoughLevels),
		errors.Is(err, domain.ErrEmptySnapshot),
		errors.Is(err, domain.ErrUnknownAggregate):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		log.Error("get rates failed", zap.Error(err))
		return status.Error(codes.Internal, "internal error")
	}
}

type indexedErr struct {
	index int
	err   error
}

func (e *indexedErr) Error() string { return e.err.Error() }
func (e *indexedErr) Unwrap() error { return e.err }

func errIndexed(i int, err error) error { return &indexedErr{index: i, err: err} }
