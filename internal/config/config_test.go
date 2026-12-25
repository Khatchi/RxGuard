package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

const testDBURL = "postgres://localhost:5439/rxguard?sslmode=disable"

func clearConfigEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"PORT", "ENV", "LOG_LEVEL", "DATABASE_URL", "REDIS_URL",
		"AUTH_DISABLED", "CORS_ALLOWED_ORIGINS", "RATE_LIMIT_FREE",
		"RATE_LIMIT_DEVELOPER", "RATE_LIMIT_ENTERPRISE", "RATE_LIMIT_WINDOW_SECONDS",
	}
	for _, k := range keys {
		t.Setenv(k, "")
	}
}

func TestLoadAPI_Defaults(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("DATABASE_URL", testDBURL)

	cfg, err := LoadAPI()
	if err != nil {
		t.Fatalf("LoadAPI() unexpected error: %v", err)
	}
	if cfg.Port != 8080 || cfg.Addr() != ":8080" {
		t.Fatalf("Port/Addr = %d / %q, want 8080 / :8080", cfg.Port, cfg.Addr())
	}
	if cfg.Env != EnvDevelopment {
		t.Fatalf("Env = %q, want %q", cfg.Env, EnvDevelopment)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Fatalf("LogLevel = %v, want %v", cfg.LogLevel, slog.LevelInfo)
	}
	if cfg.RedisURL != "redis://localhost:6380/0" {
		t.Fatalf("RedisURL = %q, want default", cfg.RedisURL)
	}
	if cfg.AuthDisabled {
		t.Fatal("AuthDisabled = true, want false")
	}
	if cfg.RateLimitFree != 100 || cfg.RateLimitDeveloper != 10000 || cfg.RateLimitEnterprise != 100000 {
		t.Fatalf("unexpected default rate limits: %+v", cfg)
	}
	if cfg.RateLimitWindow != time.Hour {
		t.Fatalf("RateLimitWindow = %v, want 1h", cfg.RateLimitWindow)
	}
}

func TestLoadAPI_Overrides(t *testing.T) {
	clearConfigEnv(t)
	t.Setenv("DATABASE_URL", "postgresql://db.internal:5432/rxguard")
	t.Setenv("PORT", "9090")
	t.Setenv("ENV", "staging")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("REDIS_URL", "disabled")
	t.Setenv("AUTH_DISABLED", "true")
	t.Setenv("CORS_ALLOWED_ORIGINS", "https://app.example.com, http://localhost:3000/")
	t.Setenv("RATE_LIMIT_FREE", "50")
	t.Setenv("RATE_LIMIT_DEVELOPER", "5000")
	t.Setenv("RATE_LIMIT_ENTERPRISE", "50000")
	t.Setenv("RATE_LIMIT_WINDOW_SECONDS", "60")

	cfg, err := LoadAPI()
	if err != nil {
		t.Fatalf("LoadAPI() unexpected error: %v", err)
	}
	if cfg.Port != 9090 || cfg.Env != EnvStaging || cfg.LogLevel != slog.LevelDebug || cfg.RedisURL != "" {
		t.Fatalf("unexpected overrides: %+v", cfg)
	}
	if len(cfg.CORSAllowedOrigins) != 2 || cfg.CORSAllowedOrigins[0] != "https://app.example.com" || cfg.CORSAllowedOrigins[1] != "http://localhost:3000" {
		t.Fatalf("unexpected CORSAllowedOrigins: %+v", cfg.CORSAllowedOrigins)
	}
	if !cfg.AuthDisabled || cfg.RateLimitFree != 50 || cfg.RateLimitWindow != time.Minute {
		t.Fatalf("unexpected auth/rate-limit overrides: %+v", cfg)
	}
}

func TestLoadAPI_ValidationErrors(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{
			name:    "missing DATABASE_URL",
			env:     map[string]string{"DATABASE_URL": ""},
			wantErr: "DATABASE_URL",
		},
		{
			name:    "invalid DATABASE_URL scheme",
			env:     map[string]string{"DATABASE_URL": "mysql://localhost:3306/db"},
			wantErr: "DATABASE_URL",
		},
		{
			name:    "non-numeric PORT",
			env:     map[string]string{"PORT": "abc"},
			wantErr: "PORT",
		},
		{
			name:    "out-of-range PORT",
			env:     map[string]string{"PORT": "70000"},
			wantErr: "PORT",
		},
		{
			name:    "invalid ENV",
			env:     map[string]string{"ENV": "prod"},
			wantErr: "ENV",
		},
		{
			name:    "invalid LOG_LEVEL",
			env:     map[string]string{"LOG_LEVEL": "trace"},
			wantErr: "LOG_LEVEL",
		},
		{
			name:    "invalid REDIS_URL",
			env:     map[string]string{"REDIS_URL": "http://localhost:6380"},
			wantErr: "REDIS_URL",
		},
		{
			name:    "invalid AUTH_DISABLED",
			env:     map[string]string{"AUTH_DISABLED": "maybe"},
			wantErr: "AUTH_DISABLED",
		},
		{
			name:    "production auth guardrail",
			env:     map[string]string{"ENV": "production", "AUTH_DISABLED": "true"},
			wantErr: "production",
		},
		{
			name:    "non-positive RATE_LIMIT_FREE",
			env:     map[string]string{"RATE_LIMIT_FREE": "0"},
			wantErr: "RATE_LIMIT_FREE",
		},
		{
			name:    "non-numeric RATE_LIMIT_DEVELOPER",
			env:     map[string]string{"RATE_LIMIT_DEVELOPER": "fast"},
			wantErr: "RATE_LIMIT_DEVELOPER",
		},
		{
			name:    "negative RATE_LIMIT_WINDOW_SECONDS",
			env:     map[string]string{"RATE_LIMIT_WINDOW_SECONDS": "-10"},
			wantErr: "RATE_LIMIT_WINDOW_SECONDS",
		},
		{
			name:    "invalid CORS origin with path",
			env:     map[string]string{"CORS_ALLOWED_ORIGINS": "https://app.example.com/api"},
			wantErr: "CORS_ALLOWED_ORIGINS",
		},
		{
			name:    "invalid CORS origin scheme",
			env:     map[string]string{"CORS_ALLOWED_ORIGINS": "ftp://example.com"},
			wantErr: "CORS_ALLOWED_ORIGINS",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv("DATABASE_URL", testDBURL)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}

			_, err := LoadAPI()
			if err == nil {
				t.Fatalf("LoadAPI() succeeded, want error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("LoadAPI() error = %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}
