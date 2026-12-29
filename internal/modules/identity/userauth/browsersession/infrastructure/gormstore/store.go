package sessionstore

import (
	"context"
	"errors"
	"time"

	user "github.com/dujiao-next/internal/modules/identity/user/domain"
	wallet "github.com/dujiao-next/internal/modules/wallet/domain"
	"github.com/dujiao-next/internal/telegramidentity"

	"gorm.io/gorm"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db} }
func (s *Store) Replace(ctx context.Context, prior string, next *user.BrowserSession) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("expires_at<=? OR id=?", time.Now(), prior).Delete(&user.BrowserSession{}).Error; err != nil {
			return err
		}
		return tx.Create(next).Error
	})
}
func (s *Store) Lookup(ctx context.Context, key string) (uint, string, error) {
	var subject struct {
		UserID uint
		Email  string
	}
	result := s.db.WithContext(ctx).Table("customer_browser_sessions AS s").
		Select("s.user_id, u.email").Joins("JOIN users AS u ON u.id=s.user_id AND u.token_version=s.token_version").
		Where("s.id=? AND s.expires_at>? AND u.deleted_at IS NULL AND LOWER(TRIM(u.status))=?", key, time.Now(), "active").Limit(1).Find(&subject)
	return subject.UserID, subject.Email, result.Error
}
func (s *Store) Revoke(ctx context.Context, id string) error {
	return s.db.WithContext(ctx).Where("id=?", id).Delete(&user.BrowserSession{}).Error
}
func (s *Store) RevokeAll(ctx context.Context, uid uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := tx.Model(&user.User{}).Where("id=? AND deleted_at IS NULL", uid).Updates(map[string]any{"token_version": gorm.Expr("token_version+1"), "token_invalid_before": time.Now()})
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		return tx.Where("user_id=?", uid).Delete(&user.BrowserSession{}).Error
	})
}
func (s *Store) CanBindFirstEmail(ctx context.Context, uid uint, sessionID string) (bool, error) {
	db := s.db.WithContext(ctx)
	var u user.User
	if err := db.Select("id", "email", "totp_enabled_at").Where("id=? AND deleted_at IS NULL", uid).First(&u).Error; err != nil {
		return false, err
	}
	if !telegramidentity.IsPlaceholderEmail(u.Email) {
		return true, nil
	}
	var account wallet.Account
	result := db.Where("user_id=? AND balance>0", uid).First(&account)
	if errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return true, nil
	}
	if result.Error != nil {
		return false, result.Error
	}
	var session user.BrowserSession
	now := time.Now()
	rows := db.Where("id=? AND user_id=? AND expires_at>? AND created_at>?", sessionID, uid, now, now.Add(-5*time.Minute)).Limit(1).Find(&session)
	if rows.Error != nil || rows.RowsAffected != 1 {
		return false, rows.Error
	}
	if session.LoginProof == "telegram" {
		return true, nil
	}
	return session.LoginProof == "authenticator" && u.TOTPEnabledAt != nil && u.TOTPEnabledAt.Before(account.CreatedAt), nil
}
