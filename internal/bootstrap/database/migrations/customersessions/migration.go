package customersessions

import (
	"time"

	userdomain "github.com/dujiao-next/internal/modules/identity/user/domain"
	settingsstore "github.com/dujiao-next/internal/modules/settings/infrastructure/gormstore"
	"github.com/dujiao-next/internal/shared/jsonmap"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Retire credentials issued before HttpOnly sessions exactly once, including
// old browser JWTs that were copied before the storefront discarded them.
func Migrate(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		marker := settingsstore.SettingRecord{Key: "migration/customer_cookie_sessions_v1", ValueJSON: jsonmap.JSON{"done": true, "migrated_at": now.Format(time.RFC3339)}}
		inserted := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&marker)
		if inserted.Error != nil || inserted.RowsAffected == 0 {
			return inserted.Error
		}
		return tx.Model(&userdomain.User{}).Where("deleted_at IS NULL").UpdateColumns(map[string]any{"token_version": gorm.Expr("token_version+1"), "token_invalid_before": now}).Error
	})
}
