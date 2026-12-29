package emailverificationstore

import (
	"errors"
	"time"

	emailverificationdomain "github.com/dujiao-next/internal/modules/identity/emailverification/domain"

	"gorm.io/gorm"
)

type Store struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Store {
	return &Store{db: db}
}

func (store *Store) Create(code *emailverificationdomain.Code) error {
	return store.db.Transaction(func(tx *gorm.DB) error {
		if err := PurgeExpired(tx, false); err != nil {
			return err
		}
		return tx.Create(code).Error
	})
}

func (store *Store) GetLatest(email, purpose string) (*emailverificationdomain.Code, error) {
	var record emailverificationdomain.Code
	if err := store.db.Where("email = ? AND purpose = ? AND deleted_at IS NULL", email, purpose).
		Order("sent_at desc, id desc").
		First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}

// ApplyVerificationAttempt performs the attempt budget check and optional
// consumption in one conditional UPDATE, including concurrent callers.
func (store *Store) ApplyVerificationAttempt(id uint, matches bool, now time.Time, maxAttempts int) (bool, error) {
	updates := map[string]interface{}{"attempt_count": gorm.Expr("attempt_count + 1")}
	if matches {
		updates["verified_at"] = now
	}
	expiry := "expires_at > ?"
	if store.db.Dialector.Name() == "sqlite" {
		expiry = "julianday(expires_at)>julianday(?)"
	}
	result := store.db.Model(&emailverificationdomain.Code{}).
		Where("id = ? AND deleted_at IS NULL AND verified_at IS NULL AND attempt_count < ?", id, maxAttempts).Where(expiry, now).
		Where(`NOT EXISTS (SELECT 1 FROM email_verify_codes AS newer
            WHERE newer.email = email_verify_codes.email AND newer.purpose = email_verify_codes.purpose
            AND newer.deleted_at IS NULL AND (newer.sent_at > email_verify_codes.sent_at
            OR (newer.sent_at = email_verify_codes.sent_at AND newer.id > email_verify_codes.id)))`).
		Updates(updates)
	return result.RowsAffected == 1, result.Error
}

// SQLite persists wall times including their offsets. Convert both sides to
// instants so UTC fixtures and records from other server time zones compare correctly.
func PurgeExpired(db *gorm.DB, legacy bool) error {
	condition := "expires_at <= CURRENT_TIMESTAMP"
	if db.Dialector.Name() == "sqlite" {
		condition = "julianday(expires_at) <= julianday('now')"
	}
	if legacy {
		condition += " OR code NOT LIKE 'h1.%'"
	}
	return db.Unscoped().Where(condition).Delete(&emailverificationdomain.Code{}).Error
}
