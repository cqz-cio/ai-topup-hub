package smtp

import (
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	"strings"
	"testing"
)

func TestRewardReminderContent(t *testing.T) {
	for _, kind := range []string{d.Welcome, d.Monthly, d.DecemberGift, d.HistoryGift} {
		r := d.Reward{Kind: kind, Minimum: 10000, Base: 300, Bonus: 200, ExpiresAt: d.RewardDeadline(d.GiftCutoff)}
		sub, b := rewardMessage(r, true)
		if !strings.Contains(sub, "即将到期") || strings.Contains(sub, "到账") {
			t.Fatal(sub)
		}
		for _, body := range []string{b.plain, b.html} {
			for _, part := range []string{"¥5.00", "满 100 元", "2027-02-05 23:59:59", "北京时间", "https://www.qzweb.cloud/"} {
				if !strings.Contains(body, part) {
					t.Fatal(part)
				}
			}
			if strings.Contains(body, "已自动发放") || strings.Contains(body, d.RewardPrefix) {
				t.Fatal("wrong notice")
			}
		}
	}
}
