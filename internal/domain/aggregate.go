package domain

import (
	"github.com/shopspring/decimal"
)

// avgPrecision is the number of decimal places kept when dividing in avg
// aggregations. 8 mirrors the NUMERIC(20, 8) storage column.
const avgPrecision = 8

// Apply computes the aggregation against ask and bid levels of the snapshot.
// The snapshot is expected to have pre-sorted sides (see Snapshot).
func (a Aggregation) Apply(s Snapshot) (AggregationResult, error) {
	if err := a.Validate(); err != nil {
		return AggregationResult{}, err
	}
	if len(s.Asks) == 0 || len(s.Bids) == 0 {
		return AggregationResult{}, ErrEmptySnapshot
	}
	ask, err := a.computeSide(s.Asks)
	if err != nil {
		return AggregationResult{}, err
	}
	bid, err := a.computeSide(s.Bids)
	if err != nil {
		return AggregationResult{}, err
	}
	return AggregationResult{Spec: a, Ask: ask, Bid: bid}, nil
}

func (a Aggregation) computeSide(levels []Level) (decimal.Decimal, error) {
	switch a.Kind {
	case AggregationTopN:
		return topN(levels, int(a.N))
	case AggregationAvgNM:
		return avgNM(levels, int(a.N), int(a.M))
	default:
		return decimal.Zero, ErrUnknownAggregate
	}
}

// topN returns the price at 1-based position n.
func topN(levels []Level, n int) (decimal.Decimal, error) {
	if n < 1 {
		return decimal.Zero, ErrInvalidPosition
	}
	if n > len(levels) {
		return decimal.Zero, ErrNotEnoughLevels
	}
	return levels[n-1].Price, nil
}

// avgNM returns the arithmetic mean of prices in the inclusive 1-based range [from; to].
func avgNM(levels []Level, from, to int) (decimal.Decimal, error) {
	if from < 1 || to < from {
		return decimal.Zero, ErrInvalidRange
	}
	if to > len(levels) {
		return decimal.Zero, ErrNotEnoughLevels
	}
	sum := decimal.Zero
	for i := from - 1; i < to; i++ {
		sum = sum.Add(levels[i].Price)
	}
	count := decimal.NewFromInt(int64(to - from + 1))
	return sum.DivRound(count, avgPrecision), nil
}
