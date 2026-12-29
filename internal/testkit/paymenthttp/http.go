// Package paymenthttp exercises the actual HTTP callback and checkout views in offline tests.
package paymenthttp

import (
	"fmt"
	"net/http"

	order "github.com/dujiao-next/internal/modules/order/domain"
	orderpresenter "github.com/dujiao-next/internal/modules/order/transport/presenter"
	payment "github.com/dujiao-next/internal/modules/payment/domain"
	callback "github.com/dujiao-next/internal/modules/payment/transport/http/callback"
	presenter "github.com/dujiao-next/internal/modules/payment/transport/presenter"
	"github.com/gin-gonic/gin"
)

type SyncService interface {
	HandleSyncCallback(*payment.PaymentChannel, map[string][]string, []byte) (*payment.Payment, error)
}

type epayOnly struct{ SyncService }

func (epayOnly) HandleWechatWebhook(callback.WechatWebhookInput) (*payment.Payment, string, error) {
	return nil, "", fmt.Errorf("unexpected WeChat callback in Epay test")
}

// Router uses only in-process requests. It never binds a network port.
func Router(service SyncService, payments callback.PaymentLookup, channels callback.ChannelLookup) http.Handler {
	router := gin.New()
	callback.RegisterRoutes(router.Group("/api/v1"), callback.NewHandler(epayOnly{service}, payments, channels, nil))
	return router
}

func VerifyOnRefresh(p *payment.Payment, orderNo string) bool {
	created := presenter.NewCreatePaymentResp(&presenter.CreatePaymentResultView{Payment: p})
	latest := presenter.NewLatestPaymentResp(p, orderNo)
	return created.VerifyOnRefresh && latest.VerifyOnRefresh
}

func HasFeeRate(p *payment.Payment, orderNo, rate string) bool {
	created := presenter.NewCreatePaymentResp(&presenter.CreatePaymentResultView{Payment: p})
	latest := presenter.NewLatestPaymentResp(p, orderNo)
	return created.FeeRate == rate && latest.FeeRate == rate
}

type DeliveryView struct{ OrderNo, Payload string }

func Delivery(o *order.Order) *DeliveryView {
	v := orderpresenter.NewOrderDelivery(o)
	if v == nil {
		return nil
	}
	return &DeliveryView{OrderNo: v.OrderNo, Payload: v.Fulfillment.Payload}
}
