// Package xchannel measures a verified invite funnel independently of X prices.
// Tracking failure never changes membership, authentication, prices or orders.
package xchannel

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"

	_ "github.com/glebarez/go-sqlite"
)

const Lifetime = 30 * time.Minute
const observation = 7 * 24 * time.Hour
const retention = 180 * 24 * time.Hour
const schema = `
CREATE TABLE IF NOT EXISTS arrivals (
 flow TEXT PRIMARY KEY, visitor TEXT NOT NULL, placement TEXT NOT NULL, arrived INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS arrivals_by_time ON arrivals(arrived);
CREATE TABLE IF NOT EXISTS conversions (
 subject TEXT PRIMARY KEY, flow TEXT UNIQUE NOT NULL REFERENCES arrivals(flow) ON DELETE CASCADE,
 registered INTEGER NOT NULL, viewed INTEGER
);
CREATE INDEX IF NOT EXISTS conversions_by_time ON conversions(registered);
CREATE TABLE IF NOT EXISTS coverage (id INTEGER PRIMARY KEY CHECK(id=1), started INTEGER NOT NULL);
`

type Service struct {
	events, shop *sql.DB
	secret       []byte
	now          func() time.Time
}

func fileDSN(path string, readOnly bool) string {
	path = filepath.ToSlash(path)
	if !filepath.IsAbs(path) || path[0] != '/' {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Add("_pragma", "busy_timeout(40)")
	if readOnly {
		q.Set("mode", "ro")
		q.Add("_pragma", "query_only(1)")
	} else {
		q.Add("_pragma", "foreign_keys(1)")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// Open attaches an isolated event store and a read-only sales source.
func Open(events, shop string, secret []byte, now func() time.Time) (*Service, error) {
	if len(secret) != 32 || !filepath.IsAbs(events) || !filepath.IsAbs(shop) || filepath.Clean(events) == filepath.Clean(shop) {
		return nil, errors.New("invalid analytics configuration")
	}
	s := &Service{secret: secret, now: now}
	var err error
	s.shop, err = sql.Open("sqlite", fileDSN(shop, true))
	if err != nil {
		return nil, err
	}
	s.shop.SetMaxOpenConns(2)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var valid int
	if err = s.shop.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('orders','users')").Scan(&valid); err != nil || valid != 2 {
		s.shop.Close()
		return nil, errors.New("read-only order source unavailable")
	}
	s.events, err = sql.Open("sqlite", fileDSN(events, false))
	if err != nil {
		s.shop.Close()
		return nil, err
	}
	s.events.SetMaxOpenConns(2)
	if _, err = s.events.ExecContext(ctx, schema); err == nil {
		_, err = s.events.ExecContext(ctx, "INSERT OR IGNORE INTO coverage(id,started) VALUES(1,?)", now().Unix())
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}
func (s *Service) Close() { s.events.Close(); s.shop.Close() }

// Only the configured SQLite storefront uses this report. No automatic enablement
// in builds, preview environments or deployments with another order database.
func Configured() (*Service, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	flag, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "enable-x-conversions"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || string(flag) != "enabled\n" {
		return nil, errors.New("invalid analytics opt-in")
	}
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	home := filepath.Join(wd, "reports", "x-channel")
	key, err := os.ReadFile(filepath.Join(home, "local.key"))
	if err != nil {
		return nil, err
	}
	return Open(filepath.Join(home, "events.db"), filepath.Join(wd, "db", "shop.db"), key, time.Now)
}
func (s *Service) tag(domain, value string) string {
	h := hmac.New(sha256.New, s.secret)
	h.Write([]byte(domain + "\x00" + value))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
func (s *Service) subject(uid uint) string {
	return s.tag("account", strconv.FormatUint(uint64(uid), 10))
}

type claim struct {
	visitor, flow, placement string
	issued                   int64
}

func (s *Service) arrive(ctx context.Context, p claim, now int64) (bool, error) {
	tx, err := s.events.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `INSERT INTO arrivals(flow,visitor,placement,arrived) VALUES(?,?,?,?) ON CONFLICT(flow) DO NOTHING`, s.tag("flow", p.flow), s.tag("visitor", p.visitor), p.placement, now)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	if n == 1 {
		if _, err = tx.ExecContext(ctx, "DELETE FROM arrivals WHERE arrived<?", now-int64(retention/time.Second)); err != nil {
			return false, err
		}
	}
	return n == 1, tx.Commit()
}

// Only a successful X registration with a matching visible landing contributes.
// A browser retry cannot assign another user or attribute the same user twice.
func (s *Service) signup(ctx context.Context, p claim, uid uint, now int64) error {
	if uid == 0 {
		return nil
	}
	_, err := s.events.ExecContext(ctx, `INSERT INTO conversions(subject,flow,registered)
 SELECT ?,flow,? FROM arrivals WHERE flow=? AND visitor=? AND placement=? AND arrived BETWEEN ? AND ?
 ON CONFLICT DO NOTHING`, s.subject(uid), now, s.tag("flow", p.flow), s.tag("visitor", p.visitor), p.placement, p.issued, now)
	return err
}
func (s *Service) viewed(ctx context.Context, uid uint, at int64) error {
	if uid == 0 {
		return nil
	}
	_, err := s.events.ExecContext(ctx, `UPDATE conversions SET viewed=? WHERE subject=? AND viewed IS NULL AND registered<=? AND registered>?`, at, s.subject(uid), at, at-int64(observation/time.Second))
	return err
}
