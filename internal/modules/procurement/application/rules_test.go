package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dujiao-next/internal/constants"
	"github.com/dujiao-next/internal/modules/procurement/contract"
	"github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

// ── Unit tests for pure functions ──

func TestParseRetryIntervals(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected []time.Duration
	}{
		{
			name:     "empty string returns defaults",
			input:    "",
			expected: []time.Duration{30 * time.Second, 60 * time.Second, 300 * time.Second},
		},
		{
			name:     "valid array",
			input:    "[10,20,30]",
			expected: []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second},
		},
		{
			name:     "with spaces",
			input:    "[ 10 , 20 , 30 ]",
			expected: []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second},
		},
		{
			name:     "invalid entries skipped",
			input:    "[10,abc,30]",
			expected: []time.Duration{10 * time.Second, 30 * time.Second},
		},
		{
			name:     "all invalid returns defaults",
			input:    "[abc,def]",
			expected: []time.Duration{30 * time.Second, 60 * time.Second, 300 * time.Second},
		},
		{
			name:     "negative values skipped",
			input:    "[10,-5,30]",
			expected: []time.Duration{10 * time.Second, 30 * time.Second},
		},
		{
			name:     "zero values skipped",
			input:    "[0,10]",
			expected: []time.Duration{10 * time.Second},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := parseRetryIntervals(tt.input)
			if len(result) != len(tt.expected) {
				t.Fatalf("expected %d intervals, got %d: %v", len(tt.expected), len(result), result)
			}
			for i, d := range result {
				if d != tt.expected[i] {
					t.Errorf("interval[%d]: expected %v, got %v", i, tt.expected[i], d)
				}
			}
		})
	}
}

func TestBuildUpstreamRefundRecords_SortsByCreatedAtAscAndRenumbersID(t *testing.T) {
	records := []jsonmap.JSON{
		{
			"id":         99,
			"type":       "wallet",
			"amount":     "20.00",
			"created_at": "2026-04-12T10:00:00Z",
		},
		{
			"id":         100,
			"type":       "wallet",
			"amount":     "10.00",
			"created_at": "2026-04-12T09:00:00Z",
		},
	}

	got := buildUpstreamRefundRecords(records)
	if len(got) != 2 {
		t.Fatalf("expected 2 records, got %d", len(got))
	}
	if amount, _ := got[0]["amount"].(string); amount != "10.00" {
		t.Fatalf("expected first amount 10.00, got %#v", got[0]["amount"])
	}
	if amount, _ := got[1]["amount"].(string); amount != "20.00" {
		t.Fatalf("expected second amount 20.00, got %#v", got[1]["amount"])
	}
	if id, ok := got[0]["id"].(int); !ok || id != 1 {
		t.Fatalf("expected first id 1, got %#v", got[0]["id"])
	}
	if id, ok := got[1]["id"].(int); !ok || id != 2 {
		t.Fatalf("expected second id 2, got %#v", got[1]["id"])
	}
}

func TestIsRetryableErrorCode(t *testing.T) {
	nonRetryable := []string{
		"insufficient_balance",
		"payment_failed",
		"product_unavailable",
		"sku_unavailable",
		"invalid_request",
		"unauthorized",
		"forbidden",
		"duplicate_order",
		"product_out_of_stock",
	}
	for _, code := range nonRetryable {
		if isRetryableErrorCode(code) {
			t.Errorf("expected %q to be non-retryable", code)
		}
	}

	retryable := []string{
		"server_error",
		"timeout",
		"network_error",
		"unknown_error",
		"",
	}
	for _, code := range retryable {
		if !isRetryableErrorCode(code) {
			t.Errorf("expected %q to be retryable", code)
		}
	}

	// 测试带空格的情况
	if isRetryableErrorCode("  unauthorized  ") {
		t.Error("expected trimmed 'unauthorized' to be non-retryable")
	}
}

func TestIsUpstreamTransitionAllowed(t *testing.T) {
	for _, tc := range []struct {
		current, upstream string
		want              bool
	}{
		{constants.ProcurementStatusAccepted, "delivered", true},
		{constants.ProcurementStatusPartiallyRefunded, "delivered", true},
		{constants.ProcurementStatusFulfilled, "delivered", false},
		{constants.ProcurementStatusRefunded, "delivered", false},
		{constants.ProcurementStatusCanceled, "delivered", false},
		{constants.ProcurementStatusFulfilled, "canceled", false},
		{constants.ProcurementStatusAccepted, "canceled", true},
		{constants.ProcurementStatusAccepted, "partially_refunded", true},
		{constants.ProcurementStatusFulfilled, "refunded", true},
	} {
		if got := isUpstreamTransitionAllowed(tc.current, tc.upstream); got != tc.want {
			t.Errorf("(%s -> %s) = %v, want %v", tc.current, tc.upstream, got, tc.want)
		}
	}
}

type orderSourceLookup struct {
	contract.UpstreamConnection
	detail    *contract.UpstreamOrder
	reference string
}

func (c *orderSourceLookup) Open(uint) (contract.UpstreamConnection, error) { return c, nil }
func (c *orderSourceLookup) GetOrderByReference(_ context.Context, _ uint, number string) (*contract.UpstreamOrder, error) {
	c.reference = number
	return c.detail, nil
}

type orderSourceWriter struct {
	contract.DeliveryRewriter
	calls int
}

func (w *orderSourceWriter) Rewrite(_ *domain.LocalOrder, _ uint, f *contract.Fulfillment) (*contract.Fulfillment, error) {
	w.calls++
	if f.SourceOrderPayload == "" {
		return nil, contract.ErrDeliverySiteMissing
	}
	return f, nil
}

func TestReadSourceOnlyFromMatchingDeliveredOrder(t *testing.T) {
	purchase := &domain.Order{UpstreamOrderID: 71, UpstreamOrderNo: "supplier-71"}
	for _, tc := range []struct {
		name           string
		id             uint
		number, status string
		ok             bool
	}{
		{"same", 71, "supplier-71", "delivered", true},
		{"string reference", 0, "supplier-71", "completed", true},
		{"different number", 71, "supplier-81", "delivered", false},
		{"different id", 81, "supplier-71", "delivered", false},
		{"no identity", 0, "", "delivered", false},
		{"pending", 71, "supplier-71", "pending", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := &contract.Fulfillment{Type: "auto", Payload: "SIMULATED-VOUCHER"}
			rich := "兑换站：wudi.cdk.bar\n卡密：SIMULATED-VOUCHER"
			connection := &orderSourceLookup{detail: &contract.UpstreamOrder{OrderID: tc.id, OrderNo: tc.number, Status: tc.status, Fulfillment: &contract.Fulfillment{Type: "auto", Payload: rich}}}
			writer := &orderSourceWriter{}
			s := &Service{connections: connection, deliveryRewriter: writer}
			got, err := s.rewriteWithOrderSource(&domain.LocalOrder{}, purchase, original)
			if connection.reference != purchase.UpstreamOrderNo || original.SourceOrderPayload != "" {
				t.Fatal("wrong lookup or original receipt overwritten")
			}
			if tc.ok {
				if err != nil || writer.calls != 2 || got.Payload != original.Payload || got.SourceOrderPayload != rich {
					t.Fatal("missing evidence from the saved purchase", err)
				}
			} else if !errors.Is(err, contract.ErrDeliverySiteMissing) || got != nil || writer.calls != 1 {
				t.Fatal("used another order or an unfinished purchase", err)
			}
		})
	}
}
