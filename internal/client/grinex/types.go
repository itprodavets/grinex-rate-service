package grinex

// depthResponse mirrors Grinex /api/v1/spot/depth payload.
//
// Exchanges commonly serialise prices as strings to avoid JSON float rounding —
// we keep them as strings here and parse into decimal.Decimal on the client side.
// `amount` (price * volume) is returned by Grinex but not consumed by us;
// we keep it in the struct for completeness and to make the mapping explicit.
type depthResponse struct {
	Timestamp int64        `json:"timestamp"`
	Asks      []depthLevel `json:"asks"`
	Bids      []depthLevel `json:"bids"`
}

type depthLevel struct {
	Price  string `json:"price"`
	Volume string `json:"volume"`
	Amount string `json:"amount"`
}

// marketInfo mirrors a single entry from /api/v1/markets.
// We consume only `symbol`; the rest (fees, precision) is kept here for
// documentation and future use — e.g. rounding aggregated prices to the
// market's native precision, or exposing fees via the gRPC API.
type marketInfo struct {
	Symbol          string `json:"symbol"`
	Name            string `json:"name"`
	AskUnit         string `json:"ask_unit"`
	BidUnit         string `json:"bid_unit"`
	PricePrecision  int    `json:"price_precision"`
	VolumePrecision int    `json:"volume_precision"`
}
