package consumer

import (
	"errors"
	"strings"
	"testing"
	"time"

	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

type receiptReader struct{ parent *orderdomain.Order }

func (r receiptReader) GetByID(id uint) (*orderdomain.Order, error) {
	if id != r.parent.ID {
		return nil, errors.New("unexpected id")
	}
	return r.parent, nil
}
func TestDeliveryNoticePrivateMessage(t *testing.T) {
	now := time.Now()
	admin := uint(5)
	pid := uint(20)
	item := orderdomain.OrderItem{FulfillmentType: "manual", SKUSnapshotJSON: jsonmap.JSON{orderdomain.DeliveryNoticeFlag: true}, ManualFormSubmissionJSON: jsonmap.JSON{orderdomain.DeliveryNoticeEmail: "snapshot@example.org"}}
	order := &orderdomain.Order{ID: 21, ParentID: &pid, OrderNo: "CHILD-21", Status: "delivered", Items: []orderdomain.OrderItem{item}, Fulfillment: &fulfillmentdomain.Fulfillment{DeliveredBy: &admin, DeliveredAt: &now, Status: "delivered", Type: "manual", Payload: "DO_NOT_MAIL"}}
	parent := &orderdomain.Order{ID: pid, OrderNo: "CUSTOMER-20", GuestEmail: "snapshot@example.org", Status: "partially_delivered"}
	reader := receiptReader{parent}
	count := 0
	send := func(to, subject, body string) error {
		count++
		want := "/guest/orders"
		if order.UserID != 0 {
			want = "/me/orders"
		}
		if to != "snapshot@example.org" || !strings.Contains(body, want) || !strings.Contains(subject, "已发货") || !strings.Contains(body, parent.OrderNo) || strings.Contains(body, order.OrderNo) || strings.Contains(body+subject, "DO_NOT_MAIL") {
			t.Fatal("wrong recipient, link, order or private content")
		}
		return nil
	}
	if err := sendDeliveryNotice(order, reader, send); err != nil {
		t.Fatal(err)
	}
	order.UserID = 17
	parent.UserID = 17
	parent.GuestEmail = ""
	if err := sendDeliveryNotice(order, reader, send); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatal(count)
	}
	if err := sendDeliveryNotice(order, reader, func(string, string, string) error { return errors.New("secret") }); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("SMTP retry/PII protection")
	}
	parent.Children = []orderdomain.Order{*order, {OrderNo: "other", Fulfillment: &fulfillmentdomain.Fulfillment{Payload: "OTHER"}}}
	if result := buildOrderFulfillmentEmailPayload(parent); strings.Contains(result, "DO_NOT_MAIL") || !strings.Contains(result, "OTHER") {
		t.Fatalf("mixed orders were unsafe")
	}
	if buildOrderFulfillmentEmailPayload(order) != "" {
		t.Fatal("standalone leaked data")
	}
	for _, s := range []string{"paid", "pending_payment", "canceled", "refunded", "partially_refunded", "fulfilling"} {
		order.Status = s
		if err := sendDeliveryNotice(order, reader, send); err != nil {
			t.Fatal(err)
		}
	}
	order.Status = "delivered"
	parent.Status = "refunded"
	_ = sendDeliveryNotice(order, reader, send)
	parent.Status = "delivered"
	order.Fulfillment = nil
	_ = sendDeliveryNotice(order, reader, send)
	if count != 2 {
		t.Fatal("unexpected additional mail")
	}
}
