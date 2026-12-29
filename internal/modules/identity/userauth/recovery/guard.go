// Package recovery isolates password recovery throttles from login and mail quotas.
package recovery

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

var (
	ErrPaused      = errors.New("recovery paused")
	ErrReplay      = errors.New("already used proof")
	ErrUnavailable = errors.New("recovery protection unavailable")
)

type Guard struct {
	client *redis.Client
	prefix string
}

func New(client *redis.Client, namespace string) *Guard {
	return &Guard{client: client, prefix: fmt.Sprintf("{%x}:recovery:", sha256.Sum256([]byte(namespace)))}
}

func digest(v string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(v)))
}

// Redis time, rolling windows and a separate pause key. Requests during a pause
// never extend it. Only one code can be checked per recipient at a time.
var script = redis.NewScript(`
local op, id = ARGV[1], ARGV[2]
local failures, paused, busy, proof = KEYS[1], KEYS[2], KEYS[3], KEYS[4]
local function record(window, limit)
 local t=redis.call("TIME")
 local now=t[1]*1000+math.floor(t[2]/1000)
 redis.call("ZREMRANGEBYSCORE",failures,"-inf",now-window)
 redis.call("ZADD",failures,now,id)
 redis.call("PEXPIRE",failures,window)
 if redis.call("ZCARD",failures)>=limit then
  redis.call("SET",paused,"1","EX",1800)
  redis.call("DEL",failures)
  return 2
 end
 return 0
end
if op=="failed" or op=="release" then
 if redis.call("GET",busy)~=id then return -1 end
 local result=0
 if op=="failed" then result=record(1800000,5) end
 redis.call("DEL",busy)
 return result
end
if redis.call("EXISTS",paused)==1 then return 1 end
if op=="check" then return 0 end
if op=="abuse" then return record(600000,12) end
if not redis.call("SET",proof,"1","NX","EX",300) then return 3 end
if op=="submit" and not redis.call("SET",busy,id,"NX","EX",30) then return 1 end
return 0
`)

func (g *Guard) run(ctx context.Context, scope, key, op, id string) error {
	if g == nil || g.client == nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	ref := digest(strings.ToLower(strings.TrimSpace(key)))
	base := g.prefix + scope + ":" + ref
	keys := []string{base + ":errors", base + ":pause", base + ":busy", g.prefix + "proof:" + id}
	result, err := script.Run(ctx, g.client, keys, op, id).Int()
	if err != nil || result < 0 {
		return ErrUnavailable
	}
	switch result {
	case 0:
		return nil
	case 2:
		log.Printf("password_recovery_pause scope=%s ref=%.16s duration_seconds=1800", scope, ref)
		return ErrPaused
	case 1:
		return ErrPaused
	case 3:
		return ErrReplay
	default:
		return ErrUnavailable
	}
}

func (g *Guard) CheckIP(ctx context.Context, ip string) error {
	return g.run(ctx, "source", ip, "check", "")
}

func (g *Guard) Abuse(ctx context.Context, ip string) error {
	return g.run(ctx, "source", ip, "abuse", digest(fmt.Sprint(time.Now().UnixNano())))
}

func (g *Guard) Begin(ctx context.Context, email, token string, submit bool) error {
	op := "send"
	if submit {
		op = "submit"
	}
	return g.run(ctx, "account", email, op, digest(strings.TrimSpace(token)))
}

func (g *Guard) Finish(ctx context.Context, email, token string, failed bool) error {
	op := "release"
	if failed {
		op = "failed"
	}
	return g.run(ctx, "account", email, op, digest(strings.TrimSpace(token)))
}
