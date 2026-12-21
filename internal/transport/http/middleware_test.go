package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Khatchi/rxguard/internal/domain/auth"
	redisinfra "github.com/Khatchi/rxguard/internal/infra/redis"
	"github.com/go-chi/chi/v5"
)

type memKeyStore struct {
	keys map[string]StoredKey
}

func (m *memKeyStore) LookupActiveKey(_ context.Context, prefix string) (StoredKey, error) {
	k, ok := m.keys[prefix]
	if !ok {
		return StoredKey{}, ErrKeyNotFound
	}
	return k, nil
}

type memLimiter struct {
	mu     sync.Mutex
	counts map[string]int
}

func (m *memLimiter) Allow(_ context.Context, subject string, limit int, window time.Duration) (redisinfra.RateLimitResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.counts == nil {
		m.counts = map[string]int{}
	}
	m.counts[subject]++
	c := m.counts[subject]
	rem := limit - c
	if rem < 0 {
		rem = 0
	}
	allowed := c <= limit
	var retry int64
	if !allowed {
		retry = int64(window.Seconds())
	}
	return redisinfra.RateLimitResult{
		Allowed:           allowed,
		Limit:             limit,
		Remaining:         rem,
		ResetUnix:         time.Now().Add(window).Unix(),
		RetryAfterSeconds: retry,
	}, nil
}

func TestAuthBeforeRateLimit_AndTierEnforcement(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	devKey, err := auth.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	freeKey, err := auth.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}

	store := &memKeyStore{
		keys: map[string]StoredKey{
			devKey.KeyPrefix:  {KeyID: devKey.KeyID, KeyPrefix: devKey.KeyPrefix, KeyHash: devKey.Hash, OwnerName: "dev", Tier: auth.TierDeveloper},
			freeKey.KeyPrefix: {KeyID: freeKey.KeyID, KeyPrefix: freeKey.KeyPrefix, KeyHash: freeKey.Hash, OwnerName: "free", Tier: auth.TierFree},
		},
	}
	limiter := &memLimiter{}
	cfg := RateLimitConfig{
		Limits: map[auth.Tier]int{
			auth.TierFree:      2,
			auth.TierDeveloper: 10000,
		},
		Window: time.Hour,
	}

	r := chi.NewRouter()
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, "", map[string]string{"status": "ok"})
	})
	r.Route("/v1", func(r chi.Router) {
		r.Use(APIKeyAuth(store, logger))
		r.Use(RateLimit(limiter, cfg, logger))
		r.Get("/test", func(w http.ResponseWriter, r *http.Request) {
			writeCacheableJSON(w, r, http.StatusOK, "2026.12.21-test", map[string]string{"hello": "rxguard"})
		})
	})

	// 1. /healthz works without API key
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/healthz status = %d, want 200", rec.Code)
	}

	// 2. Missing key -> 401 RFC 9457
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/test", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing key status = %d, want 401", rec.Code)
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
		t.Fatalf("expected application/problem+json, got %q", rec.Header().Get("Content-Type"))
	}

	// 3. Valid developer key via Authorization: Bearer -> sees developer limit (10000), proving Auth ran BEFORE RateLimit!
	req := httptest.NewRequest(http.MethodGet, "/v1/test", nil)
	req.Header.Set("Authorization", "Bearer "+devKey.Plaintext)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dev key status = %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("X-RateLimit-Limit"); got != "10000" {
		t.Fatalf("X-RateLimit-Limit = %q, want 10000 (auth must run before rate limit)", got)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || !strings.HasPrefix(etag, `W/"2026.12.21-test-`) {
		t.Fatalf("unexpected ETag: %q", etag)
	}

	// 4. Conditional GET with matching If-None-Match -> 304 Not Modified
	req304 := httptest.NewRequest(http.MethodGet, "/v1/test", nil)
	req304.Header.Set("X-API-Key", devKey.Plaintext)
	req304.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req304)
	if rec.Code != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", rec.Code)
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("expected empty body on 304, got %d bytes", rec.Body.Len())
	}

	// 5. Free key (limit 2): requests 1 & 2 pass, request 3 -> 429 Too Many Requests + Retry-After
	for i := 1; i <= 3; i++ {
		fReq := httptest.NewRequest(http.MethodGet, "/v1/test", nil)
		fReq.Header.Set("X-API-Key", freeKey.Plaintext)
		rec = httptest.NewRecorder()
		r.ServeHTTP(rec, fReq)
		if i <= 2 && rec.Code != http.StatusOK {
			t.Fatalf("free request #%d status = %d, want 200", i, rec.Code)
		}
		if i == 3 {
			if rec.Code != http.StatusTooManyRequests {
				t.Fatalf("free request #3 status = %d, want 429", rec.Code)
			}
			if rec.Header().Get("Retry-After") == "" {
				t.Fatal("expected Retry-After header on 429")
			}
			var prob ProblemDetails
			if err := json.Unmarshal(rec.Body.Bytes(), &prob); err != nil || prob.Status != 429 {
				t.Fatalf("expected RFC 9457 429 problem body, got %s", rec.Body.String())
			}
		}
	}
}

func TestDecodeStrictJSON_RejectsUnknownFieldsAndTrailingData(t *testing.T) {
	type payload struct {
		WeightKg string `json:"weight_kg"`
	}

	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{name: "valid single object", body: `{"weight_kg":"70.5"}`, wantErr: false},
		{name: "unknown typo field rejected", body: `{"weight":"70.5"}`, wantErr: true},
		{name: "trailing JSON object rejected", body: `{"weight_kg":"70.5"}{"extra":1}`, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			var dst payload
			err := decodeStrictJSON(rec, req, 1024, &dst)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for body %s, got nil", tc.body)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for body %s: %v", tc.body, err)
			}
		})
	}
}
