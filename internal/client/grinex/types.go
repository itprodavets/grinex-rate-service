package grinex

// depthResponse mirrors Grinex /api/v1/spot/depth payload.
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
type marketInfo struct {
	Symbol          string `json:"symbol"`
	Name            string `json:"name"`
	AskUnit         string `json:"ask_unit"`
	BidUnit         string `json:"bid_unit"`
	PricePrecision  int    `json:"price_precision"`
	VolumePrecision int    `json:"volume_precision"`
}
