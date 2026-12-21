package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Khatchi/rxguard/internal/domain/auth"
	"github.com/Khatchi/rxguard/internal/infra/postgres/sqlcgen"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrKeyNotFound = errors.New("api key not found")

type StoredKey struct {
	KeyID     uuid.UUID
	KeyPrefix string
	KeyHash   []byte
	OwnerName string
	Tier      auth.Tier
}

// KeyLookup is a small consumer-owned interface for verifying active API keys.
type KeyLookup interface {
	LookupActiveKey(ctx context.Context, prefix string) (StoredKey, error)
}

type PostgresKeyStore struct {
	q *sqlcgen.Queries
}

func NewPostgresKeyStore(pool *pgxpool.Pool) *PostgresKeyStore {
	return &PostgresKeyStore{q: sqlcgen.New(pool)}
}

func (s *PostgresKeyStore) LookupActiveKey(ctx context.Context, prefix string) (StoredKey, error) {
	row, err := s.q.GetActiveAPIKeyByPrefix(ctx, prefix)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return StoredKey{}, ErrKeyNotFound
		}
		return StoredKey{}, err
	}
	tier, err := auth.ParseTier(row.Tier)
	if err != nil {
		tier = auth.TierFree
	}
	return StoredKey{
		KeyID:     row.KeyID,
		KeyPrefix: row.KeyPrefix,
		KeyHash:   row.KeyHash,
		OwnerName: row.OwnerName,
		Tier:      tier,
	}, nil
}

// APIKeyAuth enforces SHA-256 API key authentication via X-API-Key or Authorization: Bearer.
// Must be mounted BEFORE RateLimit so downstream middleware receives the authenticated Principal.
func APIKeyAuth(store KeyLookup, logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rawKey := extractAPIKey(r)
			if rawKey == "" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="rxguard"`)
				writeProblem(w, r, http.StatusUnauthorized, "missing-api-key", "Unauthorized", "Provide a valid API key via the X-API-Key header or Authorization: Bearer token.")
				return
			}

			prefix, err := auth.ExtractPrefix(rawKey)
			if err != nil {
				writeProblem(w, r, http.StatusUnauthorized, "invalid-api-key", "Unauthorized", "API key is invalid or malformed.")
				return
			}

			stored, err := store.LookupActiveKey(r.Context(), prefix)
			if err != nil {
				if errors.Is(err, ErrKeyNotFound) {
					writeProblem(w, r, http.StatusUnauthorized, "invalid-api-key", "Unauthorized", "API key is invalid or revoked.")
					return
				}
				logger.Error("api_key_lookup_failed", "request_id", middleware.GetReqID(r.Context()), "error", err)
				writeProblem(w, r, http.StatusInternalServerError, "auth-unavailable", "Authentication Unavailable", "Unable to verify credentials at this time.")
				return
			}

			if !auth.VerifyHash(rawKey, stored.KeyHash) {
				writeProblem(w, r, http.StatusUnauthorized, "invalid-api-key", "Unauthorized", "API key is invalid or revoked.")
				return
			}

			principal := auth.Principal{
				KeyID:     stored.KeyID,
				KeyPrefix: stored.KeyPrefix,
				OwnerName: stored.OwnerName,
				Tier:      stored.Tier,
			}
			next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), principal)))
		})
	}
}

func extractAPIKey(r *http.Request) string {
	if k := strings.TrimSpace(r.Header.Get("X-API-Key")); k != "" {
		return k
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(authz) > 7 && strings.EqualFold(authz[:7], "Bearer ") {
		return strings.TrimSpace(authz[7:])
	}
	return ""
}
