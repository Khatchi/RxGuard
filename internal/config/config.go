package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Env string

const (
	EnvDevelopment Env = "development"
	EnvStaging     Env = "staging"
	EnvProduction  Env = "production"
)

type APIConfig struct {
	Port                int
	Env                 Env
	LogLevel            slog.Level
	DatabaseURL         string
	RedisURL            string
	AuthDisabled        bool
	CORSAllowedOrigins  []string
	RateLimitFree       int
	RateLimitDeveloper  int
	RateLimitEnterprise int
	RateLimitWindow     time.Duration
}

func (c APIConfig) Addr() string {
	return fmt.Sprintf(":%d", c.Port)
}

// LoadAPI parses and validates environment configuration for cmd/api, failing fast on invalid values.
func LoadAPI() (APIConfig, error) {
	dbURL, err := LoadDatabaseURL()
	if err != nil {
		return APIConfig{}, err
	}

	port, err := parsePort("PORT", 8080)
	if err != nil {
		return APIConfig{}, err
	}

	env, err := parseEnv("ENV", EnvDevelopment)
	if err != nil {
		return APIConfig{}, err
	}

	logLevel, err := parseLogLevel("LOG_LEVEL", slog.LevelInfo)
	if err != nil {
		return APIConfig{}, err
	}

	redisURL, err := parseRedisURL("REDIS_URL", "redis://localhost:6380/0")
	if err != nil {
		return APIConfig{}, err
	}

	authDisabled, err := parseBool("AUTH_DISABLED", false)
	if err != nil {
		return APIConfig{}, err
	}

	// Refuse running unauthenticated in production even if misconfigured.
	if env == EnvProduction && authDisabled {
		return APIConfig{}, errors.New("auth cannot be disabled when ENV=production")
	}

	corsOrigins, err := parseCORSOrigins("CORS_ALLOWED_ORIGINS")
	if err != nil {
		return APIConfig{}, err
	}

	rlFree, err := parsePositiveInt("RATE_LIMIT_FREE", 100)
	if err != nil {
		return APIConfig{}, err
	}
	rlDev, err := parsePositiveInt("RATE_LIMIT_DEVELOPER", 10000)
	if err != nil {
		return APIConfig{}, err
	}
	rlEnt, err := parsePositiveInt("RATE_LIMIT_ENTERPRISE", 100000)
	if err != nil {
		return APIConfig{}, err
	}
	rlWindowSecs, err := parsePositiveInt("RATE_LIMIT_WINDOW_SECONDS", 3600)
	if err != nil {
		return APIConfig{}, err
	}

	return APIConfig{
		Port:                port,
		Env:                 env,
		LogLevel:            logLevel,
		DatabaseURL:         dbURL,
		RedisURL:            redisURL,
		AuthDisabled:        authDisabled,
		CORSAllowedOrigins:  corsOrigins,
		RateLimitFree:       rlFree,
		RateLimitDeveloper:  rlDev,
		RateLimitEnterprise: rlEnt,
		RateLimitWindow:     time.Duration(rlWindowSecs) * time.Second,
	}, nil
}

// LoadDatabaseURL parses and validates the required PostgreSQL connection URL.
func LoadDatabaseURL() (string, error) {
	raw := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if raw == "" {
		return "", errors.New("missing required DATABASE_URL")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return "", errors.New("invalid DATABASE_URL: must be a valid postgres or postgresql URL")
	}
	return raw, nil
}

func parsePort(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("invalid %s %q: must be an integer between 1 and 65535", key, raw)
	}
	return n, nil
}

func parseEnv(key string, fallback Env) (Env, error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if raw == "" {
		return fallback, nil
	}
	switch Env(raw) {
	case EnvDevelopment, EnvStaging, EnvProduction:
		return Env(raw), nil
	default:
		return "", fmt.Errorf("invalid %s %q: must be development, staging, or production", key, raw)
	}
}

func parseLogLevel(key string, fallback slog.Level) (slog.Level, error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if raw == "" {
		return fallback, nil
	}
	switch raw {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("invalid %s %q: must be debug, info, warn, or error", key, raw)
	}
}

func parseRedisURL(key, fallback string) (string, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	if strings.EqualFold(raw, "disabled") || strings.EqualFold(raw, "none") {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "redis" && u.Scheme != "rediss") || u.Host == "" {
		return "", fmt.Errorf("invalid %s: must be a valid redis/rediss URL or disabled", key)
	}
	return raw, nil
}

// parseCORSOrigins validates comma-separated HTTP(S) origins (or wildcard "*").
func parseCORSOrigins(key string) ([]string, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil, nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		origin := strings.TrimSpace(part)
		if origin == "" {
			continue
		}
		if origin == "*" {
			out = append(out, "*")
			continue
		}
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("invalid %s entry %q: must be * or an http(s) origin without path/query", key, origin)
		}
		out = append(out, u.Scheme+"://"+u.Host)
	}
	return out, nil
}

func parseBool(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("invalid %s %q: must be a boolean", key, raw)
	}
	return v, nil
}

func parsePositiveInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid %s %q: must be a positive integer", key, raw)
	}
	return n, nil
}
