package consumer

import (
	"testing"

	"github.com/dujiao-next/internal/app/container"
	od "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/queue"
	"github.com/dujiao-next/internal/shared/jsonmap"
)

func TestMemberDeliveryLegacyNotice(t *testing.T) {
	o := &od.Order{ID: 23, UserID: 9, Status: "completed", Items: []od.OrderItem{{FulfillmentType: "manual", SKUSnapshotJSON: jsonmap.JSON{od.DeliveryNoticeFlag: true}}}}
	c := &Consumer{Container: &container.Container{MemberDeliveryMail: true}, orderReader: receiptReader{o}}
	task, err := queue.NewOrderStatusEmailTask(queue.OrderStatusEmailPayload{OrderID: o.ID, Status: "delivered"})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.handleOrderStatusEmail(t.Context(), task); err != nil {
		t.Fatal("legacy notice not suppressed", err)
	}
	o.UserID = 0
	if err = c.handleOrderStatusEmail(t.Context(), task); err == nil {
		t.Fatal("should still request guest sender")
	}
	o.UserID = 9
	c.MemberDeliveryMail = false
	if err = c.handleOrderStatusEmail(t.Context(), task); err == nil {
		t.Fatal("old deployment sender should still run")
	}
}
