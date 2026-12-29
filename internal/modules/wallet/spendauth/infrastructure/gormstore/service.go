package spendstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/dujiao-next/internal/modules/identity/emailverification/digest"
	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/contract"
	domain "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/modules/wallet/spendauth"
	"github.com/dujiao-next/internal/telegramidentity"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Mailer interface {
	SendCustomEmail(toEmail, subject, body string) error
}
type Authenticator interface {
	VerifyChallengeCode(userID uint, code string) error
}
type Service struct {
	db     *gorm.DB
	secret string
	mail   Mailer
	totp   Authenticator
}

func New(db *gorm.DB, secret string, mail Mailer, totp Authenticator) *Service {
	return &Service{db, secret, mail, totp}
}

func lockUser(tx *gorm.DB, uid uint) (userdomain.User, error) {
	var user userdomain.User
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id=? AND status=? AND deleted_at IS NULL", uid, "active").Take(&user).Error
	return user, err
}

func totpAnchor(u userdomain.User) string {
	if u.TOTPEnabledAt == nil || u.TOTPSecret == "" {
		return ""
	}
	return hash("totp\x00" + u.TOTPSecret)
}

// A newly enrolled authenticator must not displace the mailbox protecting an
// existing balance. An email-confirmed purchase can establish the new factor.
func factor(tx *gorm.DB, u userdomain.User) (method, fingerprint string, err error) {
	if anchor := totpAnchor(u); anchor != "" {
		var before, anchored int64
		if err := tx.Model(&domain.Transaction{}).Where("user_id=? AND direction=? AND created_at<=?", u.ID, "in", *u.TOTPEnabledAt).Count(&before).Error; err != nil {
			return "", "", err
		}
		if before == 0 {
			// Imported balances may have an account but no historical credit row.
			var existingBalance int64
			if err := tx.Model(&domain.Account{}).Where("user_id=? AND balance>0 AND created_at<=?", u.ID, *u.TOTPEnabledAt).Count(&existingBalance).Error; err != nil {
				return "", "", err
			}
			if existingBalance == 0 {
				return "totp", anchor, nil
			}
		}
		if err := tx.Model(&domain.SpendConfirmation{}).Where("user_id=? AND method='email' AND totp_anchor=? AND consumed_at IS NOT NULL", u.ID, anchor).Count(&anchored).Error; err != nil {
			return "", "", err
		}
		if anchored > 0 {
			return "totp", anchor, nil
		}
	}
	email := strings.ToLower(strings.TrimSpace(u.Email))
	if u.EmailVerifiedAt == nil || email == "" || telegramidentity.IsPlaceholderEmail(email) {
		return "", "", spendauth.ErrNoFactor
	}
	return "email", hash("email\x00" + email), nil
}

func (s *Service) Start(ctx context.Context, encoded string) (spendauth.Challenge, error) {
	var result spendauth.Challenge
	if s == nil || s.db == nil {
		return result, spendauth.ErrUnavailable
	}
	key, err := digest.Key(s.secret)
	if err != nil {
		return result, spendauth.ErrUnavailable
	}
	now := time.Now()
	scope, err := openTicket(key, encoded, wallet.SpendActorFrom(ctx), now)
	if err != nil {
		return result, err
	}
	id := scopeID(scope)
	var code, recipient, sealed string
	db := s.db.WithContext(ctx)
	err = db.Transaction(func(tx *gorm.DB) error {
		user, err := lockUser(tx, scope.UserID)
		if err != nil {
			return err
		}
		method, fp, err := factor(tx, user)
		if err != nil {
			return err
		}
		if (method == "email" && s.mail == nil) || (method == "totp" && s.totp == nil) {
			return spendauth.ErrUnavailable
		}
		// Expired challenges have no remaining authorization value. Retain consumed
		// records only for session trust and the short-lived authenticator binding.
		if err := tx.Where("user_id=? AND created_at<?", scope.UserID, now.Add(-7*24*time.Hour)).Delete(&domain.SpendConfirmation{}).Error; err != nil {
			return err
		}
		var old domain.SpendConfirmation
		found := tx.Where("user_id=? AND scope=? AND factor=? AND expires_at>? AND consumed_at IS NULL", scope.UserID, id, fp, now).Order("id DESC").Limit(1).Find(&old)
		if found.Error != nil {
			return found.Error
		}
		if old.ID != 0 && (old.ApprovedAt != nil || now.Sub(old.CreatedAt) < time.Minute) {
			if old.ApprovedAt == nil && (old.Attempts >= 5 || (old.Method == "email" && old.Code == "")) {
				return spendauth.ErrLimited
			}
			result = spendauth.Challenge{ID: old.ID, Method: old.Method, ExpiresAt: old.ExpiresAt}
			return nil
		}
		var entries, attempts int64
		recent := tx.Model(&domain.SpendConfirmation{}).Where("user_id=? AND created_at>=?", scope.UserID, now.Add(-time.Hour))
		if err := recent.Session(&gorm.Session{}).Count(&entries).Error; err != nil {
			return err
		}
		if err := recent.Session(&gorm.Session{}).Where("approved_at IS NULL").Select("COALESCE(SUM(attempts),0)").Scan(&attempts).Error; err != nil {
			return err
		}
		if entries >= 12 || attempts >= 10 {
			return spendauth.ErrLimited
		}
		if method == "email" {
			var sent int64
			if err := tx.Model(&domain.SpendConfirmation{}).Where("user_id=? AND method='email' AND created_at>?", scope.UserID, now.Add(-time.Minute)).Count(&sent).Error; err != nil {
				return err
			}
			if sent > 0 {
				return spendauth.ErrLimited
			}
		}
		if err := tx.Model(&domain.SpendConfirmation{}).Where("user_id=? AND scope=? AND consumed_at IS NULL AND expires_at>?", scope.UserID, id, now).Updates(map[string]any{"expires_at": now, "code": ""}).Error; err != nil {
			return err
		}
		row := domain.SpendConfirmation{UserID: scope.UserID, Session: scope.Session, Scope: id, Method: method, Factor: fp, TOTPAnchor: totpAnchor(user), CreatedAt: now, ExpiresAt: now.Add(lifetime)}
		if method == "email" {
			n, err := rand.Int(rand.Reader, big.NewInt(1000000))
			if err != nil {
				return err
			}
			code = fmt.Sprintf("%06d", n.Int64())
			sealed, err = digest.Seal(key, id+"\x00"+fp, code)
			if err != nil {
				return err
			}
			recipient = user.Email
		}
		if err := tx.Create(&row).Error; err != nil {
			return err
		}
		result = spendauth.Challenge{ID: row.ID, Method: method, ExpiresAt: row.ExpiresAt}
		return nil
	})
	if err != nil {
		return spendauth.Challenge{}, err
	}
	if code != "" {
		msg := fmt.Sprintf("订单 %s 将使用您的余额 %s %s。验证码 %s，五分钟内有效。仅在您本人确认该笔订单时输入。", scope.OrderNo, scope.Amount, scope.Currency, code)
		if err := s.mail.SendCustomEmail(recipient, "确认商城余额付款", msg); err != nil {
			return spendauth.Challenge{}, spendauth.ErrUnavailable
		}
		// The send reservation enforces cooldown even if SMTP fails. Only a
		// successful delivery may arm the challenge for verification.
		armed := db.Model(&domain.SpendConfirmation{}).Where("id=? AND expires_at>? AND approved_at IS NULL", result.ID, time.Now()).UpdateColumn("code", sealed)
		if armed.Error != nil || armed.RowsAffected != 1 {
			return spendauth.Challenge{}, spendauth.ErrUnavailable
		}
	}
	return result, nil
}

func (s *Service) Verify(ctx context.Context, ticketValue string, challengeID uint, code string) error {
	if s == nil || s.db == nil {
		return spendauth.ErrUnavailable
	}
	key, err := digest.Key(s.secret)
	if err != nil {
		return spendauth.ErrUnavailable
	}
	now := time.Now()
	scope, err := openTicket(key, ticketValue, wallet.SpendActorFrom(ctx), now)
	if err != nil {
		return err
	}
	id := scopeID(scope)
	db := s.db.WithContext(ctx)
	var row domain.SpendConfirmation
	reserved := db.Model(&row).Where("id=? AND user_id=? AND session=? AND scope=? AND expires_at>? AND consumed_at IS NULL AND approved_at IS NULL AND attempts<5", challengeID, scope.UserID, scope.Session, id, now).UpdateColumn("attempts", gorm.Expr("attempts+1"))
	if reserved.Error != nil {
		return reserved.Error
	}
	if reserved.RowsAffected != 1 {
		return spendauth.ErrInvalid
	}
	if err := db.First(&row, challengeID).Error; err != nil {
		return err
	}
	code = strings.TrimSpace(code)
	if len(code) != 6 || strings.Trim(code, "0123456789") != "" {
		return spendauth.ErrCode
	}
	var tag string
	if row.Method == "totp" {
		if s.totp == nil || s.totp.VerifyChallengeCode(scope.UserID, code) != nil {
			return spendauth.ErrCode
		}
		tag = hex.EncodeToString(mac(key, "wallet-totp", fmt.Sprintf("%d/%s", scope.UserID, code)))
	} else if row.Method != "email" || !digest.Matches(key, id+"\x00"+row.Factor, row.Code, code) {
		return spendauth.ErrCode
	}
	return db.Transaction(func(tx *gorm.DB) error {
		user, err := lockUser(tx, scope.UserID)
		if err != nil {
			return err
		}
		method, fp, err := factor(tx, user)
		if err != nil {
			return err
		}
		if method != row.Method || fp != row.Factor {
			return spendauth.ErrInvalid
		}
		if tag != "" {
			var reused int64
			if err := tx.Model(&domain.SpendConfirmation{}).Where("user_id=? AND totp_tag=? AND approved_at>=?", scope.UserID, tag, time.Now().Add(-2*time.Minute)).Count(&reused).Error; err != nil {
				return err
			}
			if reused > 0 {
				return spendauth.ErrCode
			}
		}
		now = time.Now()
		result := tx.Model(&domain.SpendConfirmation{}).Where("id=? AND expires_at>? AND approved_at IS NULL AND consumed_at IS NULL", row.ID, now).Updates(map[string]any{"approved_at": now, "code": "", "totp_tag": tag})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return spendauth.ErrInvalid
		}
		return nil
	})
}
