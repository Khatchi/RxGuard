package redisinfra

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// atomicWindowScript atomically increments a fixed-window counter, sets TTL on first hit,
// and self-heals if TTL is ever missing.
var atomicWindowScript = redis.NewScript(`
local count = redis.call('INCR', KEYS[1])
local window = tonumber(ARGV[1])
if count == 1 then
    redis.call('EXPIRE', KEYS[1], window)
end
local ttl = redis.call('TTL', KEYS[1])
if ttl < 0 then
    redis.call('EXPIRE', KEYS[1], window)
    ttl = window
end
return {count, ttl}
`)

type RateLimitResult struct {
	Allowed           bool
	Limit             int
	Remaining         int
	ResetUnix         int64
	RetryAfterSeconds int64
}

type RateLimiter struct {
	client *redis.Client
}

func NewRateLimiter(client *redis.Client) *RateLimiter {
	return &RateLimiter{client: client}
}

func (r *RateLimiter) Allow(ctx context.Context, subject string, limit int, window time.Duration) (RateLimitResult, error) {
	windowSecs := int64(window.Seconds())
	if windowSecs <= 0 {
		windowSecs = 3600
	}
	now := time.Now().UTC()
	bucket := now.Unix() / windowSecs
	key := fmt.Sprintf("rxguard:rl:%s:%d", subject, bucket)

	raw, err := atomicWindowScript.Run(ctx, r.client, []string{key}, windowSecs).Slice()
	if err != nil {
		return RateLimitResult{}, fmt.Errorf("redis rate limit script: %w", err)
	}
	if len(raw) != 2 {
		return RateLimitResult{}, fmt.Errorf("unexpected lua script return length: %d", len(raw))
	}

	count, ok1 := raw[0].(int64)
	ttl, ok2 := raw[1].(int64)
	if !ok1 || !ok2 {
		return RateLimitResult{}, fmt.Errorf("unexpected lua script return types")
	}

	remaining := limit - int(count)
	if remaining < 0 {
		remaining = 0
	}
	allowed := int(count) <= limit
	var retryAfter int64
	if !allowed {
		retryAfter = ttl
		if retryAfter < 1 {
			retryAfter = 1
		}
	}

	return RateLimitResult{
		Allowed:           allowed,
		Limit:             limit,
		Remaining:         remaining,
		ResetUnix:         now.Unix() + ttl,
		RetryAfterSeconds: retryAfter,
	}, nil
}
