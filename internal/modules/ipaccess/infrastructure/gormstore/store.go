package gormstore

import (
	"context"
	"time"

	"github.com/dujiao-next/internal/modules/ipaccess"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db: db} }

// Read the policy generation and its rules in one statement, including an empty policy.
func (s *Store) Active(ctx context.Context, now time.Time) ([]ipaccess.Rule, int64, error) {
	var entries []struct {
		Revision     int64
		Address      *string
		Scope        string
		PublicReason string
		CreatedAt    time.Time
		ExpiresAt    *time.Time
	}
	err := s.db.WithContext(ctx).Raw(`SELECT v.revision,r.address,COALESCE(r.scope,'') AS scope,r.created_at,r.expires_at,COALESCE(r.public_reason,'') AS public_reason
 FROM (SELECT COALESCE((SELECT revision FROM ip_access_versions WHERE id=1),0) AS revision) v
 LEFT JOIN ip_access_rules r ON r.slot IS NOT NULL AND r.scope IN (?,?) AND (r.expires_at IS NULL OR r.expires_at > ?)`, ipaccess.Global, ipaccess.OrderOnly, now).Scan(&entries).Error
	if err != nil {
		return nil, 0, err
	}
	rows := make([]ipaccess.Rule, 0, len(entries))
	for _, entry := range entries {
		if entry.Address != nil {
			rows = append(rows, ipaccess.Rule{Address: *entry.Address, Scope: entry.Scope, CreatedAt: entry.CreatedAt, ExpiresAt: entry.ExpiresAt, PublicReason: entry.PublicReason})
		}
	}
	return rows, entries[0].Revision, nil
}
func advanceVersion(tx *gorm.DB) error {
	return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.Assignments(map[string]any{"revision": gorm.Expr("ip_access_versions.revision + 1")})}).Create(&ipaccess.Version{ID: 1, Revision: 1}).Error
}
func (s *Store) History(ctx context.Context, address, state string, page, size int) ([]ipaccess.Rule, int64, error) {
	q := s.db.WithContext(ctx).Model(&ipaccess.Rule{})
	if address != "" {
		q = q.Where("address LIKE ?", "%"+address+"%")
	}
	now := time.Now().UTC()
	switch state {
	case "active", "order", "inactive":
		scope := state
		if state == "active" {
			scope = ipaccess.Global
		}
		q = q.Where("scope = ? AND slot IS NOT NULL AND (expires_at IS NULL OR expires_at > ?)", scope, now)
	case "revoked":
		q = q.Where("revoked_at IS NOT NULL")
	case "expired":
		q = q.Where("revoked_at IS NULL AND expires_at <= ?", now)
	case "":
	default:
		return nil, 0, ipaccess.ErrInput
	}
	var n int64
	rows := []ipaccess.Rule{}
	if err := q.Count(&n).Error; err != nil {
		return nil, 0, err
	}
	err := q.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&rows).Error
	return rows, n, err
}
func (s *Store) Create(ctx context.Context, r *ipaccess.Rule, replaces uint) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if replaces != 0 {
			res := tx.Model(&ipaccess.Rule{}).Where("id = ? AND slot = ? AND scope IN ?", replaces, r.Address, []string{ipaccess.OrderOnly, ipaccess.Inactive}).Updates(map[string]any{"revoked_at": r.CreatedAt, "revoked_by": r.CreatedBy, "slot": nil})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ipaccess.ErrConflict
			}
			r.ReplacesID = &replaces
		}
		if err := tx.Model(&ipaccess.Rule{}).Where("slot = ? AND expires_at <= ?", r.Address, r.CreatedAt).Update("slot", nil).Error; err != nil {
			return err
		}
		res := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "slot"}}, DoNothing: true}).Create(r)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ipaccess.ErrConflict
		}
		return advanceVersion(tx)
	})
}
func (s *Store) Revoke(ctx context.Context, id, actor uint, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&ipaccess.Rule{}).Where("id = ? AND slot IS NOT NULL AND (expires_at IS NULL OR expires_at > ?)", id, now).Updates(map[string]any{"slot": nil, "revoked_at": now, "revoked_by": actor})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ipaccess.ErrConflict
		}
		return advanceVersion(tx)
	})
}
