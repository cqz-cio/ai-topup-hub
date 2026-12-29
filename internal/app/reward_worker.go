package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/logger"
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	"github.com/dujiao-next/internal/modules/notification/infrastructure/smtp"
	messaging "github.com/dujiao-next/internal/modules/settings/schema/messaging"
)

// Only a release explicitly enabled after rehearsal may send customer mail.
// Local builds and restored databases never opt in implicitly.
func rewardEnabled() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "enable-rewards-20261222"))
	return err == nil && string(data) == "enabled\n"
}

type rewardWorker struct{ c *container.Container }

func (w *rewardWorker) Name() string               { return "coupon-rewards" }
func (w *rewardWorker) Stop(context.Context) error { return nil }
func (w *rewardWorker) send(to string, r d.Reward) (bool, error) {
	return w.deliver(to, r, false)
}
func (w *rewardWorker) remind(to string, r d.Reward) (bool, error) { return w.deliver(to, r, true) }
func (w *rewardWorker) deliver(to string, r d.Reward, reminder bool) (bool, error) {
	if !rewardEnabled() {
		return true, errors.New("rewards disabled")
	}
	setting, err := w.c.SettingService.GetSMTPSetting(w.c.Config.Email)
	if err != nil || !setting.Enabled || (!setting.UseSSL && !setting.UseTLS) {
		return true, errors.New("secure reward mail unavailable")
	}
	cfg := messaging.SMTPSettingToConfig(setting)
	if reminder {
		return smtp.New(&cfg).SendRewardReminder(to, r)
	}
	return smtp.New(&cfg).SendReward(to, r)
}
func (w *rewardWorker) Start(ctx context.Context) error {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	reported := false
	var pause time.Time
	giftDone := false
	exe, _ := os.Executable()
	for ctx.Err() == nil {
		if rewardEnabled() {
			if !giftDone && exe != "" && time.Now().Before(d.RewardStart.AddDate(0, 0, 1)) {
				if data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "issue-history-2026-once")); err == nil && string(data) == "eligible=16\n" {
					if err = w.c.CouponRepo.IssueHistoryGift(ctx, time.Now(), 16); err != nil {
						logger.Warnw("coupon_history_gift_deferred")
					} else {
						logger.Infow("coupon_history_gift_issued")
						giftDone = true
					}
				}
			}
			if err := w.c.CouponRepo.SyncRewards(ctx, time.Now()); err != nil && ctx.Err() == nil {
				logger.Warnw("coupon_rewards_sync_failed")
			} else if !reported && ctx.Err() == nil {
				logger.Infow("coupon_rewards_active")
				reported = true
			}
			if err := w.c.CouponRepo.MailRewards(ctx, time.Now(), w.send); err != nil && ctx.Err() == nil {
				logger.Warnw("coupon_rewards_mail_pending_review")
				if errors.Is(err, d.ErrMailQuota) {
					pause = time.Now().Add(24 * time.Hour)
				}
			} else if ctx.Err() == nil && !time.Now().Before(pause) {
				if err := w.c.CouponRepo.MailRewardReminders(ctx, time.Now(), w.remind); err != nil && ctx.Err() == nil {
					if errors.Is(err, d.ErrMailQuota) {
						pause = time.Now().Add(24 * time.Hour)
					}
					logger.Warnw("coupon_expiry_mail_pending_review")
				}
			}
		} else {
			reported = false
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
	return nil
}
