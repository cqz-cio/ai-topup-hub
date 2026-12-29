package smtp

import (
	"errors"
	d "github.com/dujiao-next/internal/modules/coupon/domain"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestHistoryNotice(t *testing.T) {
	sub, msg := renderReward(d.Reward{Kind: d.HistoryGift, Minimum: 10000, Base: 500, ExpiresAt: d.RewardDeadline(d.HistoryCutoff)})
	if !strings.Contains(sub, "满 100 减 5 元") {
		t.Fatal(sub)
	}
	for _, b := range []string{msg.html, msg.plain} {
		for _, part := range []string{"曾在", "¥5.00", "满 100 元", "45 天", "2027-02-05 23:59:59", "无需输入券码", "https://www.qzweb.cloud/"} {
			if !strings.Contains(b, part) {
				t.Fatal(part)
			}
		}
		if strings.Contains(b, "您本月") || strings.Contains(b, "首次购买") {
			t.Fatal("incorrect purchase period")
		}
	}
}
func TestDecemberNoticeAndSenderLimit(t *testing.T) {
	sub, msg := renderReward(d.Reward{Kind: d.DecemberGift, Minimum: 10000, Base: 500, ExpiresAt: d.RewardDeadline(d.GiftCutoff)})
	if !strings.Contains(sub, "满 100 减 5 元") {
		t.Fatal(sub)
	}
	for _, b := range []string{msg.html, msg.plain} {
		for _, want := range []string{"12 月", "¥5.00", "满 100 元", "45 天", "2027-02-05 23:59:59", "无需输入券码", "https://www.qzweb.cloud/"} {
			if !strings.Contains(b, want) {
				t.Fatal(want)
			}
		}
		if strings.Contains(b, "上月有效消费") || strings.Contains(b, "首次购买") {
			t.Fatal("wrong campaign")
		}
	}
	if !isSenderQuota(normalizeEmailSendError(&textproto.Error{Code: 550, Msg: "5.4.5 Daily user sending limit exceeded"})) {
		t.Fatal("misclassified Gmail quota")
	}
	if isSenderQuota(normalizeEmailSendError(&textproto.Error{Code: 550, Msg: "user unknown"})) || isSenderQuota(errors.New("unknown delivery")) {
		t.Fatal("unsafe replay")
	}
}

func TestRewardTemplates(t *testing.T) {
	for _, k := range []string{d.Welcome, d.Monthly} {
		r, _ := d.Entitlement(1, "2026-12", k, 26800, 6)
		r.ExpiresAt = time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)
		sub, msg := renderReward(r)
		expected := "¥8.00"
		if k == d.Welcome {
			expected = "¥5.00"
		}
		for _, body := range []string{msg.plain, msg.html} {
			for _, p := range []string{expected, "满 100 元", "45 天", "2027-01-01 00:00:00", "https://www.qzweb.cloud/", "π星卡社", "不可提现"} {
				if !strings.Contains(body, p) {
					t.Fatal(p)
				}
			}
			if k == d.Monthly && (!strings.Contains(body, "¥268.00") || !strings.Contains(body, "6 个月") || !strings.Contains(body, "¥5.00")) {
				t.Fatal("reward breakdown")
			}
		}
		data, err := composeMessage("shop@example.com", "buyer@example.com", sub, "", msg)
		if err != nil || !strings.Contains(string(data), "multipart/alternative") {
			t.Fatal(err)
		}
	}
}
