package grinex

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const sampleResponse = `{
  "timestamp": 1775373825,
  "asks": [
    {"price": "80.95", "volume": "100", "amount": "8095.0"},
    {"price": "80.88", "volume": "50",  "amount": "4044.0"},
    {"price": "81.00", "volume": "10",  "amount": "810.0"}
  ],
  "bids": [
    {"price": "80.70", "volume": "12",  "amount": "968.4"},
    {"price": "80.85", "volume": "30",  "amount": "2425.5"},
    {"price": "80.60", "volume": "5",   "amount": "403.0"}
  ]
}`

func TestClient_FetchDepth_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Path; got != "/api/v1/spot/depth" {
			t.Errorf("path = %s", got)
		}
		if got := r.URL.Query().Get("symbol"); got != "usdta7a5" {
			t.Errorf("symbol = %s", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(sampleResponse))
	}))
	defer server.Close()

	c := New(Options{BaseURL: server.URL, Timeout: 2 * time.Second})
	snap, err := c.FetchDepth(context.Background(), "usdta7a5")
	if err != nil {
		t.Fatalf("FetchDepth: %v", err)
	}

	if len(snap.Asks) != 3 || len(snap.Bids) != 3 {
		t.Fatalf("levels: asks=%d bids=%d", len(snap.Asks), len(snap.Bids))
	}
	// Asks must be sorted ascending.
	if snap.Asks[0].Price.String() != "80.88" {
		t.Errorf("best ask = %s, want 80.88", snap.Asks[0].Price)
	}
	if snap.Asks[2].Price.String() != "81" {
		t.Errorf("worst ask = %s, want 81", snap.Asks[2].Price)
	}
	// Bids must be sorted descending.
	if snap.Bids[0].Price.String() != "80.85" {
		t.Errorf("best bid = %s, want 80.85", snap.Bids[0].Price)
	}
	if snap.Bids[2].Price.String() != "80.6" {
		t.Errorf("worst bid = %s, want 80.6", snap.Bids[2].Price)
	}
	if snap.SourceTS.Unix() != 1775373825 {
		t.Errorf("source ts = %v", snap.SourceTS)
	}
	if snap.FetchedAt.IsZero() {
		t.Error("fetched_at must be set")
	}
}

func TestClient_FetchDepth_ServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer server.Close()

	c := New(Options{BaseURL: server.URL, Timeout: 200 * time.Millisecond, RetryCount: 0})
	_, err := c.FetchDepth(context.Background(), "usdta7a5")
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestClient_FetchDepth_BadPayload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"asks":[{"price":"bad","volume":"1","amount":"1"}],"bids":[]}`))
	}))
	defer server.Close()

	c := New(Options{BaseURL: server.URL, Timeout: 200 * time.Millisecond, RetryCount: 0})
	_, err := c.FetchDepth(context.Background(), "usdta7a5")
	if err == nil {
		t.Fatal("expected parse error")
	}
}

func TestClient_FetchDepth_ContextCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(500 * time.Millisecond)
		_, _ = w.Write([]byte(sampleResponse))
	}))
	defer server.Close()

	c := New(Options{BaseURL: server.URL, Timeout: time.Second, RetryCount: 0})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.FetchDepth(ctx, "usdta7a5"); err == nil {
		t.Fatal("expected timeout error")
	}
}
