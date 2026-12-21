package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/auth"
	redisinfra "github.com/Khatchi/rxguard/internal/infra/redis"
	"github.com/go-chi/chi/v5/middleware"
)

type Limiter interface {
	Allow(ctx context.Context, subject string, limit int, window time.Duration) (redisinfra.RateLimitResult, error)
}

type RateLimitConfig struct {
	Limits map[auth.Tier]int
	Window time.Duration
}

func DefaultRateLimitConfig() RateLimitConfig {
	return RateLimitConfig{
		Limits: map[auth.Tier]int{
			auth.TierFree:       100,
			auth.TierDeveloper:  10000,
			auth.TierEnterprise: 100000,
		},
		Window: time.Hour,
	}
}

// RateLimit enforces per-tier quotas using an atomic Redis Lua limiter.
// Must run AFTER APIKeyAuth so authenticated Principal tier & key_prefix are present.
func RateLimit(limiter Limiter, cfg RateLimitConfig, logger *slog.Logger) func(http.Handler) http.Handler {
	if cfg.Window <= 0 {
		cfg.Window = time.Hour
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if limiter == nil {
				next.ServeHTTP(w, r)
				return
			}

			subject := "ip:" + r.RemoteAddr
			tier := auth.TierFree
			if p, ok := auth.PrincipalFromContext(r.Context()); ok {
				subject = "key:" + p.KeyPrefix
				tier = p.Tier
			}

			limit, ok := cfg.Limits[tier]
			if !ok || limit <= 0 {
				limit = 100
			}

			res, err := limiter.Allow(r.Context(), subject, limit, cfg.Window)
			if err != nil {
				// Fail open if Redis is temporarily unavailable; never block clinical reads on cache outage.
				logger.Warn("rate_limiter_degraded", "request_id", middleware.GetReqID(r.Context()), "error", err)
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(res.Limit))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(res.Remaining))
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(res.ResetUnix, 10))

			if !res.Allowed {
				w.Header().Set("Retry-After", strconv.FormatInt(res.RetryAfterSeconds, 10))
				writeProblem(w, r, http.StatusTooManyRequests, "rate-limit-exceeded", "Too Many Requests", "Rate limit exceeded for your API tier. Retry after the window resets.")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
