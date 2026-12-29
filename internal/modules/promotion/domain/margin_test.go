package domain

import (
	"testing"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/shared/money"

	"github.com/shopspring/decimal"
)

func TestRetainedMargin(t *testing.T) {
	d := decimal.RequireFromString
	for _, tc := range []struct{ cost, retail, sale, regular, want string }{
		{"100", "1000", "500", "1000", "500.00"},
		{"100", "1000", "500", "500", "277.77"},
		{"100", "1000", "500", "280", "180.00"},
		{"100", "1000", "500", "100.01", "100.01"},
		{"100", "1000", "500", "100.02", "100.01"},
		{"105", "1000", "500", "500", "279.32"},
		{"200", "1200", "600", "1500", "720.00"},
		{"1.23", "1.26", "1.24", "1.26", "1.24"},
		{"0", "1000", "500", "500", ""},
		{"100", "100", "99", "100", ""},
		{"100", "1000", "500", "100", ""},
		{"100", "1000", "500", "80", ""},
		{"100", "1000", "100", "800", ""},
		{"100", "1000", "1000", "800", ""},
		{"100", "1000", "500.009", "800", ""},
	} {
		p := Promotion{Type: constants.PromotionTypeMarginPrice, Value: money.Amount{Decimal: d(tc.sale)}}
		got, ok := p.MarginPrice(d(tc.retail), d(tc.cost), d(tc.regular), nil)
		if ok != (tc.want != "") || ok && got.StringFixed(2) != tc.want {
			t.Errorf("%+v got %s, %t", tc, got, ok)
		}
	}
}

func TestMarginModes(t *testing.T) {
	d := decimal.RequireFromString
	for _, tc := range []struct{ kind, value, retail, regular, want string }{
		{constants.PromotionTypeMarginRate, "5", "1000", "1000", "550.00"},
		{constants.PromotionTypeMarginRate, "5", "1000", "500", "300.00"},
		{constants.PromotionTypeMarginRate, "5", "1000", "280", "190.00"},
		{constants.PromotionTypeMarginRate, "5", "1000.01", "500", "300.00"}, // rounding the public price first would yield 299.99
		{constants.PromotionTypeMarginRate, "7.25", "1000", "280.01", "230.50"},
		{constants.PromotionTypeMarginRate, "5", "1000", "100.01", "100.01"},
		{constants.PromotionTypeMarginRate, "5", "100.01", "100.01", ""},
		{constants.PromotionTypeMarginRate, "10", "1000", "500", ""},
		{constants.PromotionTypeMarginRate, "0", "1000", "500", ""},
		{constants.PromotionTypeMarginRate, "5.999", "1000", "500", ""},
		{constants.PromotionTypeMarginFixed, "500", "1000", "1000", "500.00"},
		{constants.PromotionTypeMarginFixed, "500", "1000", "500", "277.77"},
		{constants.PromotionTypeMarginFixed, "500", "1000", "280", "180.00"},
		{constants.PromotionTypeMarginFixed, "500", "1100", "500", "300.00"},
		{constants.PromotionTypeMarginFixed, "500", "1100", "1300", "700.00"},
		{constants.PromotionTypeMarginFixed, "900", "1000", "280", ""},
		{constants.PromotionTypeMarginFixed, "0", "1000", "280", ""},
		{constants.PromotionTypeMarginFixed, "-1", "1000", "280", ""},
		{constants.PromotionTypeMarginFixed, "1000", "1000", "280", ""},
		{constants.PromotionTypeMarginFixed, "100", "1000", "99", ""},
		{constants.PromotionTypeFixed, "50", "1000", "200", ""},
	} {
		p := Promotion{Type: tc.kind, Value: money.Amount{Decimal: d(tc.value)}}
		price, ok := p.MarginPrice(d(tc.retail), d("100"), d(tc.regular), nil)
		if ok != (tc.want != "") || (ok && price.StringFixed(2) != tc.want) {
			t.Errorf("%+v: %s, %v", tc, price, ok)
		}
	}
}

func TestMerchantFeeReserve(t *testing.T) {
	d := decimal.RequireFromString
	p := Promotion{Type: constants.PromotionTypeMarginPrice, Value: money.FromDecimal(d("500")), MerchantFees: []MerchantFee{
		{ChannelID: 1, Rate: d("1.5"), Fixed: d("0.20")}, {ChannelID: 2, Fixed: d("80")},
	}}
	quote := func(channels []uint, regular string) bool {
		_, ok := p.MarginPrice(d("1000"), d("100"), d(regular), channels)
		return ok
	}
	if quote(nil, "280") || !quote([]uint{1}, "280") || quote([]uint{1}, "102") || !quote(nil, "500") {
		t.Fatal("fee reserve or channel whitelist ignored")
	}
}
