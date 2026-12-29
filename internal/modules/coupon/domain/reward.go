package domain

import (
	"errors"
	"strings"
	"time"
)

const (
	RewardPrefix   = "PI31-"
	RewardLifetime = 45 * 24 * time.Hour
	Welcome        = "welcome"
	Monthly        = "monthly"
	DecemberGift   = "december_2026"
	HistoryGift    = "history_2026"
	GiftPeriod     = "2026G12" // Separate from the 2026-12 recurring entitlement.
)

var Beijing = time.FixedZone("CST", 8*3600)
var RewardStart = time.Date(2026, 12, 22, 0, 0, 0, 0, Beijing)
var GiftStart = time.Date(2026, 12, 1, 0, 0, 0, 0, Beijing)
var GiftCutoff = time.Date(2026, 12, 22, 13, 6, 35, 0, Beijing)
var HistoryCutoff = time.Date(2026, 12, 22, 13, 27, 38, 0, Beijing)
var ErrMailQuota = errors.New("reward email sender quota exhausted")

func Reserved(code string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(code)), RewardPrefix)
}

// One issue per account and spending month. The same row is the mail outbox.
// Amounts on this ledger are integer CNY cents. No email or customer secret is copied.
type Reward struct {
	ID         uint   `gorm:"primarykey"`
	UserID     uint   `gorm:"not null;uniqueIndex:reward_owner_period"`
	Period     string `gorm:"size:7;not null;uniqueIndex:reward_owner_period"`
	FirstOwner *uint  `gorm:"uniqueIndex"`
	CouponID   uint   `gorm:"not null;uniqueIndex"`
	Kind       string
	Spend      int64
	Streak     int
	Base       int64
	Bonus      int64
	Minimum    int64
	IssuedAt   time.Time
	ExpiresAt  time.Time
	RevokedAt  *time.Time
	MailState  string `gorm:"index"`
	Attempts   int
	RetryAt    time.Time
	SentAt     *time.Time
}

func (Reward) TableName() string { return "coupon_rewards" }
func (r Reward) Face() int64     { return r.Base + r.Bonus }
func (r Reward) IsGift() bool    { return r.Kind == DecemberGift || r.Kind == HistoryGift }
func (r Reward) Current(now time.Time) bool {
	return r.RevokedAt == nil && !now.Before(r.IssuedAt) && now.Before(r.ExpiresAt)
}

type tier struct{ gate, min, value int64 }

var welcomeTiers = []tier{{1000, 500, 20}, {300, 200, 10}, {100, 100, 5}, {50, 50, 2}}
var monthlyTiers = []tier{{3000, 500, 25}, {1000, 300, 15}, {500, 200, 10}, {300, 100, 5}, {100, 100, 3}, {50, 50, 2}}

func Entitlement(uid uint, period, kind string, spend int64, streak int) (Reward, bool) {
	levels := monthlyTiers
	r := Reward{UserID: uid, Period: period, Kind: kind, Spend: spend, Streak: streak}
	switch kind {
	case Welcome:
		levels = welcomeTiers
		r.FirstOwner = &uid
	case Monthly:
		switch {
		case streak >= 12:
			r.Bonus = 700
		case streak >= 6:
			r.Bonus = 500
		case streak >= 3:
			r.Bonus = 300
		case streak >= 2:
			r.Bonus = 200
		}
	default:
		return Reward{}, false
	}
	for _, t := range levels {
		if spend >= t.gate*100 {
			r.Minimum = t.min * 100
			r.Base = t.value * 100
			return r, true
		}
	}
	return Reward{}, false
}

// Keep the original issue date. The customer may use the full last day in Beijing.
func RewardDeadline(issued time.Time) time.Time {
	d := issued.Add(RewardLifetime).In(Beijing)
	return time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 999999999, Beijing).UTC()
}
func ReminderFrom(expiry time.Time) time.Time {
	d := expiry.In(Beijing).AddDate(0, 0, -7)
	return time.Date(d.Year(), d.Month(), d.Day(), 10, 0, 0, 0, Beijing).UTC()
}

// Separate journal. Never change the initial receipt, including its retry counters.
type RewardReminder struct {
	RewardID uint   `gorm:"primaryKey;autoIncrement:false"`
	State    string `gorm:"size:12;not null"`
	Attempts int
	RetryAt  time.Time
	SentAt   *time.Time
}

func (RewardReminder) TableName() string { return "coupon_reward_reminders" }

type RewardOffer struct {
	Minimum int64 `json:"minimum"`
	Base    int64 `json:"base"`
	Bonus   int64 `json:"bonus"`
	Face    int64 `json:"face"`
}

func OfferFor(r Reward) *RewardOffer { return &RewardOffer{r.Minimum, r.Base, r.Bonus, r.Face()} }

type WalletReward struct {
	Minimum int64  `json:"minimum"`
	Face    int64  `json:"face"`
	Until   string `json:"until"`
}

// All amounts in cents. No codes, identifiers or credentials leave the backend.
type RewardProgress struct {
	Eligible  bool           `json:"eligible"`
	Period    string         `json:"period"`
	Spend     int64          `json:"spend"`
	Streak    int            `json:"streak"`
	Mode      string         `json:"mode"`
	Offer     *RewardOffer   `json:"offer"`
	Next      *RewardOffer   `json:"next"`
	Goal      int64          `json:"goal"`
	Remaining int64          `json:"remaining"`
	Available []WalletReward `json:"available"`
}

func (p *RewardProgress) Forecast(kind string) {
	levels := monthlyTiers
	if kind == Welcome {
		levels = welcomeTiers
	}
	for i := len(levels) - 1; i >= 0; i-- {
		goal := levels[i].gate * 100
		if goal <= p.Spend {
			continue
		}
		if r, ok := Entitlement(0, p.Period, kind, goal, max(p.Streak, 1)); ok {
			p.Goal = goal
			p.Remaining = goal - p.Spend
			p.Next = OfferFor(r)
		}
		return
	}
}
