package application

import (
	fulfillmentcontract "github.com/dujiao-next/internal/modules/fulfillment/contract"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"testing"
	"time"
)

type noticeOrders struct {
	ordercontract.Store
	parent *orderdomain.Order
}

func (s noticeOrders) GetByID(id uint) (*orderdomain.Order, error) {
	if id == s.parent.ID {
		return s.parent, nil
	}
	return &s.parent.Children[0], nil
}
func (s noticeOrders) GetByIDForUpdate(id uint) (*orderdomain.Order, error) { return s.GetByID(id) }
func (s noticeOrders) UpdateStatus(id uint, status string, _ map[string]any) error {
	o, _ := s.GetByID(id)
	o.Status = status
	return nil
}
func (s noticeOrders) UpdateFields(id uint, m map[string]any) error {
	return s.UpdateStatus(id, m["status"].(string), nil)
}
func (s noticeOrders) WithinTransaction(f func(ordercontract.Transaction) error) error {
	return f(noticeTx{store: s})
}

type noticeTx struct {
	ordercontract.Transaction
	store noticeOrders
}

func (s noticeTx) Orders() ordercontract.Store             { return s.store }
func (s noticeTx) Fulfillments() fulfillmentcontract.Store { return noticeFulfillments{store: s.store} }

type noticeFulfillments struct {
	fulfillmentcontract.Store
	store noticeOrders
}

func (s noticeFulfillments) Create(f *fulfillmentdomain.Fulfillment) error {
	o, _ := s.store.GetByID(f.OrderID)
	o.Fulfillment = f
	return nil
}
func (s noticeFulfillments) FindByOrderIDForUpdate(id uint) (*fulfillmentdomain.Fulfillment, bool, error) {
	o, _ := s.store.GetByID(id)
	return o.Fulfillment, o.Fulfillment != nil, nil
}

type noticeQueue struct {
	ordercontract.Queue
	count  int
	id     uint
	status string
}

func (q *noticeQueue) EnqueueStatusEmail(id uint, status string) error {
	q.id = id
	q.status = status
	q.count++
	return nil
}
func TestDeliveryNoticeManualCommitOnce(t *testing.T) {
	now := time.Now()
	parent := &orderdomain.Order{ID: 1, Status: "paid"}
	parent.Children = []orderdomain.Order{{ID: 2, Status: "pending_payment", ParentID: &parent.ID, Items: []orderdomain.OrderItem{{FulfillmentType: "manual", SKUSnapshotJSON: jsonmap.JSON{orderdomain.DeliveryNoticeFlag: true}}}}}
	q := &noticeQueue{}
	s := &Service{orderStore: noticeOrders{parent: parent}, orderQueue: q}
	in := CreateManualInput{OrderID: 2, AdminID: 9, DeliveryData: jsonmap.JSON{"note": "demo-delivery"}}
	if _, err := s.CreateManual(in); err == nil {
		t.Fatal("unpaid")
	}
	child := &parent.Children[0]
	child.Status = "fulfilling"
	child.PaidAt = &now
	empty := in
	empty.DeliveryData = jsonmap.JSON{"entries": []interface{}{map[string]interface{}{"key": "key-only"}}}
	if _, err := s.CreateManual(empty); err == nil {
		t.Fatal("empty delivery")
	}
	if q.count != 0 {
		t.Fatal("premature notice")
	}
	f, err := s.CreateManual(in)
	if err != nil || f == nil || f.Payload != "demo-delivery" || f.Status != "delivered" || child.Status != "completed" || parent.Status != "completed" {
		t.Fatalf("fulfillment: %v %s %s", err, child.Status, parent.Status)
	}
	if _, err = s.CreateManual(in); err == nil {
		t.Fatal("duplicate delivery")
	}
	if q.count != 1 || q.id != child.ID || q.status != "delivered" {
		t.Fatalf("notice %+v", q)
	}
}
