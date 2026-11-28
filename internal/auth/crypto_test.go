package auth

import "testing"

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
