package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/logger"
	smtp "github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	payment "github.com/dujiao-next/internal/modules/payment/application"
	messaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
)

// Consume the watch service's locally verified state, never the raw
// network report. The signing key remains inaccessible to this process.
func watchHealthy(path string, now time.Time) bool {
	var r struct {
		Status      string
		Last        int64
		Sent        int64 `json:"last_sent"`
		Consecutive int
		Incident    string
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 16384 || json.Unmarshal(data, &r) != nil {
		return false
	}
	age := now.Unix() - r.Last
	skew := r.Last - r.Sent
	return r.Status == "OK" && r.Incident == "" && r.Consecutive >= 2 && r.Last > 0 && age >= 0 && age < 210 && skew >= -90 && skew <= 90
}

func setupXRPay(c *container.Container) (*payment.XRPaySafety, error) {
	path, enabled := os.LookupEnv("CARDNET_XRPAY_WATCH_STATE")
	if !enabled {
		return nil, nil
	}
	if !filepath.IsAbs(path) || strings.TrimSpace(path) != path {
		return nil, errors.New("invalid XRPay watch path")
	}
	return c.PaymentService.EnableXRPaySafety(func(now time.Time) bool { return watchHealthy(path, now) }, func(title, body string) error {
		cfg, err := c.SettingService.GetNotificationCenterSetting()
		email := cfg.Channels.Email
		if err != nil || !email.Enabled || len(email.Recipients) != 1 {
			return errors.New("single merchant notification address required")
		}
		setting, err := c.SettingService.GetSMTPSetting(c.Config.Email)
		if err != nil || !setting.Enabled || (!setting.UseTLS && !setting.UseSSL) {
			return errors.New("secure merchant mail unavailable")
		}
		mailCfg := messaging.SMTPSettingToConfig(setting)
		return smtp.New(&mailCfg).SendCustomEmail(email.Recipients[0], title, body)
	})
}

type xrpayWorker struct{ safety *payment.XRPaySafety }

func (w *xrpayWorker) Name() string { return "xrpay-recovery" }
func (w *xrpayWorker) Start(ctx context.Context) error {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := w.safety.RunOnce(ctx, time.Now()); err != nil && ctx.Err() == nil {
			logger.Warnw("xrpay_safety_cycle_failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return ctx.Err()
}
func (w *xrpayWorker) Stop(context.Context) error { return nil }
