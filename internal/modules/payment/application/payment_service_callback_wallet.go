package application

import (
	"strings"
	"time"

	paymentcontract "github.com/dujiao-next/internal/modules/payment/contract"

	paymentdomain "github.com/dujiao-next/internal/modules/payment/domain"

	"github.com/dujiao-next/internal/constants"
	walletcontract "github.com/dujiao-next/internal/modules/wallet/contract"
)

func (s *PaymentService) handleWalletRechargeCallback(payment *paymentdomain.Payment, status string, input PaymentCallbackInput) (*paymentdomain.Payment, error) {
	log := paymentLogger(
		"payment_id", payment.ID,
		"recharge_no", strings.TrimSpace(input.OrderNo),
		"target_status", status,
		"callback_channel_id", input.ChannelID,
		"callback_provider_ref", strings.TrimSpace(input.ProviderRef),
		"callback_currency", strings.ToUpper(strings.TrimSpace(input.Currency)),
		"callback_amount", input.Amount.String(),
	)
	if s.walletRepo == nil {
		log.Errorw("wallet_recharge_callback_wallet_repo_nil")
		return nil, ErrPaymentUpdateFailed
	}
	recharge, err := s.walletRepo.GetRechargeOrderByPaymentID(payment.ID)
	if err != nil {
		log.Errorw("wallet_recharge_callback_recharge_fetch_failed", "error", err)
		return nil, ErrPaymentUpdateFailed
	}
	if recharge == nil {
		log.Warnw("wallet_recharge_callback_recharge_not_found")
		return nil, walletcontract.ErrRechargeNotFound
	}

	if err := validateWalletCallbackPaymentFacts(payment, recharge.RechargeNo, status, input); err != nil {
		return nil, err
	}

	// 幂等处理：已成功状态仅更新回调元信息。
	if payment.Status == constants.PaymentStatusSuccess {
		log.Infow("wallet_recharge_callback_idempotent_success",
			"current_status", payment.Status,
		)
		return s.updateCallbackMeta(payment, constants.PaymentStatusSuccess, input)
	}
	if payment.Status == status {
		log.Infow("wallet_recharge_callback_idempotent_same_status",
			"current_status", payment.Status,
		)
		return s.updateCallbackMeta(payment, status, input)
	}
	if !canApplyWalletRechargeCallback(payment.Status, recharge.Status, status) {
		log.Infow("wallet_recharge_callback_ignored_terminal_transition",
			"current_payment_status", payment.Status,
			"current_recharge_status", recharge.Status,
			"target_status", status,
		)
		return s.updateCallbackMeta(payment, payment.Status, input)
	}

	now := time.Now()
	updated, newlySucceeded, err := s.applyWalletRechargePaymentUpdate(payment, status, input, now)
	if err != nil {
		log.Errorw("wallet_recharge_callback_apply_failed", "error", err)
		return nil, err
	}
	log.Infow("wallet_recharge_callback_processed",
		"new_status", updated.Status,
	)
	if newlySucceeded {
		reloadedRecharge, reloadErr := s.walletRepo.GetRechargeOrderByPaymentID(payment.ID)
		if reloadErr != nil {
			log.Warnw("wallet_recharge_callback_reload_failed", "error", reloadErr)
		} else if reloadedRecharge != nil {
			recharge = reloadedRecharge
		}
		if recharge != nil {
			recharge.Status = constants.WalletRechargeStatusSuccess
			recharge.PaidAt = updated.PaidAt
			recharge.UpdatedAt = updated.UpdatedAt
		}
		if s.memberLevelSvc != nil && recharge != nil && recharge.UserID > 0 {
			if err := s.memberLevelSvc.OnRechargeCompleted(recharge.UserID, recharge.Amount.Decimal); err != nil {
				paymentLogger().Warnw("member_level_recharge_completed_failed",
					"payment_id", payment.ID,
					"user_id", recharge.UserID,
					"amount", recharge.Amount.Decimal.String(),
					"error", err,
				)
			}
		}
		s.enqueueWalletRechargeSuccessAsync(recharge, updated, log)
		s.enqueueWalletRechargeBotNotifyAsync(recharge, log)
	}
	return updated, nil
}

func validateWalletCallbackPaymentFacts(payment *paymentdomain.Payment, rechargeNo, status string, input PaymentCallbackInput) error {
	return validateCallbackPaymentFacts(payment, rechargeNo, status, input)
}

func (s *PaymentService) applyWalletRechargePaymentUpdate(payment *paymentdomain.Payment, status string, input PaymentCallbackInput, now time.Time) (*paymentdomain.Payment, bool, error) {
	paymentVal := payment
	newlySucceeded := false

	err := s.paymentRepo.WithinTransaction(func(tx paymentcontract.Transaction) error {
		paymentRepo := tx.Payments()
		walletTx := tx.Wallets()
		rechargeRepo := walletTx.Wallets()

		lockedPayment, err := paymentRepo.GetByIDForUpdate(payment.ID)
		if err != nil {
			return ErrPaymentUpdateFailed
		}
		recharge, err := rechargeRepo.GetRechargeOrderByPaymentIDForUpdate(payment.ID)
		if err != nil {
			return ErrPaymentUpdateFailed
		}
		if recharge == nil {
			return walletcontract.ErrRechargeNotFound
		}
		if err := validateWalletCallbackPaymentFacts(lockedPayment, recharge.RechargeNo, status, input); err != nil {
			return err
		}
		adoptVerifiedLegacyDujiaoPayCurrency(lockedPayment, status, input)
		paymentVal = lockedPayment
		if lockedPayment.Status == constants.PaymentStatusSuccess {
			_, err := updateCallbackMetaWithRepo(paymentRepo, lockedPayment, constants.PaymentStatusSuccess, input)
			return err
		}
		if lockedPayment.Status == status {
			_, err := updateCallbackMetaWithRepo(paymentRepo, lockedPayment, status, input)
			return err
		}
		if !canApplyWalletRechargeCallback(lockedPayment.Status, recharge.Status, status) {
			_, err := updateCallbackMetaWithRepo(paymentRepo, lockedPayment, lockedPayment.Status, input)
			return err
		}

		switch status {
		case constants.PaymentStatusSuccess:
			paidAt := now
			if input.PaidAt != nil {
				paidAt = *input.PaidAt
			}
			lockedPayment.PaidAt = &paidAt
		case constants.PaymentStatusExpired:
			lockedPayment.ExpiredAt = &now
		}
		if input.xrpayReceiptHash != "" {
			if recharge.Status != constants.WalletRechargeStatusPending || recharge.PaidAt != nil ||
				recharge.PaymentID != lockedPayment.ID || recharge.ChannelID != lockedPayment.ChannelID ||
				recharge.ProviderType != lockedPayment.ProviderType || recharge.ChannelType != lockedPayment.ChannelType ||
				recharge.Currency != lockedPayment.Currency {
				return ErrPaymentInvalid
			}
			if !recharge.PayableAmount.Decimal.Equal(lockedPayment.Amount.Decimal) ||
				!recharge.Amount.Decimal.Equal(paymentCoveredOrderAmount(lockedPayment, input.Amount.Decimal)) {
				return ErrPaymentAmountMismatch
			}
			ownsAmount, err := tx.OwnsXRPayAmount(xrpayAmountKey(lockedPayment.Amount.Decimal), lockedPayment.ID, now)
			if err != nil {
				return ErrPaymentUpdateFailed
			}
			if !ownsAmount || lockedPayment.Status != constants.PaymentStatusPending || lockedPayment.SupersededAt != nil ||
				lockedPayment.ExpiredAt == nil || !lockedPayment.ExpiredAt.After(now) {
				return ErrPaymentInvalid
			}
			bindXRPayReceipt(lockedPayment, input)
		}
		lockedPayment.Status = status
		lockedPayment.CallbackAt = &now
		lockedPayment.UpdatedAt = now
		if input.ProviderRef != "" {
			lockedPayment.ProviderRef = input.ProviderRef
		}
		if input.Payload != nil {
			lockedPayment.ProviderPayload = mergeProviderPayload(lockedPayment.ProviderPayload, input.Payload)
		}
		if err := paymentRepo.Update(lockedPayment); err != nil {
			return ErrPaymentUpdateFailed
		}
		if recharge.Status == constants.WalletRechargeStatusSuccess {
			return nil
		}

		switch status {
		case constants.PaymentStatusSuccess:
			if s.walletSvc == nil {
				return walletcontract.ErrAccountNotFound
			}
			if _, err := s.walletSvc.ApplyRechargePayment(walletTx, recharge); err != nil {
				return err
			}
			newlySucceeded = true
			recharge.Status = constants.WalletRechargeStatusSuccess
			paidAt := now
			if lockedPayment.PaidAt != nil {
				paidAt = *lockedPayment.PaidAt
			}
			recharge.PaidAt = &paidAt
		case constants.PaymentStatusFailed:
			recharge.Status = constants.WalletRechargeStatusFailed
		case constants.PaymentStatusExpired:
			recharge.Status = constants.WalletRechargeStatusExpired
		default:
			recharge.Status = constants.WalletRechargeStatusPending
		}
		recharge.UpdatedAt = now
		if err := rechargeRepo.UpdateRechargeOrder(recharge); err != nil {
			return ErrPaymentUpdateFailed
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return paymentVal, newlySucceeded, nil
}

func canApplyWalletRechargeCallback(paymentStatus string, rechargeStatus string, targetStatus string) bool {
	// 成功回调允许覆盖终态（支付网关存在延迟成功通知场景）。
	if targetStatus == constants.PaymentStatusSuccess {
		return true
	}
	// 非成功回调不允许改变任何终态，避免 expired/failed/success 被回调串扰重开。
	if paymentStatus == constants.PaymentStatusSuccess || rechargeStatus == constants.WalletRechargeStatusSuccess {
		return false
	}
	if paymentStatus == constants.PaymentStatusFailed || rechargeStatus == constants.WalletRechargeStatusFailed {
		return false
	}
	if paymentStatus == constants.PaymentStatusExpired || rechargeStatus == constants.WalletRechargeStatusExpired {
		return false
	}
	return true
}
