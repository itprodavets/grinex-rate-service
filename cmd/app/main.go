package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	ratesv1 "github.com/itprodavets/grinex-rate-service/gen/go/rates/v1"
	"github.com/itprodavets/grinex-rate-service/internal/client/grinex"
	"github.com/itprodavets/grinex-rate-service/internal/config"
	"github.com/itprodavets/grinex-rate-service/internal/observability"
	"github.com/itprodavets/grinex-rate-service/internal/repository"
	"github.com/itprodavets/grinex-rate-service/internal/service"
	grpctransport "github.com/itprodavets/grinex-rate-service/internal/transport/grpc"
	"github.com/itprodavets/grinex-rate-service/migrations"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "fatal: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	log, err := observability.NewLogger(cfg.LogLevel, cfg.LogEncoding)
	if err != nil {
		return fmt.Errorf("build logger: %w", err)
	}
	defer func() { _ = log.Sync() }()

	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	tracerShutdown, err := observability.NewTracer(rootCtx, cfg.OTLPEndpoint)
	if err != nil {
		return fmt.Errorf("init tracer: %w", err)
	}

	if err := applyMigrations(cfg.DB.DSN(), log); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	pool, err := pgxpool.New(rootCtx, cfg.DB.DSN())
	if err != nil {
		return fmt.Errorf("db pool: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(rootCtx); err != nil {
		return fmt.Errorf("db ping: %w", err)
	}

	metrics := observability.NewMetrics()
	repo := repository.NewRatesRepository(pool)
	grinexClient := grinex.New(grinex.Options{
		BaseURL: cfg.Grinex.BaseURL,
		Timeout: cfg.Grinex.Timeout,
	})

	if err := validateMarket(rootCtx, grinexClient, cfg.Grinex.Market, log); err != nil {
		return err
	}

	ratesService := service.New(grinexClient, repo, metrics, service.Options{
		DefaultMarket:  cfg.Grinex.Market,
		RequestTimeout: 10 * time.Second,
	})

	grpcSrv := grpc.NewServer(
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(
			grpctransport.LoggingInterceptor(log),
			grpctransport.MetricsInterceptor(metrics),
		),
	)
	ratesv1.RegisterRatesServiceServer(grpcSrv, grpctransport.NewHandler(ratesService, log))

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthSrv.SetServingStatus("rates.v1.RatesService", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(grpcSrv, healthSrv)
	reflection.Register(grpcSrv)

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(metrics.Registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := repo.Ping(ctx); err != nil {
			http.Error(w, "db unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	httpSrv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	g, gCtx := errgroup.WithContext(rootCtx)

	g.Go(func() error { return watchDBHealth(gCtx, repo, healthSrv, log) })

	g.Go(func() error {
		var lc net.ListenConfig
		lis, err := lc.Listen(gCtx, "tcp", fmt.Sprintf(":%d", cfg.GRPCPort))
		if err != nil {
			return fmt.Errorf("grpc listen: %w", err)
		}
		log.Info("grpc server listening", zap.Int("port", cfg.GRPCPort))
		if err := grpcSrv.Serve(lis); err != nil {
			return fmt.Errorf("grpc serve: %w", err)
		}
		return nil
	})

	g.Go(func() error {
		log.Info("http server listening", zap.Int("port", cfg.HTTPPort))
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http serve: %w", err)
		}
		return nil
	})

	g.Go(func() error {
		<-gCtx.Done()
		shutdown(cfg.ShutdownTimeout, grpcSrv, httpSrv, tracerShutdown, log)
		return nil
	})

	if err := g.Wait(); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("server stopped with error", zap.Error(err))
		return err
	}
	log.Info("service stopped")
	return nil
}

func shutdown(timeout time.Duration, grpcSrv *grpc.Server, httpSrv *http.Server,
	tracerShutdown func(context.Context) error, log *zap.Logger) {
	log.Info("shutdown initiated")
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	done := make(chan struct{})
	go func() {
		grpcSrv.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
		log.Info("grpc server stopped gracefully")
	case <-ctx.Done():
		log.Warn("grpc graceful stop timed out, forcing stop")
		grpcSrv.Stop()
	}

	if err := httpSrv.Shutdown(ctx); err != nil {
		log.Warn("http shutdown error", zap.Error(err))
	}
	if err := tracerShutdown(ctx); err != nil {
		log.Warn("tracer shutdown error", zap.Error(err))
	}
}

// validateMarket checks the configured market exists on Grinex.
// Network failure is a warning (non-fatal), invalid market is fatal.
func validateMarket(ctx context.Context, c *grinex.Client, market string, log *zap.Logger) error {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	markets, err := c.ListMarkets(probeCtx)
	if err != nil {
		log.Warn("market validation skipped: could not list markets",
			zap.String("configured_market", market), zap.Error(err))
		return nil
	}
	for _, m := range markets {
		if m == market {
			log.Info("market validated", zap.String("market", market))
			return nil
		}
	}
	sort.Strings(markets)
	return fmt.Errorf("configured market %q is not supported by Grinex; available: %s",
		market, strings.Join(markets, ", "))
}

// watchDBHealth updates gRPC health status based on DB connectivity.
// Only logs on state transitions to keep output quiet.
type pinger interface {
	Ping(ctx context.Context) error
}

func watchDBHealth(ctx context.Context, repo pinger, healthSrv *health.Server, log *zap.Logger) error {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()

	lastOK := true
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := repo.Ping(pingCtx)
			cancel()

			ok := err == nil
			if ok == lastOK {
				continue
			}
			lastOK = ok
			if ok {
				healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
				healthSrv.SetServingStatus("rates.v1.RatesService", healthpb.HealthCheckResponse_SERVING)
				log.Info("db healthy again — serving")
			} else {
				healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)
				healthSrv.SetServingStatus("rates.v1.RatesService", healthpb.HealthCheckResponse_NOT_SERVING)
				log.Warn("db unhealthy — NOT_SERVING", zap.Error(err))
			}
		}
	}
}

func applyMigrations(dsn string, log *zap.Logger) error {
	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("goose dialect: %w", err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("migrations db open: %w", err)
	}
	defer func() { _ = db.Close() }()
	if err := goose.Up(db, "."); err != nil {
		return fmt.Errorf("goose up: %w", err)
	}
	log.Info("migrations applied")
	return nil
}
