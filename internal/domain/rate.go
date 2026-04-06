// Package domain contains transport-agnostic types for order book snapshots
// and aggregations. Prices use shopspring/decimal to avoid float rounding.
package domain

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type Side string

const (
	SideAsk Side = "ask"
	SideBid Side = "bid"
)

type Level struct {
	Price  decimal.Decimal
	Volume decimal.Decimal
}

// Snapshot is a full order book at a point in time.
// Asks are sorted ascending, bids descending (enforced by the client).
type Snapshot struct {
	Market    string
	FetchedAt time.Time
	SourceTS  time.Time
	Asks      []Level
	Bids      []Level
}

type AggregationKind int

const (
	AggregationTopN AggregationKind = iota + 1
	AggregationAvgNM
)

type Aggregation struct {
	Kind AggregationKind
	N    uint32 // TopN: position, AvgNM: range start
	M    uint32 // AvgNM: range end (inclusive)
}

type AggregationResult struct {
	Spec Aggregation
	Ask  decimal.Decimal
	Bid  decimal.Decimal
}

var (
	ErrNoAggregations   = errors.New("at least one aggregation must be requested")
	ErrInvalidRange     = errors.New("aggregation range is invalid: require 1 <= from <= to")
	ErrInvalidPosition  = errors.New("aggregation position must be >= 1")
	ErrNotEnoughLevels  = errors.New("order book does not contain enough levels for aggregation")
	ErrUnknownAggregate = errors.New("unknown aggregation kind")
	ErrEmptySnapshot    = errors.New("order book snapshot is empty")
)

// Validate checks the spec itself; doesn't check snapshot size.
func (a Aggregation) Validate() error {
	switch a.Kind {
	case AggregationTopN:
		if a.N < 1 {
			return ErrInvalidPosition
		}
		return nil
	case AggregationAvgNM:
		if a.N < 1 || a.M < a.N {
			return ErrInvalidRange
		}
		return nil
	default:
		return ErrUnknownAggregate
	}
}
