package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Khatchi/rxguard/internal/app"
	"github.com/Khatchi/rxguard/internal/domain/auth"
	"github.com/Khatchi/rxguard/internal/infra/observability"
	"github.com/Khatchi/rxguard/internal/infra/postgres"
	redisinfra "github.com/Khatchi/rxguard/internal/infra/redis"
	httpapi "github.com/Khatchi/rxguard/internal/transport/http"
	"github.com/redis/go-redis/v9"
)

type redisPinger struct{ client *redis.Client }

func (p redisPinger) Ping(ctx context.Context) error {
	return p.client.Ping(ctx).Err()
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("rxguard-api exited with error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	port := getEnv("PORT", "8080")
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	redisURL := getEnv("REDIS_URL", "redis://localhost:6380/0")
	disableAuth := strings.EqualFold(getEnv("AUTH_DISABLED", "false"), "true")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("postgres connection failed: %w", err)
	}
	defer pool.Close()

	checkers := []httpapi.ReadinessChecker{pool}
	var cache app.Cache
	var limiter httpapi.Limiter

	if opt, err := redis.ParseURL(redisURL); err == nil {
		rdb := redis.NewClient(opt)
		defer func() { _ = rdb.Close() }()
		if err := rdb.Ping(ctx).Err(); err != nil {
			logger.Warn("redis unavailable at startup; continuing without cache/ratelimit", "error", err)
		} else {
			checkers = append(checkers, redisPinger{client: rdb})
			cache = redisinfra.NewCache(rdb)
			limiter = redisinfra.NewRateLimiter(rdb)
		}
	}

	rlCfg := httpapi.DefaultRateLimitConfig()
	if v := getEnvInt("RATE_LIMIT_FREE", 0); v > 0 {
		rlCfg.Limits[auth.TierFree] = v
	}
	if v := getEnvInt("RATE_LIMIT_DEVELOPER", 0); v > 0 {
		rlCfg.Limits[auth.TierDeveloper] = v
	}
	if v := getEnvInt("RATE_LIMIT_ENTERPRISE", 0); v > 0 {
		rlCfg.Limits[auth.TierEnterprise] = v
	}
	if secs := getEnvInt("RATE_LIMIT_WINDOW_SECONDS", 0); secs > 0 {
		rlCfg.Window = time.Duration(secs) * time.Second
	}

	shutdownTracing := observability.InitTracing()
	defer func() {
		shCtx, shCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer shCancel()
		_ = shutdownTracing(shCtx)
	}()

	promMetrics := observability.NewMetrics()
	svc := app.NewService(pool, cache)
	keyStore := httpapi.NewPostgresKeyStore(pool)
	router := httpapi.NewRouter(svc, logger, httpapi.RouterOptions{
		Readiness:     checkers,
		KeyStore:      keyStore,
		RateLimiter:   limiter,
		RateLimitCfg:  rlCfg,
		Metrics:       promMetrics,
		EnableTracing: true,
		DisableAuth:   disableAuth,
	})

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("rxguard-api listening", "addr", srv.Addr, "auth_enabled", !disableAuth)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		return fmt.Errorf("http server failed: %w", err)
	case <-sigCtx.Done():
	}

	logger.Info("shutting down rxguard-api...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("forced shutdown: %w", err)
	}
	logger.Info("rxguard-api exited cleanly")
	return nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return n
}
