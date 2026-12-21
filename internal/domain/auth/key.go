package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const KeyTag = "rxg_live"

var (
	ErrMalformedKey = errors.New("malformed API key")
	ErrInvalidTier  = errors.New("tier must be free, developer, or enterprise")
)

type Tier string

const (
	TierFree       Tier = "free"
	TierDeveloper  Tier = "developer"
	TierEnterprise Tier = "enterprise"
)

func ParseTier(raw string) (Tier, error) {
	switch Tier(strings.ToLower(strings.TrimSpace(raw))) {
	case TierFree:
		return TierFree, nil
	case TierDeveloper:
		return TierDeveloper, nil
	case TierEnterprise:
		return TierEnterprise, nil
	default:
		return "", ErrInvalidTier
	}
}

type Principal struct {
	KeyID     uuid.UUID
	KeyPrefix string
	OwnerName string
	Tier      Tier
}

type GeneratedKey struct {
	KeyID     uuid.UUID
	KeyPrefix string // e.g. rxg_live_a1b2c3d4
	Plaintext string // e.g. rxg_live_a1b2c3d4_<32-hex-secret> (displayed once)
	Hash      []byte // SHA-256 of Plaintext
}

// GenerateKey creates a cryptographically random API key and its SHA-256 hash.
func GenerateKey() (*GeneratedKey, error) {
	prefixBytes := make([]byte, 4)  // 8 hex chars
	secretBytes := make([]byte, 16) // 32 hex chars (128 bits entropy)
	if _, err := rand.Read(prefixBytes); err != nil {
		return nil, fmt.Errorf("generate key prefix: %w", err)
	}
	if _, err := rand.Read(secretBytes); err != nil {
		return nil, fmt.Errorf("generate key secret: %w", err)
	}

	prefix := fmt.Sprintf("%s_%s", KeyTag, hex.EncodeToString(prefixBytes))
	plaintext := fmt.Sprintf("%s_%s", prefix, hex.EncodeToString(secretBytes))
	return &GeneratedKey{
		KeyID:     uuid.New(),
		KeyPrefix: prefix,
		Plaintext: plaintext,
		Hash:      HashKey(plaintext),
	}, nil
}

// ExtractPrefix validates key format and returns the lookup prefix (rxg_live_<8hex>).
func ExtractPrefix(rawKey string) (string, error) {
	k := strings.TrimSpace(rawKey)
	parts := strings.Split(k, "_")
	// Expected: ["rxg", "live", "<8-hex>", "<32-hex>"]
	if len(parts) != 4 || parts[0] != "rxg" || parts[1] != "live" {
		return "", ErrMalformedKey
	}
	if len(parts[2]) != 8 || len(parts[3]) != 32 {
		return "", ErrMalformedKey
	}
	if _, err := hex.DecodeString(parts[2]); err != nil {
		return "", ErrMalformedKey
	}
	if _, err := hex.DecodeString(parts[3]); err != nil {
		return "", ErrMalformedKey
	}
	return parts[0] + "_" + parts[1] + "_" + parts[2], nil
}

// HashKey computes SHA-256 of the full plaintext key.
func HashKey(rawKey string) []byte {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawKey)))
	return sum[:]
}

// VerifyHash compares SHA-256(rawKey) against expectedHash in constant time.
func VerifyHash(rawKey string, expectedHash []byte) bool {
	if len(expectedHash) != sha256.Size {
		return false
	}
	actual := HashKey(rawKey)
	return subtle.ConstantTimeCompare(actual, expectedHash) == 1
}

type principalCtxKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalCtxKey{}, p)
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalCtxKey{}).(Principal)
	return p, ok
}
