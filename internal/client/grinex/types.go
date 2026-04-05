package grinex

// depthResponse mirrors Grinex /api/v1/spot/depth payload.
//
// Exchanges commonly serialise prices as strings to avoid JSON float rounding —
// we keep them as strings here and parse into decimal.Decimal on the client side.
// `amount` (price * volume) is returned by Grinex but not consumed by us;
// we keep it in the struct for completeness and to make the mapping explicit.
type depthResponse struct {
	Timestamp int64         `json:"timestamp"`
	Asks      []depthLevel  `json:"asks"`
	Bids      []depthLevel  `json:"bids"`
}

type depthLevel struct {
	Price  string `json:"price"`
	Volume string `json:"volume"`
	Amount string `json:"amount"`
}
