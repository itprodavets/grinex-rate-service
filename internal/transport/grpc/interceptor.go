package grpc

import (
	"context"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"

	"github.com/itprodavets/grinex-rate-service/internal/observability"
)

// MetricsInterceptor records per-call metrics: every RPC ends up as a counter
// increment labelled by gRPC status code. The interceptor is registered once
// in main() and covers every method on the server without per-handler changes.
func MetricsInterceptor(m *observability.Metrics) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		resp, err := handler(ctx, req)
		code := status.Code(err).String()
		m.GRPCRatesRequests.WithLabelValues(code).Inc()
		return resp, err
	}
}

// LoggingInterceptor logs every unary call with its method, duration and
// resulting status code. Kept separate from metrics so each concern is a
// single focused interceptor.
func LoggingInterceptor(log *zap.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)
		log.Info("grpc call",
			zap.String("method", info.FullMethod),
			zap.Duration("duration", time.Since(start)),
			zap.String("code", status.Code(err).String()),
		)
		return resp, err
	}
}
