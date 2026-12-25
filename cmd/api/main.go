package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Khatchi/rxguard/internal/app"
	"github.com/Khatchi/rxguard/internal/config"
	"github.com/Khatchi/rxguard/internal/domain/auth"
	"github.com/Khatchi/rxguard/internal/infra/observability"
	"github.com/Khatchi/rxguard/internal/infra/postgres"
	redisinfra "github.com/Khatchi/rxguard/internal/infra/redis"
	httpapi "github.com/Khatchi/rxguard/internal/transport/http"
	"github.com/redis/go-redis/v9"
)

type redisPinger struct{ client *redis.Client }

// version is stamped at build time via -ldflags="-X main.version=<tag>".
var version = "dev"

func (p redisPinger) Ping(ctx context.Context) error {
	return p.client.Ping(ctx).Err()
}

func main() {
	bootstrapLogger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(bootstrapLogger)

	if err := run(); err != nil {
		slog.Default().Error("rxguard-api exited with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.LoadAPI()
	if err != nil {
		return fmt.Errorf("configuration error: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	slog.SetDefault(logger)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := postgres.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("postgres connection failed: %w", err)
	}
	defer pool.Close()

	checkers := []httpapi.ReadinessChecker{pool}
	var cache app.Cache
	var limiter httpapi.Limiter

	if cfg.RedisURL != "" {
		if opt, err := redis.ParseURL(cfg.RedisURL); err == nil {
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
	} else {
		logger.Info("redis explicitly disabled via REDIS_URL=disabled; running without cache/ratelimit")
	}

	rlCfg := httpapi.RateLimitConfig{
		Limits: map[auth.Tier]int{
			auth.TierFree:       cfg.RateLimitFree,
			auth.TierDeveloper:  cfg.RateLimitDeveloper,
			auth.TierEnterprise: cfg.RateLimitEnterprise,
		},
		Window: cfg.RateLimitWindow,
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

	// Periodically refresh dataset freshness & catalog coverage Prometheus gauges.
	refreshMetrics := func(pollCtx context.Context) {
		qCtx, qCancel := context.WithTimeout(pollCtx, 5*time.Second)
		defer qCancel()
		snap, err := svc.GetDatasetMetrics(qCtx)
		if err != nil {
			logger.Debug("dataset metrics refresh skipped", "error", err)
			return
		}
		promMetrics.RecordDatasetSnapshot(
			snap.AgeSeconds,
			snap.DrugsTotal,
			snap.ProductsTotal,
			snap.ScreenedSubstancesTotal,
			snap.CatalogOnlySubstancesTotal,
		)
	}
	refreshMetrics(ctx)

	router := httpapi.NewRouter(svc, logger, httpapi.RouterOptions{
		Readiness:          checkers,
		KeyStore:           keyStore,
		RateLimiter:        limiter,
		RateLimitCfg:       rlCfg,
		Metrics:            promMetrics,
		CORSAllowedOrigins: cfg.CORSAllowedOrigins,
		Version:            version,
		EnableTracing:      true,
		DisableAuth:        cfg.AuthDisabled,
	})

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("rxguard-api listening", "addr", srv.Addr, "env", cfg.Env, "version", version, "auth_enabled", !cfg.AuthDisabled)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-sigCtx.Done():
				return
			case <-ticker.C:
				refreshMetrics(sigCtx)
			}
		}
	}()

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
