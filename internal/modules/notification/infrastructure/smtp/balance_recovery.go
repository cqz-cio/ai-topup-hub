package smtp

import (
	"fmt"

	"github.com/dujiao-next/internal/modules/notification/contract"
	"github.com/dujiao-next/internal/telegramidentity"
)

// RenderBalanceRecoveryEmail is also used to generate the reviewable preview.
func RenderBalanceRecoveryEmail(input contract.BalanceRecoveryEmailInput) (plain, html string, err error) {
	plain = fmt.Sprintf("π星卡社\n\n卡台余额已恢复，可继续购买\n\n您好！\n\n您此前在 π星卡社的购买因卡台余额不足而暂时中断，给您带来不便，我们深表歉意。\n\n系统现已确认卡台余额恢复，满足您此前订单的采购金额要求。您可以返回商城，重新尝试付款。\n\n商品：%s\n订单号：%s\n\n返回商城继续购买：%s\n\n如原订单已过期，请重新下单。商品价格、库存及付款条件以重新提交时的页面为准。\n\n如需帮助，请联系客服微信：Cqz0924ttxk。\n\nπ星卡社\nwww.qzweb.cloud\n", input.Products, input.OrderNo, contract.BalanceRecoveryStoreURL)
	html, err = renderStorefrontEmail(contract.BalanceRecoverySubject, plain, &input)
	return plain, html, err
}

func buildBalanceRecoveryMessage(from, to string, input contract.BalanceRecoveryEmailInput) ([]byte, error) {
	plain, html, err := RenderBalanceRecoveryEmail(input)
	if err != nil {
		return nil, err
	}
	return composeMessage(from, to, contract.BalanceRecoverySubject, "", messageContent{plain: plain, html: html})
}

func (s *Service) SendBalanceRecoveryEmail(to string, input contract.BalanceRecoveryEmailInput) error {
	if telegramidentity.IsPlaceholderEmail(to) {
		return contract.ErrInvalidEmail
	}
	from, addr, err := s.prepareSMTPEnvelope(to, contract.BalanceRecoveryBrand)
	if err != nil {
		return err
	}
	message, err := buildBalanceRecoveryMessage(from, to, input)
	if err != nil {
		return err
	}
	return s.sendSMTPMessage(addr, to, message)
}
