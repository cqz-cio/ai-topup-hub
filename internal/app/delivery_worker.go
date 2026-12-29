package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/logger"
	"github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	order "github.com/dujiao-next/internal/modules/order/domain"
	orders "github.com/dujiao-next/internal/modules/order/infrastructure/gormstore"
	messaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
)

type deliveryWorker struct {
	c     *container.Container
	store *orders.Store
	flag  string
}

func deliveryEnabled(flag string) bool {
	b, err := os.ReadFile(flag)
	return err == nil && string(b) == "enabled\n"
}

func prepareDeliveryWorker(c *container.Container) (*deliveryWorker, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	flag := filepath.Join(filepath.Dir(exe), "enable-delivery-mail-20261225")
	if !deliveryEnabled(flag) {
		return nil, nil
	}
	store, ok := c.OrderStore.(*orders.Store)
	if !ok {
		return nil, errors.New("delivery mail order store unavailable")
	}
	last, err := store.PrepareDeliveryMail()
	if err != nil {
		return nil, err
	}
	c.MemberDeliveryMail = true
	logger.Infow("member_delivery_mail_active", "after_fulfillment_id", last)
	return &deliveryWorker{c, store, flag}, nil
}

func (w *deliveryWorker) Name() string               { return "member-delivery-mail" }
func (w *deliveryWorker) Stop(context.Context) error { return nil }
func (w *deliveryWorker) send(to string, o *order.Order) (bool, error) {
	setting, err := w.c.SettingService.GetSMTPSetting(w.c.Config.Email)
	if err != nil || !setting.Enabled || (!setting.UseSSL && !setting.UseTLS) || !deliveryEnabled(w.flag) {
		return true, errors.New("secure delivery mail unavailable")
	}
	cfg := messaging.SMTPSettingToConfig(setting)
	return smtp.New(&cfg).SendMemberDelivery(to, o)
}
func (w *deliveryWorker) Start(ctx context.Context) error {
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if deliveryEnabled(w.flag) {
			if err := w.store.FlushDeliveryMail(ctx, time.Now(), w.send); err != nil && ctx.Err() == nil {
				logger.Warnw("member_delivery_mail_check_pending")
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
	return nil
}
