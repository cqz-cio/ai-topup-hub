package accountguard

import (
	"errors"
	"gorm.io/gorm"
	"time"
)

// CommitPassword does not save a stale full account record. In particular it
// must not restore a consumed recovery code, a revoked session or a ban.
func (g *Guard) CommitPassword(id uint, version uint64, email, hash string, now time.Time) error {
	return g.DB.Transaction(func(tx *gorm.DB) error {
		result := tx.Table("users").Where("id=? AND token_version=? AND status='active' AND deleted_at IS NULL AND email=?", id, version, email).Updates(map[string]any{"password_hash": hash, "password_setup_required": false, "token_version": version + 1, "token_invalid_before": now, "updated_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("credential state changed")
		}
		if err := tx.Exec("DELETE FROM customer_browser_sessions WHERE user_id=?", id).Error; err != nil {
			return err
		}
		return tx.Table("email_verify_codes").Where("email=? AND purpose='reset' AND deleted_at IS NULL AND verified_at IS NULL", email).Update("deleted_at", now).Error
	})
}
func (g *Guard) LoginAllowed(id uint, email string, enabled bool) error {
	if g == nil || enabled {
		return nil
	}
	if g.Owner(id) {
		return ErrBind
	}
	r, err := g.Measure(email, false)
	if err != nil {
		return ErrUnavailable
	}
	if r.High() {
		return ErrUnderReview
	}
	return nil
}
