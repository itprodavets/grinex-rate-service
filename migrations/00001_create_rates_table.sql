-- +goose Up
-- +goose StatementBegin
CREATE TABLE rates (
    id          BIGSERIAL PRIMARY KEY,
    market      TEXT           NOT NULL,
    fetched_at  TIMESTAMPTZ    NOT NULL,
    source_ts   TIMESTAMPTZ    NOT NULL,
    ask_top1    NUMERIC(32, 8) NOT NULL,
    bid_top1    NUMERIC(32, 8) NOT NULL,
    raw_asks    JSONB          NOT NULL,
    raw_bids    JSONB          NOT NULL,
    aggregates  JSONB          NOT NULL
);

-- Primary access pattern: "give me the latest snapshot for a market".
CREATE INDEX idx_rates_market_fetched_at ON rates (market, fetched_at DESC);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS rates;
-- +goose StatementEnd
