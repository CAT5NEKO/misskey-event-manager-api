package auth

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestNewTokenCryptoEmptyKey(t *testing.T) {
	tc, err := NewTokenCrypto("")
	if err == nil {
		t.Fatal("NewTokenCrypto(\"\") returned nil error")
	}
	if tc != nil {
		t.Fatal("NewTokenCrypto(\"\") returned non-nil TokenCrypto")
	}
}

func TestTokenCryptoRoundTrip(t *testing.T) {
	keys := []struct {
		name string
		key  string
	}{
		{"16-char key", "0123456789abcdef"},
		{"32-char key", "0123456789abcdef0123456789abcdef"},
		{"longer key truncated", "0123456789abcdef0123456789abcdef-extra"},
	}

	for _, k := range keys {
		k := k
		t.Run(k.name, func(t *testing.T) {
			tc, err := NewTokenCrypto(k.key)
			if err != nil {
				t.Fatalf("NewTokenCrypto: %v", err)
			}

			plaintext := "hello, miSchedule! 🎉"
			encrypted, err := tc.Encrypt(plaintext)
			if err != nil {
				t.Fatalf("Encrypt: %v", err)
			}
			if encrypted == plaintext {
				t.Fatal("Encrypt returned plaintext unchanged")
			}

			decrypted, err := tc.Decrypt(encrypted)
			if err != nil {
				t.Fatalf("Decrypt: %v", err)
			}
			if decrypted != plaintext {
				t.Fatalf("Decrypt = %q, want %q", decrypted, plaintext)
			}
		})
	}
}

func TestTokenCryptoDifferentKeyFails(t *testing.T) {
	tc1, err := NewTokenCrypto("0123456789abcdef")
	if err != nil {
		t.Fatalf("NewTokenCrypto tc1: %v", err)
	}
	tc2, err := NewTokenCrypto("fedcba9876543210")
	if err != nil {
		t.Fatalf("NewTokenCrypto tc2: %v", err)
	}

	encrypted, err := tc1.Encrypt("secret")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	if decrypted, err := tc2.Decrypt(encrypted); err == nil {
		t.Fatalf("Decrypt with different key succeeded, got %q", decrypted)
	}
}

func TestTokenCryptoInvalidCiphertext(t *testing.T) {
	tc, err := NewTokenCrypto("0123456789abcdef")
	if err != nil {
		t.Fatalf("NewTokenCrypto: %v", err)
	}

	if _, err := tc.Decrypt("not-valid-base64!!!"); err == nil {
		t.Fatal("Decrypt accepted invalid base64")
	}
	if _, err := tc.Decrypt("c2hvcnQ="); err == nil {
		t.Fatal("Decrypt accepted ciphertext that is too short")
	}
}

func TestTokenCryptoKeyDerivationInterop(t *testing.T) {
	// Short keys are zero-padded to 32 bytes (crypto.go:22-25).
	short, err := NewTokenCrypto("0123456789abcdef")
	if err != nil {
		t.Fatalf("NewTokenCrypto short: %v", err)
	}
	padded, err := NewTokenCrypto("0123456789abcdef" + strings.Repeat("\x00", 16))
	if err != nil {
		t.Fatalf("NewTokenCrypto padded: %v", err)
	}
	ct, err := short.Encrypt("x")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if got, err := padded.Decrypt(ct); err != nil || got != "x" {
		t.Fatalf("padded-key decrypt = %q, %v; want x", got, err)
	}

	// Keys longer than 32 bytes are truncated to the first 32 (crypto.go:26-28).
	long, err := NewTokenCrypto("0123456789abcdef0123456789abcdef-extra")
	if err != nil {
		t.Fatalf("NewTokenCrypto long: %v", err)
	}
	first32, err := NewTokenCrypto("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewTokenCrypto first32: %v", err)
	}
	ct2, err := long.Encrypt("y")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if got, err := first32.Decrypt(ct2); err != nil || got != "y" {
		t.Fatalf("truncated-key decrypt = %q, %v; want y", got, err)
	}
}

func TestTokenCryptoRandomNonce(t *testing.T) {
	tc, err := NewTokenCrypto("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewTokenCrypto: %v", err)
	}
	c1, err := tc.Encrypt("same-plaintext")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	c2, err := tc.Encrypt("same-plaintext")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if c1 == c2 {
		t.Fatal("ciphertexts are identical for same plaintext; nonce is not random")
	}
	for _, c := range []string{c1, c2} {
		if got, err := tc.Decrypt(c); err != nil || got != "same-plaintext" {
			t.Fatalf("Decrypt = %q, %v", got, err)
		}
	}
}

func TestTokenCryptoTamperDetection(t *testing.T) {
	tc, err := NewTokenCrypto("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewTokenCrypto: %v", err)
	}
	ct, err := tc.Encrypt("tamper-me")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(ct)
	if err != nil {
		t.Fatalf("DecodeString: %v", err)
	}
	raw[len(raw)-1] ^= 0xFF
	tampered := base64.StdEncoding.EncodeToString(raw)
	if _, err := tc.Decrypt(tampered); err == nil {
		t.Fatal("tampered ciphertext decrypted without error (auth tag not enforced)")
	}
}
