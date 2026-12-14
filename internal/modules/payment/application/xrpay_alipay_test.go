package application

import (
	"crypto/md5"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/dujiao-next/internal/constants"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"
	"github.com/dujiao-next/internal/modules/payment/infrastructure/gormstore"
	callback "github.com/dujiao-next/internal/modules/payment/transport/http/callback"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
)

const xrpayTestKey = "offline-fixture-only"

// Keep the mock gateway independent of the production Epay V1 signer.
func xrpayTestSign(values url.Values) string {
	var pairs []string
	for key := range values {
		if key != "sign" && key != "sign_type" && values.Get(key) != "" {
			pairs = append(pairs, key)
		}
	}
	sort.Strings(pairs)
	for i, key := range pairs {
		pairs[i] = key + "=" + values.Get(key)
	}
	return fmt.Sprintf("%x", md5.Sum([]byte(strings.Join(pairs, "&")+xrpayTestKey)))
}

// The shared HTTP endpoint also accepts WeChat. This fixture only exercises Epay.
type xrpayTestService struct{ *PaymentService }

func (xrpayTestService) HandleWechatWebhook(callback.WechatWebhookInput) (*paymentdomain.Payment, string, error) {
	return nil, "", fmt.Errorf("unexpected WeChat callback in XRPay test")
}

// TestXRPayAlipayOffline exercises both checkout modes and replays notifications
// through the same routes a merchant would expose. Only the loopback server,
// an in-memory database and a procurement spy are used.
func TestXRPayAlipayOffline(t *testing.T) {
	for _, mode := range []string{constants.PaymentInteractionRedirect, constants.PaymentInteractionQR} {
		t.Run(mode, func(t *testing.T) {
			const (
				notifyPath = "/api/v1/payments/callback"
				notifyURL  = "https://shop.example.invalid" + notifyPath
				qrURL      = "https://gateway.example.invalid/demo"
				merchant   = "1001"
			)
			svc, db := setupPaymentServiceWalletTest(t)
			spy := &alipayProcurementSpy{}
			svc.SetProcurementService(spy)
			posted := make(chan url.Values, 1)
			gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if mode != constants.PaymentInteractionQR || r.Method != http.MethodPost || r.URL.Path != "/xpay/epay/mapi.php" {
					t.Errorf("unexpected gateway request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if err := r.ParseForm(); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				select {
				case posted <- r.PostForm:
				default:
					t.Error("duplicate checkout request")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"code":1,"trade_no":"UPSTREAM-DEMO","qrcode":%q,"money":"128.88"}`, qrURL)
			}))
			defer gateway.Close()

			order := &orderdomain.Order{
				OrderNo: "SHOP-XRPAY-TEST", Status: constants.OrderStatusPendingPayment,
				Currency: "CNY", TotalAmount: money.FromDecimal(decimal.New(12888, -2)),
			}
			channel := &paymentdomain.PaymentChannel{
				Name: "XRPay mock", ProviderType: constants.PaymentProviderEpay,
				ChannelType: constants.PaymentChannelTypeAlipay, InteractionMode: mode, IsActive: true,
				ConfigJSON: jsonmap.JSON{
					"gateway_url": gateway.URL + "/xpay/epay", "epay_version": "v1",
					"merchant_id": merchant, "merchant_key": xrpayTestKey,
					"notify_url": notifyURL, "return_url": "https://shop.example.invalid/pay",
				},
			}
			if err := db.Create(order).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(channel).Error; err != nil {
				t.Fatal(err)
			}
			p := &paymentdomain.Payment{
				OrderID: order.ID, ChannelID: channel.ID, ProviderType: channel.ProviderType,
				ChannelType: channel.ChannelType, InteractionMode: mode, Amount: order.TotalAmount,
				Currency: order.Currency, Status: constants.PaymentStatusInitiated,
			}
			if err := db.Create(p).Error; err != nil {
				t.Fatal(err)
			}
			input := CreatePaymentInput{ClientIP: "127.0.0.1", Context: t.Context()}
			if err := svc.applyProviderPayment(input, order, channel, p); err != nil {
				t.Fatal(err)
			}

			var params url.Values
			if mode == constants.PaymentInteractionRedirect {
				u, err := url.Parse(p.PayURL)
				if err != nil || u.Scheme+"://"+u.Host+u.Path != gateway.URL+"/xpay/epay/submit.php" {
					t.Fatalf("unexpected redirect %q (%v)", p.PayURL, err)
				}
				params = u.Query()
			} else {
				select {
				case params = <-posted:
				default:
					t.Fatal("gateway received no QR order")
				}
				if p.QRCode != qrURL {
					t.Fatalf("unexpected QR payload %q", p.QRCode)
				}
			}
			if p.GatewayOrderNo == "" {
				t.Fatal("missing gateway order number")
			}
			for k, want := range map[string]string{
				"pid": merchant, "out_trade_no": p.GatewayOrderNo, "type": "alipay",
				"money": "128.88", "notify_url": notifyURL,
				"sign_type": "MD5", "sign": xrpayTestSign(params),
			} {
				if got := params.Get(k); got != want {
					t.Errorf("checkout %s = %q, want %q", k, got, want)
				}
			}

			handler := callback.NewHandler(xrpayTestService{svc}, svc.paymentRepo, gormstore.NewChannelStore(db), nil)
			router := gin.New()
			callback.RegisterRoutes(router.Group("/api/v1"), handler)
			// Reuse a single order so the final POST is a retry of the successful GET.
			for _, step := range []struct {
				name, method, field, value, ack string
				calls                           int
			}{
				{"bad signature", "POST", "sign", "invalid", "fail", 0},
				{"wrong merchant", "GET", "pid", "9999", "fail", 0},
				{"wrong order", "POST", "out_trade_no", "OTHER", "fail", 0},
				{"wrong amount", "GET", "money", "99.00", "fail", 0},
				{"unpaid", "POST", "trade_status", "WAIT_BUYER_PAY", "success", 0},
				{"paid", "GET", "", "", "success", 1},
				{"retry", "POST", "", "", "success", 1},
			} {
				form := url.Values{
					"pid": {merchant}, "out_trade_no": {p.GatewayOrderNo}, "trade_no": {"UPSTREAM-DEMO"},
					"money": {"128.88"}, "type": {"alipay"}, "name": {"测试订单"},
					"trade_status": {"TRADE_SUCCESS"}, "sign_type": {"MD5"},
				}
				if step.field != "" {
					form.Set(step.field, step.value)
				}
				if step.field != "sign" {
					form.Set("sign", xrpayTestSign(form))
				}
				path, body := notifyPath, form.Encode()
				if step.method == http.MethodGet {
					path, body = path+"?"+body, ""
				}
				req := httptest.NewRequest(step.method, path, strings.NewReader(body))
				if step.method == http.MethodPost {
					req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				}
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK || rec.Body.String() != step.ack {
					t.Fatalf("%s: response %d %q, want 200 %q", step.name, rec.Code, rec.Body.String(), step.ack)
				}
				var saved orderdomain.Order
				if err := db.First(&saved, order.ID).Error; err != nil {
					t.Fatal(err)
				}
				wantStatus := constants.OrderStatusPendingPayment
				if step.calls == 1 {
					wantStatus = constants.OrderStatusPaid
				}
				if saved.Status != wantStatus || (saved.PaidAt != nil) != (step.calls == 1) {
					t.Fatalf("%s: order status %s, paid at %v, want %s", step.name, saved.Status, saved.PaidAt, wantStatus)
				}
				if len(spy.orders) != step.calls || (step.calls == 1 && spy.orders[0] != order.ID) {
					t.Fatalf("%s: procurement for %v, want %d calls for order %d", step.name, spy.orders, step.calls, order.ID)
				}
			}
		})
	}
}
