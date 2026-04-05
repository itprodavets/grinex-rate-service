//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib" // register pgx driver with database/sql for goose
	"github.com/pressly/goose/v3"
	"github.com/shopspring/decimal"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/itprodavets/grinex-rate-service/internal/domain"
	"github.com/itprodavets/grinex-rate-service/migrations"
)

// setupPostgres spins up a disposable PostgreSQL container for a single test.
// We use testcontainers rather than a repository mock because the code under
// test IS the SQL statement — a mock would exercise nothing of substance.
func setupPostgres(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()

	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("rates"),
		postgres.WithUsername("app"),
		postgres.WithPassword("app"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(30*time.Second),
		),
	)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = container.Terminate(ctx) })

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("dsn: %v", err)
	}

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("pool: %v", err)
	}
	t.Cleanup(pool.Close)

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		t.Fatalf("dialect: %v", err)
	}
	db, err := goose.OpenDBWithDriver("postgres", dsn)
	if err != nil {
		t.Fatalf("goose open: %v", err)
	}
	defer db.Close()
	if err := goose.Up(db, "."); err != nil {
		t.Fatalf("goose up: %v", err)
	}

	return pool
}

func TestRatesRepository_SaveSnapshot(t *testing.T) {
	pool := setupPostgres(t)
	repo := NewRatesRepository(pool)

	now := time.Now().UTC().Truncate(time.Second)
	snap := domain.Snapshot{
		Market:    "usdta7a5",
		FetchedAt: now,
		SourceTS:  now.Add(-time.Second),
		Asks: []domain.Level{
			{Price: decimal.RequireFromString("80.88"), Volume: decimal.RequireFromString("100")},
			{Price: decimal.RequireFromString("80.90"), Volume: decimal.RequireFromString("50")},
		},
		Bids: []domain.Level{
			{Price: decimal.RequireFromString("80.70"), Volume: decimal.RequireFromString("30")},
			{Price: decimal.RequireFromString("80.65"), Volume: decimal.RequireFromString("20")},
		},
	}
	aggs := []domain.AggregationResult{
		{
			Spec: domain.Aggregation{Kind: domain.AggregationTopN, N: 1},
			Ask:  snap.Asks[0].Price, Bid: snap.Bids[0].Price,
		},
		{
			Spec: domain.Aggregation{Kind: domain.AggregationAvgNM, N: 1, M: 2},
			Ask:  decimal.RequireFromString("80.89"), Bid: decimal.RequireFromString("80.675"),
		},
	}

	id, err := repo.SaveSnapshot(context.Background(), snap, aggs)
	if err != nil {
		t.Fatalf("SaveSnapshot: %v", err)
	}
	if id == 0 {
		t.Fatal("expected non-zero id")
	}

	var market string
	var askTop1 string
	err = pool.QueryRow(context.Background(),
		"SELECT market, ask_top1::text FROM rates WHERE id=$1", id).
		Scan(&market, &askTop1)
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if market != "usdta7a5" {
		t.Errorf("market = %s", market)
	}
	if askTop1 != "80.88000000" {
		t.Errorf("ask_top1 = %s, want 80.88000000", askTop1)
	}
}

func TestRatesRepository_Ping(t *testing.T) {
	pool := setupPostgres(t)
	repo := NewRatesRepository(pool)
	if err := repo.Ping(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
}

func TestRatesRepository_SaveEmptySnapshot(t *testing.T) {
	pool := setupPostgres(t)
	repo := NewRatesRepository(pool)
	_, err := repo.SaveSnapshot(context.Background(), domain.Snapshot{Market: "x"}, nil)
	if err == nil {
		t.Fatal("expected error for empty snapshot")
	}
}
