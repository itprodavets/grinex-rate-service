package domain

import (
	"errors"
	"testing"

	"github.com/shopspring/decimal"
)

func levels(prices ...string) []Level {
	out := make([]Level, 0, len(prices))
	for _, p := range prices {
		out = append(out, Level{
			Price:  decimal.RequireFromString(p),
			Volume: decimal.NewFromInt(1),
		})
	}
	return out
}

func snapshot(asks, bids []Level) Snapshot {
	return Snapshot{Market: "usdta7a5", Asks: asks, Bids: bids}
}

func TestAggregation_Validate(t *testing.T) {
	cases := []struct {
		name string
		agg  Aggregation
		err  error
	}{
		{"topN ok", Aggregation{Kind: AggregationTopN, N: 1}, nil},
		{"topN zero", Aggregation{Kind: AggregationTopN, N: 0}, ErrInvalidPosition},
		{"avg ok", Aggregation{Kind: AggregationAvgNM, N: 1, M: 3}, nil},
		{"avg zero from", Aggregation{Kind: AggregationAvgNM, N: 0, M: 3}, ErrInvalidRange},
		{"avg reversed", Aggregation{Kind: AggregationAvgNM, N: 5, M: 3}, ErrInvalidRange},
		{"unknown", Aggregation{Kind: 0, N: 1}, ErrUnknownAggregate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.agg.Validate()
			if !errors.Is(got, tc.err) {
				t.Fatalf("got %v, want %v", got, tc.err)
			}
		})
	}
}

func TestAggregation_Apply_TopN(t *testing.T) {
	// asks ascending (lowest ask first), bids descending (highest bid first)
	snap := snapshot(
		levels("100.1", "100.2", "100.3", "100.4"),
		levels("99.9", "99.8", "99.7", "99.6"),
	)

	cases := []struct {
		name    string
		n       uint32
		wantAsk string
		wantBid string
		wantErr error
	}{
		{"top1", 1, "100.1", "99.9", nil},
		{"top3", 3, "100.3", "99.7", nil},
		{"topLast", 4, "100.4", "99.6", nil},
		{"tooFar", 5, "", "", ErrNotEnoughLevels},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agg := Aggregation{Kind: AggregationTopN, N: tc.n}
			res, err := agg.Apply(snap)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if res.Ask.String() != tc.wantAsk {
				t.Errorf("ask = %s, want %s", res.Ask, tc.wantAsk)
			}
			if res.Bid.String() != tc.wantBid {
				t.Errorf("bid = %s, want %s", res.Bid, tc.wantBid)
			}
		})
	}
}

func TestAggregation_Apply_AvgNM(t *testing.T) {
	snap := snapshot(
		levels("100", "101", "102", "103", "104"),
		levels("99", "98", "97", "96", "95"),
	)

	cases := []struct {
		name    string
		from    uint32
		to      uint32
		wantAsk string
		wantBid string
		wantErr error
	}{
		// (100+101+102)/3 = 101, (99+98+97)/3 = 98
		{"avg1_3", 1, 3, "101", "98", nil},
		// single-element range == the element itself
		{"avg2_2", 2, 2, "101", "98", nil},
		// full range (100..104)/5 = 102, (99..95)/5 = 97
		{"avg1_5", 1, 5, "102", "97", nil},
		{"outOfRange", 1, 6, "", "", ErrNotEnoughLevels},
		{"reversed", 4, 2, "", "", ErrInvalidRange},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agg := Aggregation{Kind: AggregationAvgNM, N: tc.from, M: tc.to}
			res, err := agg.Apply(snap)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.wantErr != nil {
				return
			}
			if !res.Ask.Equal(decimal.RequireFromString(tc.wantAsk)) {
				t.Errorf("ask = %s, want %s", res.Ask, tc.wantAsk)
			}
			if !res.Bid.Equal(decimal.RequireFromString(tc.wantBid)) {
				t.Errorf("bid = %s, want %s", res.Bid, tc.wantBid)
			}
		})
	}
}

func TestAggregation_Apply_EmptySnapshot(t *testing.T) {
	snap := snapshot(nil, nil)
	agg := Aggregation{Kind: AggregationTopN, N: 1}
	if _, err := agg.Apply(snap); !errors.Is(err, ErrEmptySnapshot) {
		t.Fatalf("err = %v, want ErrEmptySnapshot", err)
	}
}

func TestAggregation_Apply_AvgPrecision(t *testing.T) {
	// 1/3 with 8-digit precision -> 0.33333333
	snap := snapshot(levels("1", "0", "0"), levels("1", "0", "0"))
	agg := Aggregation{Kind: AggregationAvgNM, N: 1, M: 3}
	res, err := agg.Apply(snap)
	if err != nil {
		t.Fatal(err)
	}
	want := decimal.RequireFromString("0.33333333")
	if !res.Ask.Equal(want) {
		t.Errorf("ask = %s, want %s", res.Ask, want)
	}
}
