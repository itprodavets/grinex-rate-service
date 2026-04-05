// Package repository holds PostgreSQL data-access code built on top of pgx/v5.
//
// We use pgx directly without any ORM: the query surface is tiny (a single
// INSERT) and pgx gives us native NUMERIC/JSONB support, a lightweight pool
// and clean integration with OpenTelemetry via otelpgx.
package repository

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/itprodavets/grinex-rate-service/internal/domain"
)

// RatesRepository persists order book snapshots and their computed aggregations.
type RatesRepository struct {
	pool *pgxpool.Pool
}

// NewRatesRepository wires the repository to a pgx connection pool.
func NewRatesRepository(pool *pgxpool.Pool) *RatesRepository {
	return &RatesRepository{pool: pool}
}

// SaveSnapshot inserts a snapshot with denormalised top1 prices (for fast
// "current rate" queries) and JSONB payloads with the full order book and
// the aggregation results actually returned to the caller.
//
// The whole order book is stored for auditability: if we discover a bug in
// aggregation code later we can recompute values from historical snapshots.
func (r *RatesRepository) SaveSnapshot(
	ctx context.Context,
	snap domain.Snapshot,
	aggregates []domain.AggregationResult,
) (int64, error) {
	if len(snap.Asks) == 0 || len(snap.Bids) == 0 {
		return 0, domain.ErrEmptySnapshot
	}

	askTop1 := snap.Asks[0].Price
	bidTop1 := snap.Bids[0].Price

	rawAsks, err := marshalLevels(snap.Asks)
	if err != nil {
		return 0, fmt.Errorf("marshal asks: %w", err)
	}
	rawBids, err := marshalLevels(snap.Bids)
	if err != nil {
		return 0, fmt.Errorf("marshal bids: %w", err)
	}
	aggJSON, err := marshalAggregates(aggregates)
	if err != nil {
		return 0, fmt.Errorf("marshal aggregates: %w", err)
	}

	sourceTS := snap.SourceTS
	if sourceTS.IsZero() {
		sourceTS = snap.FetchedAt
	}

	const q = `
        INSERT INTO rates (market, fetched_at, source_ts, ask_top1, bid_top1, raw_asks, raw_bids, aggregates)
        VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
        RETURNING id`

	var id int64
	err = r.pool.QueryRow(ctx, q,
		snap.Market,
		snap.FetchedAt,
		sourceTS,
		decimalToNumeric(askTop1),
		decimalToNumeric(bidTop1),
		rawAsks,
		rawBids,
		aggJSON,
	).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("insert rate: %w", err)
	}
	return id, nil
}

// Ping verifies connectivity — used by healthcheck.
func (r *RatesRepository) Ping(ctx context.Context) error {
	return r.pool.Ping(ctx)
}

// decimalToNumeric converts shopspring/decimal to pgtype.Numeric so pgx
// can encode it directly in PostgreSQL binary format — no string round-trip,
// no loss of precision. `Int` is the unscaled value, `Exp` is the base-10
// exponent (shopspring exposes both via Coefficient()/Exponent()).
func decimalToNumeric(d decimal.Decimal) pgtype.Numeric {
	return pgtype.Numeric{
		Int:   d.Coefficient(),
		Exp:   d.Exponent(),
		Valid: true,
	}
}

type levelDTO struct {
	Price  string `json:"price"`
	Volume string `json:"volume"`
}

type aggregateDTO struct {
	Kind string `json:"kind"`
	N    uint32 `json:"n"`
	M    uint32 `json:"m,omitempty"`
	Ask  string `json:"ask"`
	Bid  string `json:"bid"`
}

func marshalLevels(levels []domain.Level) ([]byte, error) {
	out := make([]levelDTO, 0, len(levels))
	for _, l := range levels {
		out = append(out, levelDTO{Price: l.Price.String(), Volume: l.Volume.String()})
	}
	return json.Marshal(out)
}

func marshalAggregates(aggs []domain.AggregationResult) ([]byte, error) {
	out := make([]aggregateDTO, 0, len(aggs))
	for _, a := range aggs {
		dto := aggregateDTO{
			N:   a.Spec.N,
			Ask: a.Ask.String(),
			Bid: a.Bid.String(),
		}
		switch a.Spec.Kind {
		case domain.AggregationTopN:
			dto.Kind = "top_n"
		case domain.AggregationAvgNM:
			dto.Kind = "avg_nm"
			dto.M = a.Spec.M
		}
		out = append(out, dto)
	}
	return json.Marshal(out)
}
