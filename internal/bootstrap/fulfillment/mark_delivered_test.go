package fulfillmentwiring

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fulfillmentapp "github.com/dujiao-next/internal/modules/fulfillment/application"
	fulfillmentdomain "github.com/dujiao-next/internal/modules/fulfillment/domain"
	fulfillmenthttp "github.com/dujiao-next/internal/modules/fulfillment/transport/http"
	orderapp "github.com/dujiao-next/internal/modules/order/application"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderstore "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	orderhttp "github.com/dujiao-next/internal/modules/order/transport/http"
	"github.com/dujiao-next/internal/modules/order/transport/presenter"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	procurement "github.com/dujiao-next/internal/modules/procurement/domain"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

type guestQuery struct {
	orderhttp.OrderQuery
	service *orderapp.OrderService
}

func (q guestQuery) GetOrderForAdmin(id uint) (*orderdomain.Order, error) {
	return q.service.GetOrderForAdmin(id)
}

type noPayments struct{}

func (noPayments) ListByOrderID(uint) ([]paymentdomain.Payment, error) { return nil, nil }

func TestManualDeliveryHTTPAndExistingSchema(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(err)
	sql, err := db.DB()
	must(err)
	sql.SetMaxOpenConns(1)
	defer sql.Close()
	tables := []any{&orderdomain.Order{}, &orderdomain.OrderItem{}, &fulfillmentdomain.Fulfillment{}, &procurement.Order{}}
	must(db.AutoMigrate(tables...))
	// Simulate the two pre-existing tables in this private in-memory database.
	must(db.Exec("ALTER TABLE fulfillments DROP COLUMN manual_mark").Error)
	must(db.Exec("ALTER TABLE procurement_orders DROP COLUMN delivery_claim_until").Error)
	must(db.Exec("INSERT INTO fulfillments(order_id,type,status,payload) VALUES(99,'auto','delivered','ORIGINAL')").Error)
	must(db.Exec("INSERT INTO procurement_orders(connection_id,local_order_id,currency,status,upstream_payload) VALUES(1,2,'CNY','accepted','RECEIPT')").Error)
	for range 2 {
		must(db.AutoMigrate(tables...))
	}
	var original fulfillmentdomain.Fulfillment
	must(db.First(&original, "order_id = 99").Error)
	if original.Payload != "ORIGINAL" || original.ManualMark != nil {
		t.Fatal("existing delivery changed during upgrade")
	}
	now := time.Now()
	parent := orderdomain.Order{ID: 1, OrderNo: "TEST", Status: "fulfilling", PaidAt: &now, Currency: "CNY"}
	child := orderdomain.Order{ID: 2, OrderNo: "TEST-01", ParentID: &parent.ID, Status: "fulfilling", PaidAt: &now, Currency: "CNY"}
	must(db.Create(&parent).Error)
	must(db.Create(&child).Error)
	must(db.Create(&orderdomain.OrderItem{OrderID: child.ID, Quantity: 1, FulfillmentType: "upstream", TitleJSON: jsonmap.JSON{"zh-CN": "测试"}}).Error)
	store := orderstore.New(db, "test-guest-credential-secret-with-32-bytes")
	query := guestQuery{service: orderapp.NewOrderService(orderapp.OrderServiceOptions{OrderStore: store})}
	service := fulfillmentapp.New(fulfillmentapp.Options{OrderStore: store})
	api := gin.New()
	api.Use(func(c *gin.Context) {
		if c.GetHeader("X-Test-Admin") == "yes" {
			c.Set("admin_id", uint(42))
		}
	})
	admin := api.Group("/admin")
	fulfillmenthttp.RegisterAdminRoutes(admin, fulfillmenthttp.NewAdminHandler(fulfillmentManualCreatorAdapter{svc: service}, query))
	detail := orderhttp.NewAdminHandler(query, struct{ orderhttp.UserDirectory }{}, struct{ orderhttp.CouponLookup }{},
		struct{ orderhttp.PromotionLookup }{}, noPayments{}, struct {
			orderhttp.PaymentChannelDirectory
		}{})
	admin.GET("/orders/:id", detail.AdminGetOrder)
	call := func(method, path, body string, loggedIn, success bool) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if loggedIn {
			r.Header.Set("X-Test-Admin", "yes")
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		var result struct {
			Code *int `json:"status_code"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &result))
		if result.Code == nil || (*result.Code == 0) != success || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatalf("unexpected response for %s: %s", path, w.Body.String())
		}
		return w.Body.String()
	}
	const path = "/admin/orders/2/mark-delivered"
	const body = `{"parent_id":1,"order_no":"TEST-01","expected_status":"fulfilling","admin_id":999,"remark":"INTERNAL","payload":"BUYER","confirmed":true}`
	call("POST", path, body, false, false)
	call("POST", path, strings.Replace(body, "true", "false", 1), true, false)
	post := call("POST", path, body, true, true)
	call("POST", path, body, true, false)
	view := call("GET", "/admin/orders/1", "", true, true)
	if !strings.Contains(view, "INTERNAL") || !strings.Contains(view, `"delivered_by":42`) || strings.Contains(view, "BUYER") ||
		strings.Contains(view, "RECEIPT") || strings.Contains(post, "INTERNAL") || strings.Contains(post, "BUYER") {
		t.Fatal("invalid admin detail, operator identity or delivery redaction")
	}
	saved, err := store.GetByID(2)
	must(err)
	data, err := json.Marshal(presenter.NewOrderDelivery(saved))
	must(err)
	if !strings.Contains(string(data), "BUYER") || strings.Contains(string(data), "INTERNAL") || strings.Contains(string(data), "RECEIPT") {
		t.Fatal("wrong buyer delivery")
	}
}
