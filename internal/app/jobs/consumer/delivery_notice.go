package consumer

import (
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/dujiao-next/internal/constants"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	"github.com/dujiao-next/internal/telegramidentity"
)

// 通知只含查单入口和顾客可见的主订单编号。不要把交付内容传给邮件模板。
func sendDeliveryNotice(order *orderdomain.Order, orders orderReader, send func(string, string, string) error) error {
	if !order.HasDeliveryNotice() || len(order.Items) != 1 ||
		(order.Status != constants.OrderStatusDelivered && order.Status != constants.OrderStatusCompleted) ||
		order.RefundedAmount.IsPositive() || order.Fulfillment == nil ||
		order.Fulfillment.Type != constants.FulfillmentTypeManual ||
		order.Fulfillment.Status != constants.FulfillmentStatusDelivered ||
		order.Fulfillment.DeliveredAt == nil || order.Fulfillment.DeliveredBy == nil {
		return nil
	}
	address, _ := order.Items[0].ManualFormSubmissionJSON[orderdomain.DeliveryNoticeEmail].(string)
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address || telegramidentity.IsPlaceholderEmail(address) {
		return errors.New("invalid manual delivery address snapshot")
	}
	customerOrder := order
	if order.ParentID != nil {
		customerOrder, err = orders.GetByID(*order.ParentID)
		if err != nil {
			return err
		}
		if customerOrder == nil || customerOrder.UserID != order.UserID ||
			customerOrder.Status == constants.OrderStatusCanceled || customerOrder.Status == constants.OrderStatusRefunded {
			return nil
		}
	}
	link := "登录商城后，在「我的订单」查看交付内容。\nhttps://www.qzweb.cloud/me/orders"
	if order.UserID == 0 {
		if !strings.EqualFold(address, strings.TrimSpace(customerOrder.GuestEmail)) {
			return errors.New("manual delivery guest snapshot mismatch")
		}
		link = "请使用下单邮箱和查单密码，在「游客查单」查看交付内容。\nhttps://www.qzweb.cloud/guest/orders"
	}
	body := fmt.Sprintf("你的 Gemini Pro成品账号已发货。\n订单号 %s\n\n%s\n\n请尽快登录并核对订阅。请勿通过邮件发送密码或验证码。", customerOrder.OrderNo, link)
	if err := send(address, "π星卡社｜Gemini Pro成品账号已发货", body); err != nil {
		// 队列任务可重试，避免把 SMTP 返回的收件人或账号信息写入日志。
		return errors.New("manual delivery notification failed")
	}
	return nil
}
