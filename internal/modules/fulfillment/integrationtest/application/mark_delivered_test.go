package application_test

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/config"
	card "github.com/dujiao-next/internal/modules/cardsecret/domain"
	app "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillment "github.com/dujiao-next/internal/modules/fulfillment/domain"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	order "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	"github.com/dujiao-next/internal/modules/order/transport/presenter"
	purchase "github.com/dujiao-next/internal/modules/procurement/application"
	"github.com/dujiao-next/internal/modules/procurement/contract"
	proc "github.com/dujiao-next/internal/modules/procurement/domain"
	procstore "github.com/dujiao-next/internal/modules/procurement/infrastructure/gormstore"
	"github.com/dujiao-next/internal/modules/procurement/infrastructure/orderreader"
	site "github.com/dujiao-next/internal/modules/siteconnection/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"gorm.io/gorm"
)

type handoffFixture struct {
	db      *gorm.DB
	service *app.Service
	orders  *orderstore.Store
	input   app.MarkDeliveredInput
}

func handoff(t *testing.T, route, status string) handoffFixture {
	t.Helper()
	db := setupFulfillmentServiceTestDB(t)
	sql, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { sql.Close() })
	if err := db.AutoMigrate(&proc.Order{}, &site.Connection{}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	parent := order.Order{OrderNo: "EXAMPLE", Status: "fulfilling", PaidAt: &now, Currency: "CNY"}
	if err := db.Create(&parent).Error; err != nil {
		t.Fatal(err)
	}
	child := order.Order{OrderNo: "EXAMPLE-01", ParentID: &parent.ID, Status: "fulfilling", PaidAt: &now, Currency: "CNY"}
	if err := db.Create(&child).Error; err != nil {
		t.Fatal(err)
	}
	item := order.OrderItem{OrderID: child.ID, ProductID: 5, SKUID: 5, Quantity: 1, FulfillmentType: route, TitleJSON: jsonmap.JSON{"zh-CN": "测试商品"}}
	if err := db.Create(&item).Error; err != nil {
		t.Fatal(err)
	}
	if status != "" {
		row := proc.Order{LocalOrderID: child.ID, LocalOrderNo: child.OrderNo, Status: status, Currency: "CNY",
			UpstreamOrderNo: "000123", UpstreamPayload: "SUPPLIER-PRIVATE", ErrorCode: "paiplus_binding_pending", NextRetryAt: &now}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	store := orderstore.New(db, "test-guest-credential-secret-with-32-bytes")
	return handoffFixture{db: db, orders: store, service: app.New(app.Options{OrderStore: store}),
		input: app.MarkDeliveredInput{AdminID: 8, OrderID: child.ID, OrderNo: child.OrderNo, ParentID: parent.ID,
			ExpectedStatus: child.Status, Payload: "  BUYER-DATA  ", Remark: "  ADMIN-ONLY  ", Confirmed: true}}
}

func (f handoffFixture) check(t *testing.T, parent, child, supplier string) *order.Order {
	t.Helper()
	o, err := f.orders.GetByID(f.input.OrderID)
	if err != nil || o == nil || o.Status != child || (o.Fulfillment != nil) != (child == "delivered") {
		t.Fatalf("child status or fulfillment: %v, expected %s", err, child)
	}
	p, err := f.orders.GetByID(f.input.ParentID)
	if err != nil || p.Status != parent || p.Fulfillment != nil {
		t.Fatalf("parent status or fulfillment: %v, expected %s", err, parent)
	}
	if supplier != "" {
		var row proc.Order
		if err := f.db.Where("local_order_id=?", o.ID).First(&row).Error; err != nil || row.Status != supplier ||
			row.UpstreamOrderNo != "000123" || row.UpstreamPayload != "SUPPLIER-PRIVATE" || (row.NextRetryAt == nil) != (supplier == "manual_delivered") {
			t.Fatalf("purchase or receipt changed: %v, status %s", err, row.Status)
		}
	}
	return o
}

func TestManualDeliveryStopsQueuedAndLateWork(t *testing.T) {
	for _, previous := range []string{"pending", "failed", "rejected", "accepted", "canceled"} {
		t.Run(previous, func(t *testing.T) {
			f := handoff(t, "upstream", previous)
			if err := f.service.MarkDelivered(f.input); err != nil {
				t.Fatal(err)
			}
			if err := f.service.MarkDelivered(f.input); err == nil {
				t.Fatal("duplicate handoff")
			}
			repo := procstore.New(f.db)
			reader := orderreader.New(f.orders)
			life := repo.NewLifecycle(nil, nil, config.EmailConfig{})
			svc := purchase.NewService(purchase.Options{Repository: repo, Orders: reader, OrderLifecycle: life})
			row, err := repo.GetByLocalOrderID(f.input.OrderID)
			if err != nil || row == nil {
				t.Fatal(err)
			}
			if ok, err := repo.ClaimSubmission(row.ID); ok || err != nil {
				t.Fatal("late purchase", err)
			}
			if err := svc.SubmitToUpstream(row.ID); err != nil {
				t.Fatal(err)
			}
			if err := svc.PollUpstreamStatus(row.ID); err != nil {
				t.Fatal(err)
			}
			if err := svc.RetryManual(row.ID); !errors.Is(err, contract.ErrStatusInvalid) {
				t.Fatal(err)
			}
			for _, state := range []string{"canceled", "delivered", "fulfilled"} {
				if err := svc.HandleUpstreamCallback(row.ID, state, &contract.Fulfillment{Payload: "LATE"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := life.CreateUpstreamFulfillment(f.input.OrderID, &contract.Fulfillment{Payload: "LATE"}, time.Now()); !errors.Is(err, contract.ErrAlreadyDeliveredManually) {
				t.Fatal(err)
			}
			for _, state := range []string{"paid", "fulfilling"} {
				if err := reader.UpdateStatus(f.input.OrderID, state, nil); err != nil {
					t.Fatal(err)
				}
			}
			o := f.check(t, "delivered", "delivered", "manual_delivered")
			d := o.Fulfillment
			if d.ManualMark == nil || d.ManualMark.Remark != "ADMIN-ONLY" || d.ManualMark.ProcurementStatus != previous ||
				d.ManualMark.ProcurementID != row.ID || d.DeliveredBy == nil || *d.DeliveredBy != 8 || d.DeliveredAt == nil ||
				d.Payload != "BUYER-DATA" || d.Status != "delivered" || d.Type != "manual" {
				t.Fatal("incomplete delivery or audit")
			}
			for _, v := range []any{o, presenter.AdminOrderMetadata(*o), presenter.NewOrderDetail(o), presenter.NewOrderDelivery(o)} {
				encoded, err := json.Marshal(v)
				if err != nil || strings.Contains(string(encoded), "ADMIN-ONLY") || strings.Contains(string(encoded), "SUPPLIER-PRIVATE") {
					t.Fatal("private data exposed", err)
				}
			}
			if d := presenter.NewOrderDelivery(o); d == nil || d.Fulfillment.Payload != "BUYER-DATA" {
				t.Fatal("buyer missing payload")
			}
		})
	}
}

func TestManualDeliveryGuards(t *testing.T) {
	for _, status := range []string{"submitting", "manual_review", "submitted", "refunded", "partially_refunded", "completed", "fulfilled"} {
		t.Run(status, func(t *testing.T) {
			f := handoff(t, "upstream", status)
			if err := f.service.MarkDelivered(f.input); !errors.Is(err, app.ErrManualDeliveryBlocked) {
				t.Fatalf("unsafe purchase: %v", err)
			}
			f.check(t, "fulfilling", "fulfilling", status)
		})
	}
	f := handoff(t, "upstream", "failed")
	for name, change := range map[string]func(*app.MarkDeliveredInput){
		"no operator":     func(i *app.MarkDeliveredInput) { i.AdminID = 0 },
		"no confirmation": func(i *app.MarkDeliveredInput) { i.Confirmed = false },
		"empty remark":    func(i *app.MarkDeliveredInput) { i.Remark = "   " },
		"large remark":    func(i *app.MarkDeliveredInput) { i.Remark = strings.Repeat("文", 501) },
		"stale":           func(i *app.MarkDeliveredInput) { i.ExpectedStatus = "paid" },
		"wrong number":    func(i *app.MarkDeliveredInput) { i.OrderNo = "EXAMPLE-02" },
		"missing parent":  func(i *app.MarkDeliveredInput) { i.ParentID = 0 },
		"parent":          func(i *app.MarkDeliveredInput) { i.OrderID = i.ParentID; i.OrderNo = "EXAMPLE"; i.ParentID = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			in := f.input
			change(&in)
			if err := f.service.MarkDelivered(in); err == nil {
				t.Fatal("unguarded input")
			}
			f.check(t, "fulfilling", "fulfilling", "failed")
		})
	}
	if _, err := f.service.CreateManual(app.CreateManualInput{OrderID: f.input.OrderID, AdminID: 7, Payload: "bypass"}); err == nil {
		t.Fatal("unaudited delivery")
	}
	orders := orderapp.NewOrderService(orderapp.OrderServiceOptions{OrderStore: f.orders})
	if _, err := orders.UpdateOrderStatus(f.input.OrderID, "delivered"); !errors.Is(err, orderapp.ErrOrderStatusInvalid) {
		t.Fatal("unguarded status change")
	}
	for _, id := range []uint{f.input.OrderID, f.input.ParentID} {
		for field, value := range map[string]any{"paid_at": nil, "status": "canceled", "refunded_amount": 1} {
			t.Run(field, func(t *testing.T) {
				tx := f.db.Model(&order.Order{}).Where("id=?", id)
				if err := tx.Update(field, value).Error; err != nil {
					t.Fatal(err)
				}
				if err := f.service.MarkDelivered(f.input); !errors.Is(err, app.ErrOrderStatusInvalid) {
					t.Fatal("invalid state", err)
				}
				if err := tx.Updates(map[string]any{"paid_at": time.Now(), "status": "fulfilling", "refunded_amount": 0}).Error; err != nil {
					t.Fatal(err)
				}
				f.check(t, "fulfilling", "fulfilling", "failed")
			})
		}
	}
}

func TestManualDeliveryAtomicAndPartial(t *testing.T) {
	f := handoff(t, "upstream", "accepted")
	now := time.Now()
	sibling := order.Order{OrderNo: "EXAMPLE-02", ParentID: &f.input.ParentID, Status: "paid", PaidAt: &now, Currency: "CNY"}
	if err := f.db.Create(&sibling).Error; err != nil {
		t.Fatal(err)
	}
	// Simulate failure of the last write in the transaction.
	if err := f.db.Exec("CREATE TRIGGER stop_parent BEFORE UPDATE OF status ON orders WHEN OLD.parent_id IS NULL BEGIN SELECT RAISE(ABORT, 'simulated'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := f.service.MarkDelivered(f.input); err == nil {
		t.Fatal("failed sync was ignored")
	}
	f.check(t, "fulfilling", "fulfilling", "accepted")
	if err := f.db.Exec("DROP TRIGGER stop_parent").Error; err != nil {
		t.Fatal(err)
	}
	f.input.Payload = ""
	var jobs sync.WaitGroup
	out := make(chan error, 6)
	for range cap(out) {
		jobs.Go(func() { out <- f.service.MarkDelivered(f.input) })
	}
	jobs.Wait()
	close(out)
	committed := 0
	for err := range out {
		if err == nil {
			committed++
		}
	}
	if committed != 1 {
		t.Fatalf("committed %d times", committed)
	}
	o := f.check(t, "partially_delivered", "delivered", "manual_delivered")
	if o.Fulfillment.Payload != "已通过其他方式交付，如有疑问请联系客服。" {
		t.Fatal("missing buyer fallback")
	}
	other, err := f.orders.GetByID(sibling.ID)
	if err != nil || other.Status != "paid" || other.Fulfillment != nil {
		t.Fatal("changed sibling", err)
	}
}

func TestManualDeliveryCannotOverwriteExistingDelivery(t *testing.T) {
	f := handoff(t, "upstream", "accepted")
	row := fulfillment.Fulfillment{OrderID: f.input.OrderID, Type: "upstream", Status: "delivered", Payload: "ALREADY-SENT"}
	if err := f.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.service.MarkDelivered(f.input); !errors.Is(err, app.ErrFulfillmentExists) {
		t.Fatal("existing delivery was overwritten", err)
	}
	o, err := f.orders.GetByID(f.input.OrderID)
	if err != nil || o.Fulfillment.Payload != "ALREADY-SENT" || o.Fulfillment.ManualMark != nil {
		t.Fatal("original delivery not preserved", err)
	}
}

func TestManualDeliveryCannotRaceIssuer(t *testing.T) {
	f := handoff(t, "upstream", "accepted")
	repo := procstore.New(f.db)
	row, err := repo.GetByLocalOrderID(f.input.OrderID)
	if err != nil || row == nil {
		t.Fatal(err)
	}
	claim := func() int64 {
		token, err := repo.PreserveDelivery(row.ID, row.Status, row.UpstreamPayload, row.ErrorCode)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	token := claim()
	if token == 0 || claim() != 0 {
		t.Fatal("issuer claim is not exclusive")
	}
	if err := repo.ReleaseDeliveryClaim(row.ID, token-1); err != nil {
		t.Fatal(err)
	}
	if err := f.service.MarkDelivered(f.input); !errors.Is(err, app.ErrManualDeliveryBlocked) {
		t.Fatal("manual delivery raced issuer", err)
	}
	f.check(t, "fulfilling", "fulfilling", "accepted")
	if err := repo.ReleaseDeliveryClaim(row.ID, token); err != nil {
		t.Fatal(err)
	}
	if err := f.service.MarkDelivered(f.input); err != nil {
		t.Fatal(err)
	}
	if claim() != 0 {
		t.Fatal("late issuer acquired claim")
	}
	f.check(t, "delivered", "delivered", "manual_delivered")
	svc := purchase.NewService(purchase.Options{Repository: repo, Orders: orderreader.New(f.orders)})
	for _, event := range []string{"partially_refunded", "partially_refunded", "canceled", "refunded"} {
		if err := svc.HandleUpstreamCallback(row.ID, event, &contract.Fulfillment{Payload: "LATE"}); err != nil {
			t.Fatal(err)
		}
		expected := event
		if event == "canceled" {
			expected = "partially_refunded"
		}
		row, err = repo.GetByLocalOrderID(f.input.OrderID)
		if err != nil || row == nil || row.Status != expected || row.UpstreamPayload != "SUPPLIER-PRIVATE" || claim() != 0 {
			t.Fatal("supplier refund lost the receipt or reopened delivery", event, err)
		}
	}
}

func TestManualDeliveryBeforeProcurement(t *testing.T) {
	f := handoff(t, "upstream", "")
	if err := f.service.MarkDelivered(f.input); err != nil {
		t.Fatal(err)
	}
	repo := procstore.New(f.db)
	if err := repo.Create(&proc.Order{LocalOrderID: f.input.OrderID, Status: "pending"}); !errors.Is(err, contract.ErrStatusInvalid) {
		t.Fatal("stale procurement", err)
	}
	if ids, err := repo.FindPaidOrdersMissingProcurement(10, nil); err != nil || len(ids) > 0 {
		t.Fatal("recovered manual delivery", err)
	}
	f.check(t, "delivered", "delivered", "")
}

func TestManualDeliveryStock(t *testing.T) {
	f := handoff(t, "auto", "")
	row := card.Secret{OrderID: &f.input.OrderID, Secret: "RESERVED-CODE", Status: card.StatusReserved, ProductID: 5, SKUID: 5}
	if err := f.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.service.MarkDelivered(f.input); !errors.Is(err, app.ErrManualDeliveryBlocked) {
		t.Fatal("missing stock confirmation")
	}
	f.input.StockUnused = true
	f.input.Payload = row.Secret
	if err := f.service.MarkDelivered(f.input); !errors.Is(err, app.ErrManualDeliveryBlocked) {
		t.Fatal("resold delivered code")
	}
	f.input.Payload = "External handoff"
	for _, status := range []string{card.StatusIssuing, card.StatusUsed} {
		if err := f.db.Model(&row).Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
		if err := f.service.MarkDelivered(f.input); !errors.Is(err, app.ErrManualDeliveryBlocked) {
			t.Fatal(status, err)
		}
		f.check(t, "fulfilling", "fulfilling", "")
	}
	if err := f.db.Model(&row).Update("status", card.StatusReserved).Error; err != nil {
		t.Fatal(err)
	}
	if err := f.service.MarkDelivered(f.input); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateAuto(f.input.OrderID); !errors.Is(err, app.ErrOrderStatusInvalid) {
		t.Fatal("late auto delivery", err)
	}
	o := f.check(t, "delivered", "delivered", "")
	var after card.Secret
	if err := f.db.First(&after, row.ID).Error; err != nil || after.OrderID != nil || after.Status != card.StatusAvailable || o.Fulfillment.ManualMark.ReleasedStock != 1 {
		t.Fatal("unused stock not restored", err)
	}
}
