package epay

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// Only the merchant console and its two documented API endpoints may
// receive a signed request or the order lookup credential.
func (c *Config) xrpayBase() string {
	u, err := url.Parse(strings.TrimSpace(c.GatewayURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	switch host {
	case "xrpay.xymzf.cn", "xrapi1.xymzf.cn", "xrapi2.xymzf.cn":
		return "https://" + host + "/xpay/epay"
	}
	return ""
}

var (
	xrpayMoney = regexp.MustCompile(`^[0-9]{1,18}(\.[0-9]{1,2})?$`)
	xrpayID    = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
)

// IsXRPay also recognizes misconfigured URLs on this host so they cannot
// silently fall back to the generic Epay notification-only flow.
func (c *Config) IsXRPay() bool {
	return c.xrpayBase() != ""
}

func (c *Config) validateXRPay() error {
	if !c.IsXRPay() {
		if c.XRPayChannelID != "" || c.XRPayTradeDedup {
			return ErrConfigInvalid
		}
		return nil
	}
	if strings.TrimRight(strings.TrimSpace(c.GatewayURL), "/") != c.xrpayBase() ||
		c.EpayVersion != VersionV1 || c.SignType != epaySignTypeMD5 ||
		strings.TrimPrefix(c.APIPath, "/") != "mapi.php" ||
		!xrpayID.MatchString(c.MerchantID) ||
		(c.XRPayChannelID != "" && !xrpayID.MatchString(c.XRPayChannelID.String())) {
		return ErrConfigInvalid
	}
	return nil
}

// ParseXRPayAmount rejects sub-cent differences before any money rounding.
func ParseXRPayAmount(raw string) (decimal.Decimal, error) {
	if xrpayMoney.MatchString(raw) {
		if d, err := decimal.NewFromString(raw); err == nil && d.IsPositive() {
			return d, nil
		}
	}
	return decimal.Zero, ErrResponseInvalid
}

type XRPayOrder struct {
	Code    json.Number `json:"code"`
	Status  json.Number `json:"status"`
	PID     json.Number `json:"pid"`
	TradeNo string      `json:"trade_no"`
	OrderNo string      `json:"out_trade_no"`
	Receipt string      `json:"api_trade_no"`
	Type    string      `json:"type"`
	Money   json.Number `json:"money"`
}

// XRPay's order API requires the merchant key in the URL. Pin the origin,
// refuse redirects, and never propagate a URL, raw reply or transport error.
func QueryXRPayOrder(ctx context.Context, cfg *Config, orderNo string) (*XRPayOrder, error) {
	if cfg == nil || !cfg.IsXRPay() || ValidateConfig(cfg) != nil || strings.TrimSpace(orderNo) == "" {
		return nil, ErrConfigInvalid
	}
	params := url.Values{"act": {"order"}, "pid": {cfg.MerchantID}, "key": {cfg.MerchantKey}, "out_trade_no": {orderNo}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.xrpayBase()+"/api.php?"+params.Encode(), nil)
	if err != nil {
		return nil, ErrRequestFailed
	}
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, ErrRequestFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrRequestFailed
	}
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var order XRPayOrder
	if err != nil || len(body) > limit || json.Unmarshal(body, &order) != nil ||
		order.Code != "1" || order.PID.String() != cfg.MerchantID || order.Type != "alipay" ||
		order.OrderNo != orderNo || strings.TrimSpace(order.TradeNo) == "" ||
		(order.Status != "1" && order.Status != "0") {
		return nil, ErrResponseInvalid
	}
	order.Receipt = strings.TrimSpace(order.Receipt)
	// The classic API omits the underlying Alipay receipt. Explicit opt-in
	// deduplicates the verified platform trade, even if a receipt appears later.
	if cfg.XRPayTradeDedup && order.Status == "1" {
		if order.TradeNo == "0" || len(order.TradeNo) > 96 || strings.TrimSpace(order.TradeNo) != order.TradeNo {
			return nil, ErrResponseInvalid
		}
		order.Receipt = "xrpay.trade_no:" + order.TradeNo
	}
	if order.Status == "1" && (order.Receipt == "" || order.Receipt == "0" || len(order.Receipt) > 128) {
		return nil, ErrResponseInvalid
	}
	return &order, nil
}
