package promotionhttp

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func TestMarginRequestPrecision(t *testing.T) {
	for _, tc := range []struct {
		kind       string
		value, min float64
		valid      bool
	}{
		{"margin_rate", 5, 0, true}, {"margin_rate", 7.25, 0, true}, {"margin_fixed", 500.01, 0, true},
		{"margin_rate", 10, 0, false}, {"margin_rate", 0, 0, false}, {"margin_rate", 1.001, 0, false},
		{"margin_fixed", 500.001, 0, false}, {"margin_fixed", -20, 0, false}, {"margin_fixed", 1, 5, false},
	} {
		input, err := buildCreatePromotionInputFromRequest(CreatePromotionRequest{Type: tc.kind, Value: tc.value, MinAmount: tc.min})
		if (err == nil) != tc.valid || (tc.valid && !input.Value.Decimal.Equal(decimal.NewFromFloat(tc.value))) {
			t.Errorf("%+v: %#v %v", tc, input, err)
		}
	}
}

func TestBuildCreatePromotionInputFromRequestMapsFieldsAndParsesTimes(t *testing.T) {
	isActive := false
	req := CreatePromotionRequest{
		Name:       "Summer sale",
		Type:       "fixed",
		ScopeRefID: 42,
		Value:      8.765,
		MinAmount:  99.994,
		StartsAt:   "2026-06-01T10:00:00Z",
		EndsAt:     "2026-06-02T10:00:00Z",
		IsActive:   &isActive,
	}

	input, err := buildCreatePromotionInputFromRequest(req)
	if err != nil {
		t.Fatalf("buildCreatePromotionInputFromRequest: %v", err)
	}
	if input.Name != req.Name || input.Type != req.Type || input.ScopeRefID != req.ScopeRefID {
		t.Fatalf("basic fields mismatch: %#v", input)
	}
	if !input.Value.Decimal.Equal(decimal.RequireFromString("8.77")) {
		t.Fatalf("value mismatch: %s", input.Value.String())
	}
	if !input.MinAmount.Decimal.Equal(decimal.RequireFromString("99.99")) {
		t.Fatalf("min_amount mismatch: %s", input.MinAmount.String())
	}
	if input.StartsAt == nil || input.StartsAt.Format(time.RFC3339) != req.StartsAt {
		t.Fatalf("starts_at mismatch: %#v", input.StartsAt)
	}
	if input.EndsAt == nil || input.EndsAt.Format(time.RFC3339) != req.EndsAt {
		t.Fatalf("ends_at mismatch: %#v", input.EndsAt)
	}
	if input.IsActive == nil || *input.IsActive != isActive {
		t.Fatalf("is_active mismatch: %#v", input.IsActive)
	}
}

func TestBuildUpdatePromotionInputFromRequestMapsFieldsAndParsesTimes(t *testing.T) {
	isActive := true
	req := CreatePromotionRequest{
		Name:       "Member deal",
		Type:       "special_price",
		ScopeRefID: 7,
		Value:      39.9,
		MinAmount:  0,
		StartsAt:   "2026-07-01T10:00:00Z",
		EndsAt:     "2026-07-02T10:00:00Z",
		IsActive:   &isActive,
	}

	input, err := buildUpdatePromotionInputFromRequest(req)
	if err != nil {
		t.Fatalf("buildUpdatePromotionInputFromRequest: %v", err)
	}
	if input.Name != req.Name || input.Type != req.Type || input.ScopeRefID != req.ScopeRefID {
		t.Fatalf("basic fields mismatch: %#v", input)
	}
	if !input.Value.Decimal.Equal(decimal.RequireFromString("39.90")) {
		t.Fatalf("value mismatch: %s", input.Value.String())
	}
	if input.StartsAt == nil || input.StartsAt.Format(time.RFC3339) != req.StartsAt {
		t.Fatalf("starts_at mismatch: %#v", input.StartsAt)
	}
	if input.EndsAt == nil || input.EndsAt.Format(time.RFC3339) != req.EndsAt {
		t.Fatalf("ends_at mismatch: %#v", input.EndsAt)
	}
	if input.IsActive == nil || *input.IsActive != isActive {
		t.Fatalf("is_active mismatch: %#v", input.IsActive)
	}
}

func TestBuildCreatePromotionInputFromRequestRejectsInvalidTime(t *testing.T) {
	_, err := buildCreatePromotionInputFromRequest(CreatePromotionRequest{
		Name:     "Summer sale",
		Type:     "fixed",
		Value:    10,
		StartsAt: "not-a-time",
	})
	if err == nil {
		t.Fatalf("expected invalid time error")
	}
}
