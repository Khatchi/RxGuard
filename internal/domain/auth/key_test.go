package auth

import (
	"context"
	"testing"
)

func TestGenerateExtractAndVerifyKey(t *testing.T) {
	gk, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey error: %v", err)
	}

	prefix, err := ExtractPrefix(gk.Plaintext)
	if err != nil {
		t.Fatalf("ExtractPrefix(%q) error: %v", gk.Plaintext, err)
	}
	if prefix != gk.KeyPrefix {
		t.Fatalf("prefix = %q, want %q", prefix, gk.KeyPrefix)
	}

	if !VerifyHash(gk.Plaintext, gk.Hash) {
		t.Fatal("VerifyHash returned false for valid key")
	}
	if VerifyHash(gk.Plaintext+"x", gk.Hash) {
		t.Fatal("VerifyHash returned true for tampered key")
	}
	if VerifyHash(gk.Plaintext, []byte("short")) {
		t.Fatal("VerifyHash returned true for invalid hash length")
	}
}

func TestExtractPrefix_InvalidFormats(t *testing.T) {
	invalid := []string{
		"",
		"not-a-key",
		"rxg_test_a1b2c3d4_00112233445566778899aabbccddeeff",
		"rxg_live_short_00112233445566778899aabbccddeeff",
		"rxg_live_zzzzzzzz_00112233445566778899aabbccddeeff",
		"rxg_live_a1b2c3d4_tooshort",
	}
	for _, k := range invalid {
		if _, err := ExtractPrefix(k); err == nil {
			t.Errorf("expected error for malformed key %q", k)
		}
	}
}

func TestPrincipalContext(t *testing.T) {
	ctx := context.Background()
	if _, ok := PrincipalFromContext(ctx); ok {
		t.Fatal("expected no principal on empty context")
	}
	want := Principal{KeyPrefix: "rxg_live_a1b2c3d4", OwnerName: "dev", Tier: TierDeveloper}
	got, ok := PrincipalFromContext(WithPrincipal(ctx, want))
	if !ok || got.Tier != TierDeveloper || got.KeyPrefix != want.KeyPrefix {
		t.Fatalf("PrincipalFromContext = (%+v, %v), want (%+v, true)", got, ok, want)
	}
}
