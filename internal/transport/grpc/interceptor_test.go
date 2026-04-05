package grpc

import (
	"context"
	"errors"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/itprodavets/grinex-rate-service/internal/observability"
)

func TestMetricsInterceptor_Counts(t *testing.T) {
	m := observability.NewMetrics()
	interceptor := MetricsInterceptor(m)
	info := &grpc.UnaryServerInfo{FullMethod: "/rates.v1.RatesService/GetRates"}

	// OK call
	_, _ = interceptor(context.Background(), nil, info, func(context.Context, any) (any, error) {
		return "ok", nil
	})
	// InvalidArgument call
	_, _ = interceptor(context.Background(), nil, info, func(context.Context, any) (any, error) {
		return nil, status.Error(codes.InvalidArgument, "bad")
	})
	// Plain error: gRPC status package maps non-status errors to Unknown.
	_, _ = interceptor(context.Background(), nil, info, func(context.Context, any) (any, error) {
		return nil, errors.New("boom")
	})

	if got := testutil.ToFloat64(m.GRPCRatesRequests.WithLabelValues("OK")); got != 1 {
		t.Errorf("OK counter = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.GRPCRatesRequests.WithLabelValues("InvalidArgument")); got != 1 {
		t.Errorf("InvalidArgument counter = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.GRPCRatesRequests.WithLabelValues("Unknown")); got != 1 {
		t.Errorf("Unknown counter = %v, want 1", got)
	}
}

func TestLoggingInterceptor_DoesNotSwallowErrors(t *testing.T) {
	interceptor := LoggingInterceptor(zap.NewNop())
	info := &grpc.UnaryServerInfo{FullMethod: "/test/Call"}
	wantErr := status.Error(codes.NotFound, "nope")
	_, err := interceptor(context.Background(), nil, info, func(context.Context, any) (any, error) {
		return nil, wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Errorf("err = %v, want %v", err, wantErr)
	}
}
