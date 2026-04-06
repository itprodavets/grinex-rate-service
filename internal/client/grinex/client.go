// Package grinex is a thin HTTP client for the Grinex exchange public API.
package grinex

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/go-resty/resty/v2"
	"github.com/shopspring/decimal"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/itprodavets/grinex-rate-service/internal/domain"
)

type Client struct {
	http    *resty.Client
	baseURL string
}

type Options struct {
	BaseURL    string
	Timeout    time.Duration
	RetryCount int
	RetryWait  time.Duration
}

func New(opts Options) *Client {
	if opts.RetryCount == 0 {
		opts.RetryCount = 2
	}
	if opts.RetryWait == 0 {
		opts.RetryWait = 200 * time.Millisecond
	}
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Second
	}

	httpClient := &http.Client{
		Transport: otelhttp.NewTransport(http.DefaultTransport),
		Timeout:   opts.Timeout,
	}

	r := resty.NewWithClient(httpClient).
		SetBaseURL(opts.BaseURL).
		SetRetryCount(opts.RetryCount).
		SetRetryWaitTime(opts.RetryWait).
		SetHeader("Accept", "application/json").
		SetHeader("User-Agent", "grinex-rate-service/1.0")

	// Retry only on transient failures.
	r.AddRetryCondition(func(resp *resty.Response, err error) bool {
		if err != nil {
			return true
		}
		return resp.StatusCode() >= http.StatusInternalServerError
	})

	return &Client{http: r, baseURL: opts.BaseURL}
}

// FetchDepth retrieves the current order book for market.
// Sorts asks ascending, bids descending on our side — don't trust exchange ordering.
func (c *Client) FetchDepth(ctx context.Context, market string) (domain.Snapshot, error) {
	var payload depthResponse
	resp, err := c.http.R().
		SetContext(ctx).
		SetQueryParam("symbol", market).
		SetResult(&payload).
		Get("/api/v1/spot/depth")
	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("grinex depth request: %w", err)
	}
	if resp.IsError() {
		return domain.Snapshot{}, fmt.Errorf("grinex depth: status %d body %s", resp.StatusCode(), string(resp.Body()))
	}

	asks, err := parseLevels(payload.Asks)
	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("parse asks: %w", err)
	}
	bids, err := parseLevels(payload.Bids)
	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("parse bids: %w", err)
	}

	sort.Slice(asks, func(i, j int) bool { return asks[i].Price.LessThan(asks[j].Price) })
	sort.Slice(bids, func(i, j int) bool { return bids[i].Price.GreaterThan(bids[j].Price) })

	var sourceTS time.Time
	if payload.Timestamp > 0 {
		sourceTS = time.Unix(payload.Timestamp, 0).UTC()
	}

	return domain.Snapshot{
		Market:    market,
		FetchedAt: time.Now().UTC(),
		SourceTS:  sourceTS,
		Asks:      asks,
		Bids:      bids,
	}, nil
}

// ListMarkets returns symbols supported by Grinex.
// Used on startup to validate the configured market.
func (c *Client) ListMarkets(ctx context.Context) ([]string, error) {
	var payload []marketInfo
	resp, err := c.http.R().
		SetContext(ctx).
		SetResult(&payload).
		Get("/api/v1/markets")
	if err != nil {
		return nil, fmt.Errorf("grinex markets request: %w", err)
	}
	if resp.IsError() {
		return nil, fmt.Errorf("grinex markets: status %d body %s", resp.StatusCode(), string(resp.Body()))
	}
	out := make([]string, 0, len(payload))
	for _, m := range payload {
		out = append(out, m.Symbol)
	}
	return out, nil
}

func parseLevels(raw []depthLevel) ([]domain.Level, error) {
	out := make([]domain.Level, 0, len(raw))
	for i, l := range raw {
		price, err := decimal.NewFromString(l.Price)
		if err != nil {
			return nil, fmt.Errorf("level %d: parse price %q: %w", i, l.Price, err)
		}
		volume, err := decimal.NewFromString(l.Volume)
		if err != nil {
			return nil, fmt.Errorf("level %d: parse volume %q: %w", i, l.Volume, err)
		}
		out = append(out, domain.Level{Price: price, Volume: volume})
	}
	return out, nil
}
