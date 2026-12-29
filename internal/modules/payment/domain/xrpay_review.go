package domain

// XRPayReview is a quote only. It is never a payment, reservation or cashier URL.
type XRPayReview struct {
	OrderNo    string `json:"order_no"`
	ChannelID  uint   `json:"channel_id"`
	UseBalance bool   `json:"use_balance"`
	Amount     string `json:"amount"`
	BaseAmount string `json:"base_amount,omitempty"`
	FeeRate    string `json:"fee_rate,omitempty"`
	FeeAmount  string `json:"fee_amount,omitempty"`
	Token      string `json:"token"`
}
