package xchannel

import (
	"context"
	"database/sql"
	"sort"
	"time"
)

var beijing = time.FixedZone("Beijing", 8*60*60)

func period(from, to string, now time.Time) (int64, int64, bool) {
	start, a := time.ParseInLocation(time.DateOnly, from, beijing)
	last, b := time.ParseInLocation(time.DateOnly, to, beijing)
	if a != nil || b != nil || last.Before(start) || last.After(now) || last.Sub(start) >= 93*24*time.Hour || start.Year() < 2020 {
		return 0, 0, false
	}
	return start.Unix(), last.AddDate(0, 0, 1).Unix(), true
}

type sales struct {
	Payers int   `json:"payers"`
	Orders int   `json:"orders"`
	Gross  int64 `json:"gross_cents"`
	Refund int64 `json:"refund_cents"`
	Net    int64 `json:"net_cents"`
	buyers map[string]bool
}
type funnel struct {
	Placement  string `json:"placement"`
	Visitors   int    `json:"visitors"`
	Registered int    `json:"registered"`
	Viewed     int    `json:"viewed"`
	Mature     int    `json:"mature"`
	MaturePaid int    `json:"mature_paid"`
	sales
	people map[string]bool
}
type report struct {
	Start          int64     `json:"from"`
	End            int64     `json:"until_exclusive"`
	Started        int64     `json:"coverage_since"`
	AsOf           int64     `json:"as_of"`
	AccountSignups int       `json:"account_signups"`
	Accounts       sales     `json:"accounts"`
	Total          *funnel   `json:"total"`
	Rows           []*funnel `json:"rows"`
}

func (s *sales) add(buyer string, gross, refund int64) bool {
	if s.buyers == nil {
		s.buyers = make(map[string]bool)
	}
	first := !s.buyers[buyer]
	if first {
		s.buyers[buyer] = true
		s.Payers++
	}
	s.Orders++
	s.Gross += gross
	refund = max(int64(0), min(refund, gross))
	s.Refund += refund
	s.Net += gross - refund
	return first
}
func (f *funnel) visit(anon string) {
	if f.people == nil {
		f.people = map[string]bool{}
	}
	if !f.people[anon] {
		f.people[anon] = true
		f.Visitors++
	}
}

func (s *Service) summary(ctx context.Context, lo, hi, now int64) (*report, error) {
	out := &report{Start: lo, End: hi, AsOf: now, Total: &funnel{Placement: "total"}, Rows: []*funnel{}}
	groups := map[string]*funnel{}
	group := func(p string) *funnel {
		p = placement(p)
		if groups[p] == nil {
			groups[p] = &funnel{Placement: p}
			out.Rows = append(out.Rows, groups[p])
		}
		return groups[p]
	}
	type cohort struct {
		tag    string
		signup int64
		seen   bool
	}
	cohorts := map[string]cohort{}
	cutoff := min(hi, now+1)
	week := int64(observation / time.Second)
	events, err := s.events.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer events.Rollback()
	if err = events.QueryRowContext(ctx, "SELECT started FROM coverage WHERE id=1").Scan(&out.Started); err != nil {
		return nil, err
	}
	out.Started = max(out.Started, now-int64(retention/time.Second))
	// Visit counts are by arrival date. Cohorts and their seven-day outcomes
	// are by signup date, even across midnight or a change of reporting period.
	rows, err := events.QueryContext(ctx, `SELECT visitor,placement FROM arrivals WHERE arrived>=? AND arrived<?`, lo, cutoff)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var vid, slot string
		if err = rows.Scan(&vid, &slot); err != nil {
			rows.Close()
			return nil, err
		}
		out.Total.visit(vid)
		group(slot).visit(vid)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows, err = events.QueryContext(ctx, `SELECT c.subject,a.placement,c.registered,c.viewed
 FROM conversions c JOIN arrivals a ON c.flow=a.flow WHERE c.registered>=? AND c.registered<?`, lo, cutoff)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var u, slot string
		var at int64
		var view sql.NullInt64
		if err = rows.Scan(&u, &slot, &at, &view); err != nil {
			rows.Close()
			return nil, err
		}
		cohorts[u] = cohort{slot, at, view.Valid && view.Int64 >= at && view.Int64 < at+week && view.Int64 <= now}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = events.Commit(); err != nil {
		return nil, err
	}
	// The shop file is opened mode=ro and query_only. One snapshot per report.
	// Historical X identities are counted separately, never assigned to posts.
	tx, err := s.shop.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err = tx.QueryContext(ctx, `SELECT id,unixepoch(created_at) FROM users
 WHERE x_pricing=1 AND deleted_at IS NULL AND unixepoch(created_at)>=? AND unixepoch(created_at)<?`, lo-int64(Lifetime/time.Second), cutoff)
	if err != nil {
		return nil, err
	}
	active := map[string]cohort{}
	for rows.Next() {
		var uid uint
		var at int64
		if err = rows.Scan(&uid, &at); err != nil {
			rows.Close()
			return nil, err
		}
		if at >= lo {
			out.AccountSignups++
		}
		key := s.subject(uid)
		person, known := cohorts[key]
		if !known {
			continue
		}
		active[key] = person
		for _, f := range []*funnel{out.Total, group(person.tag)} {
			f.Registered++
			if person.seen {
				f.Viewed++
			}
			if person.signup+week <= now {
				f.Mature++
			}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}

	// A parent order is one sale. The original paid count survives a refund;
	// net merchandise value is recalculated at read time, without payment fees.
	rows, err = tx.QueryContext(ctx, `SELECT o.user_id,unixepoch(o.paid_at),CAST(round(total_amount*100) AS INTEGER),
 CASE WHEN o.status='refunded' THEN CAST(round(total_amount*100) AS INTEGER)
 ELSE CAST(round(coalesce(refunded_amount,0)*100) AS INTEGER) END
 FROM orders o JOIN users u ON u.id=o.user_id
 WHERE u.deleted_at IS NULL AND u.x_pricing=1 AND o.deleted_at IS NULL
 AND (o.parent_id IS NULL OR o.parent_id=0) AND (o.reseller_id IS NULL OR o.reseller_id=0)
 AND o.currency='CNY' AND o.total_amount>0 AND o.paid_at IS NOT NULL
 AND o.status IN ('paid','fulfilling','partially_delivered','delivered','completed','partially_refunded','refunded')
 AND unixepoch(o.paid_at)>=? AND unixepoch(o.paid_at)<?`, lo, min(hi+week, now+1))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var uid uint
		var when, gross, refund int64
		if err = rows.Scan(&uid, &when, &gross, &refund); err != nil {
			rows.Close()
			return nil, err
		}
		key := s.subject(uid)
		if when < hi {
			out.Accounts.add(key, gross, refund)
		}
		person, known := active[key]
		if !known || when < person.signup || when >= person.signup+week {
			continue
		}
		for _, f := range []*funnel{out.Total, group(person.tag)} {
			if f.add(key, gross, refund) && person.signup+week <= now {
				f.MaturePaid++
			}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	sort.Slice(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if a.Registered != b.Registered {
			return a.Registered > b.Registered
		}
		if a.Visitors != b.Visitors {
			return a.Visitors > b.Visitors
		}
		return a.Placement < b.Placement
	})
	return out, nil
}
