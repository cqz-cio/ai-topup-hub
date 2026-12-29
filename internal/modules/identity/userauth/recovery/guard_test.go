package recovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestRecoveryRequiresStore(t *testing.T) {
	if err := New(nil, "test").CheckIP(context.Background(), "192.0.2.1"); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestRecoveryWindows(t *testing.T) {
	addr := os.Getenv("SECURITY_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires an isolated Redis instance")
	}
	c := redis.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("SECURITY_TEST_REDIS_PASSWORD"), MaxRetries: -1, DialTimeout: time.Second})
	defer c.Close()
	ctx := context.Background()
	g := New(c, fmt.Sprintf("recovery-test-%d", time.Now().UnixNano()))
	require := func(got, want error) {
		t.Helper()
		if !errors.Is(got, want) {
			t.Fatalf("got %v want %v", got, want)
		}
	}
	for i := 0; i < 5; i++ {
		proof := fmt.Sprint("code", i)
		email := " Case@Example.invalid "
		if i%2 == 0 {
			email = "case@example.invalid"
		}
		require(g.CheckIP(ctx, fmt.Sprint("192.0.2.", i+1)), nil)
		require(g.Begin(ctx, email, fmt.Sprint("mail", i), false), nil)
		require(g.Begin(ctx, email, proof, true), nil)
		require(g.Begin(ctx, email, proof, false), ErrReplay)
		require(g.Begin(ctx, email, "concurrent"+proof, true), ErrPaused)
		var want error
		if i == 4 {
			want = ErrPaused
		}
		require(g.Finish(ctx, email, proof, true), want)
	}
	require(g.Begin(ctx, "case@example.invalid", "resend", false), ErrPaused)
	require(g.Begin(ctx, "case@example.invalid", "newproof", true), ErrPaused)
	require(g.Begin(ctx, "other@example.invalid", "newproof2", true), nil)
	require(g.Finish(ctx, "other@example.invalid", "newproof2", false), nil)
	for i := 0; i < 12; i++ {
		var want error
		if i == 11 {
			want = ErrPaused
		}
		require(g.Abuse(ctx, "192.0.2.1"), want)
	}
	require(g.CheckIP(ctx, "192.0.2.1"), ErrPaused)
	require(g.CheckIP(ctx, "192.0.2.2"), nil)
}
