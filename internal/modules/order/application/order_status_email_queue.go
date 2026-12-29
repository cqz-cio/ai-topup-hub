package application

import (
	"net/mail"
	"strings"

	"github.com/dujiao-next/internal/config"
	ordercontract "github.com/dujiao-next/internal/modules/order/contract"
	orderdomain "github.com/dujiao-next/internal/modules/order/domain"
	settingsapp "github.com/dujiao-next/internal/modules/settings/application"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/telegramidentity"
)

type receiverEmailResolver interface {
	ResolveReceiverEmailByOrderID(orderID uint) (string, error)
}

// EnqueueStatusEmailTaskIfEligible 根据订单接收邮箱策略决定是否入队状态邮件任务。
// 返回值 skipped 表示任务被策略跳过（例如 Telegram 占位邮箱）。
func EnqueueStatusEmailTaskIfEligible(
	orderStore receiverEmailResolver,
	queueClient ordercontract.Queue,
	settingService *settingsapp.Service,
	defaultEmailConfig config.EmailConfig,
	orderID uint,
	status string,
) (skipped bool, err error) {
	if queueClient == nil || orderID == 0 {
		return true, nil
	}
	if settingService != nil {
		smtpSetting, smtpErr := settingService.GetSMTPSetting(defaultEmailConfig)
		if smtpErr != nil {
			return false, smtpErr
		}
		if !smtpSetting.Enabled {
			return true, nil
		}
		if !smtpSetting.OrderNotificationEnabled {
			return true, nil
		}
	}
	if orderStore == nil {
		if err := queueClient.EnqueueStatusEmail(orderID, strings.TrimSpace(status)); err != nil {
			return false, err
		}
		return false, nil
	}

	receiverEmail, lookupErr := orderStore.ResolveReceiverEmailByOrderID(orderID)
	if lookupErr == nil {
		receiverEmail = strings.TrimSpace(receiverEmail)
		if receiverEmail == "" {
			return true, nil
		}
		if telegramidentity.IsPlaceholderEmail(receiverEmail) {
			return true, nil
		}
	}

	if err := queueClient.EnqueueStatusEmail(orderID, strings.TrimSpace(status)); err != nil {
		return false, err
	}
	return false, nil
}

// 仅保留下单时的收件邮箱。会员后续换绑邮箱不会改变已下订单的通知地址。
func snapshotDeliveryNotice(item *orderdomain.OrderItem, address string) error {
	address = strings.TrimSpace(address)
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address || telegramidentity.IsPlaceholderEmail(address) {
		return ErrInvalidEmail
	}
	if item.ManualFormSubmissionJSON == nil {
		item.ManualFormSubmissionJSON = jsonmap.JSON{}
	}
	item.ManualFormSubmissionJSON[orderdomain.DeliveryNoticeEmail] = address
	item.SKUSnapshotJSON[orderdomain.DeliveryNoticeFlag] = true
	return nil
}
