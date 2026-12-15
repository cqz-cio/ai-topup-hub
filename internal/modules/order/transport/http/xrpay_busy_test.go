package orderhttp

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	orderpresenter "github.com/dujiao-next/internal/modules/order/transport/presenter"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/gin-gonic/gin"
)

type xrBusyOrder struct {
	channel uint
	balance bool
}

func (o *xrBusyOrder) CreateOrder(input CreateOrderInput) (*orderdomain.Order, error) {
	o.channel, o.balance = input.ChannelID, input.UseBalance
	return nil, paymentdomain.ErrXRPayAmountBusy
}
func (o *xrBusyOrder) CreateGuestOrder(input CreateGuestOrderInput) (*orderdomain.Order, error) {
	o.channel = input.ChannelID
	return nil, paymentdomain.ErrXRPayAmountBusy
}

func (o *xrBusyOrder) CreatePayment(CreatePaymentInput) (*CreatePaymentResult, error) {
	return nil, paymentdomain.ErrXRPayAmountBusy
}

func TestXRPayBusyBeforeOrderCreation(t *testing.T) {
	for _, guest := range []bool{false, true} {
		o := &xrBusyOrder{}
		h := &CreateHandler{orders: o, pay: o}
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/orders/create-and-pay", strings.NewReader(`{"email":"user@example.invalid","order_password":"guest-12345","items":[{"product_id":7,"quantity":1}],"channel_id":5,"use_balance":true}`))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Request.Header.Set("Accept-Language", "zh-CN")
		if guest {
			h.CreateGuestOrderAndPay(c)
		} else {
			c.Set("user_id", uint(33))
			h.CreateOrderAndPay(c)
		}
		if o.channel != 5 || o.balance == guest || !strings.Contains(w.Body.String(), "支付通道繁忙") || strings.Contains(w.Body.String(), "order_no") || strings.Contains(w.Body.String(), "qr_code") {
			t.Fatalf("guest=%v response=%s", guest, w.Body.String())
		}
	}
}

func TestXRPayBusyAfterOrderCreationPreservesRetry(t *testing.T) {
	h := &CreateHandler{pay: &xrBusyOrder{}}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/orders/create-and-pay", nil)
	c.Request.Header.Set("Accept-Language", "zh-CN")
	h.respondCreateAndPay(c, &orderdomain.Order{ID: 5, OrderNo: "ONLY-RETRY"}, orderpresenter.OrderDetail{}, 33, false)
	var body struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Data["payment_busy"] != true || body.Data["order_no"] != "ONLY-RETRY" || body.Data["qr_code"] != nil || !strings.Contains(w.Body.String(), "支付通道繁忙") {
		t.Fatalf("unexpected retry response: %s", w.Body.String())
	}
}
