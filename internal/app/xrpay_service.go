package app

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/logger"
	paymentapp "github.com/dujiao-next/internal/modules/payment/application"
)

type xrpayWorker struct{ service *paymentapp.PaymentService }

func (*xrpayWorker) Name() string               { return "xrpay-reconcile" }
func (*xrpayWorker) Stop(context.Context) error { return nil }

func (w *xrpayWorker) Start(ctx context.Context) error {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	var cursor uint
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			pass, cancel := context.WithTimeout(ctx, 20*time.Second)
			next, err := w.service.ReconcileXRPay(pass, cursor)
			cancel()
			cursor = next
			if err != nil && ctx.Err() == nil {
				logger.Warnw("xrpay_reconciliation_incomplete")
			}
		}
	}
}
