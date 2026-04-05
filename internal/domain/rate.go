// Package domain contains transport-agnostic types describing an order book
// snapshot and the aggregations applied on top of it.
//
// Prices and volumes are modeled with shopspring/decimal to avoid binary
// floating-point rounding errors — something that consistently bites money code.
package domain

import (
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// Side identifies which side of the order book a level belongs to.
type Side string

const (
	SideAsk Side = "ask"
	SideBid Side = "bid"
)

// Level is a single order book entry: price and available volume.
type Level struct {
	Price  decimal.Decimal
	Volume decimal.Decimal
}

// Snapshot is a full order book snapshot at a point in time.
// Asks MUST be sorted ascending by price, bids descending — invariant enforced
// by the Grinex client, so consumers can rely on `[0]` being the best level.
type Snapshot struct {
	Market    string
	FetchedAt time.Time
	SourceTS  time.Time
	Asks      []Level
	Bids      []Level
}

// AggregationKind enumerates supported aggregation algorithms.
type AggregationKind int

const (
	AggregationTopN AggregationKind = iota + 1
	AggregationAvgNM
)

// Aggregation is a request to compute one aggregation over ask/bid sides.
type Aggregation struct {
	Kind AggregationKind
	// N is used by TopN (position) and AvgNM (range start).
	N uint32
	// M is used by AvgNM only (range end, inclusive).
	M uint32
}

// AggregationResult carries the computed ask/bid values for a single spec.
type AggregationResult struct {
	Spec Aggregation
	Ask  decimal.Decimal
	Bid  decimal.Decimal
}

// Sentinel errors exposed by aggregation/domain logic.
var (
	ErrNoAggregations   = errors.New("at least one aggregation must be requested")
	ErrInvalidRange     = errors.New("aggregation range is invalid: require 1 <= from <= to")
	ErrInvalidPosition  = errors.New("aggregation position must be >= 1")
	ErrNotEnoughLevels  = errors.New("order book does not contain enough levels for aggregation")
	ErrUnknownAggregate = errors.New("unknown aggregation kind")
	ErrEmptySnapshot    = errors.New("order book snapshot is empty")
)

// Validate returns an error if the aggregation specification is malformed.
// It does NOT check whether the target snapshot has enough levels — that is
// the responsibility of Apply, which has access to the snapshot.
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
