package gormstore

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/ipaccess"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestConcurrentRulesAndDeadline(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "rules.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	con, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	con.SetMaxOpenConns(1)
	t.Cleanup(func() { con.Close() })
	if err = db.AutoMigrate(&ipaccess.Rule{}, &ipaccess.Version{}); err != nil {
		t.Fatal(err)
	}
	store := New(db)
	svc := ipaccess.New(store, nil)
	ctx := context.Background()
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); results <- svc.Create(ctx, "2001:db8:7::1", "example", 24, 1, "192.0.2.1", 0) }()
	}
	wg.Wait()
	close(results)
	created := 0
	for err := range results {
		if err == nil {
			created++
		} else if !errors.Is(err, ipaccess.ErrConflict) {
			t.Fatal(err)
		}
	}
	if created != 1 {
		t.Fatalf("created %d duplicate rules", created)
	}
	if b, e := svc.Blocked(ctx, "2001:db8:7::2", false); e != nil || b {
		t.Fatal("single IPv6 expanded to subnet", e)
	}
	address := "192.0.2.20"
	end := time.Now().UTC().Add(time.Second)
	if err = db.Create(&ipaccess.Rule{Scope: ipaccess.Global, Address: address, Slot: &address, ExpiresAt: &end, Reason: "short test deadline"}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Export(ctx); err != nil {
		t.Fatal(err)
	}
	if b, e := svc.Blocked(ctx, address, false); e != nil || !b {
		t.Fatal("temporary rule did not apply", e)
	}
	time.Sleep(time.Until(end) + 10*time.Millisecond)
	if b, e := svc.Blocked(ctx, address, false); e != nil || b {
		t.Fatal("expired rule was retained", e)
	}
}
