package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dujiao-next/internal/accountguard"
	"github.com/dujiao-next/internal/config"
	adminstore "github.com/dujiao-next/internal/modules/identity/admin/infrastructure/gormstore"
	admintotp "github.com/dujiao-next/internal/modules/identity/adminauth/totp/application"
	userstore "github.com/dujiao-next/internal/modules/identity/user/infrastructure/gormstore"
	usertotp "github.com/dujiao-next/internal/modules/identity/userauth/totp/application"
	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This is a local, privileged first-time bootstrap, never an HTTP endpoint.
// Credentials are passed on pipes only. No password reset or MFA replacement.
type enrollRequest struct{ Role, Name, Code string }
type enrollResponse struct {
	Image    string   `json:"image,omitempty"`
	Recovery []string `json:"recovery,omitempty"`
}

var errEnrollment = errors.New("enrollment refused")

func runEnrollment() bool {
	if os.Geteuid() != 0 {
		return false
	}
	path, e := os.Executable()
	if e != nil {
		return false
	}
	policy, e := accountguard.LoadPolicy(path)
	if e != nil || !policy.RequireAdmin {
		return false
	}
	var req enrollRequest
	if json.NewDecoder(io.LimitReader(os.Stdin, 1400)).Decode(&req) != nil {
		return false
	}
	cfg := config.Load()
	if cfg.Database.Driver != "sqlite" || cfg.Server.Mode != "release" || len(weakRuntimeSecretNames(cfg)) > 0 {
		return false
	}
	db, e := gorm.Open(sqlite.Open(cfg.Database.DSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if e != nil {
		return false
	}
	sqlDB, e := db.DB()
	if e != nil {
		return false
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(1)
	out, e := enrollCredential(db, cfg, policy, req)
	if e != nil {
		return false
	}
	return json.NewEncoder(os.Stdout).Encode(out) == nil
}
func enrollCredential(db *gorm.DB, cfg *config.Config, p accountguard.Policy, req enrollRequest) (enrollResponse, error) {
	var out enrollResponse
	req.Name = strings.TrimSpace(req.Name)
	if !p.RequireAdmin || req.Name == "" || len(req.Name) > 254 || (req.Code != "" && len(req.Code) != 6) {
		return out, errEnrollment
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		var uri string
		switch req.Role {
		case "admin":
			repo := adminstore.New(tx)
			a, e := repo.GetByUsername(req.Name)
			if e != nil || a == nil || a.DeletedAt != nil || a.TOTPEnabledAt != nil {
				return errEnrollment
			}
			svc := admintotp.NewService(cfg, repo, nil)
			if req.Code != "" {
				x, e := svc.Enable(a.ID, req.Code)
				if e != nil {
					return errEnrollment
				}
				r := tx.Table("admins").Where("id=? and token_version=? and deleted_at is null", a.ID, a.TokenVersion).Updates(map[string]any{"token_version": a.TokenVersion + 1, "token_invalid_before": time.Now()})
				if r.Error != nil || r.RowsAffected != 1 {
					return errEnrollment
				}
				out.Recovery = x.RecoveryCodes
				return nil
			}
			x, e := svc.Setup(a.ID)
			if e != nil {
				return errEnrollment
			}
			uri = x.OtpauthURL
		case "owner":
			repo := userstore.New(tx)
			u, e := repo.GetByEmail(accountguard.Normalize(req.Name))
			guard := accountguard.Guard{Policy: p}
			if e != nil || u == nil || !guard.Owner(u.ID) || u.Status != "active" || u.TOTPEnabledAt != nil {
				return errEnrollment
			}
			svc := usertotp.NewService(cfg, repo, nil)
			if req.Code != "" {
				x, e := svc.Enable(u.ID, req.Code)
				if e != nil {
					return errEnrollment
				}
				if e := tx.Exec("delete from customer_browser_sessions where user_id=?", u.ID).Error; e != nil {
					return e
				}
				out.Recovery = x.RecoveryCodes
				return nil
			}
			x, e := svc.Setup(u.ID)
			if e != nil {
				return errEnrollment
			}
			uri = x.OtpauthURL
		default:
			return errEnrollment
		}
		k, e := otp.NewKeyFromURL(uri)
		if e != nil {
			return errEnrollment
		}
		img, e := k.Image(320, 320)
		if e != nil {
			return errEnrollment
		}
		var b bytes.Buffer
		if png.Encode(&b, img) != nil {
			return errEnrollment
		}
		out.Image = base64.StdEncoding.EncodeToString(b.Bytes())
		return nil
	})
	if err != nil {
		return enrollResponse{}, errEnrollment
	}
	return out, nil
}
