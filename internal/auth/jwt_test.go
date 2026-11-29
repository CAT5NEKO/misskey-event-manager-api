package auth

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"miSchedule/internal/model"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	testAccessSecret  = "test-access-secret"
	testRefreshSecret = "test-refresh-secret"
)

func testUser() model.User {
	return model.User{
		ID:      uuid.New(),
		IsAdmin: true,
	}
}

func TestJWTGenerateAndValidate(t *testing.T) {
	m := NewJWTManager(testAccessSecret, testRefreshSecret)
	user := testUser()

	access, err := m.GenerateAccessToken(user)
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}
	refresh, err := m.GenerateRefreshToken(user.ID, "hash", "family")
	if err != nil {
		t.Fatalf("GenerateRefreshToken: %v", err)
	}

	t.Run("access token validates as access", func(t *testing.T) {
		claims, err := m.ValidateAccessToken(access)
		if err != nil {
			t.Fatalf("ValidateAccessToken: %v", err)
		}
		if claims.UserID != user.ID.String() {
			t.Fatalf("UserID = %q, want %q", claims.UserID, user.ID.String())
		}
		if claims.TokenType != "access" {
			t.Fatalf("TokenType = %q, want access", claims.TokenType)
		}
		if !claims.IsAdmin {
			t.Fatal("IsAdmin = false, want true")
		}
		if claims.Issuer != "miSchedule" {
			t.Errorf("Issuer = %q", claims.Issuer)
		}
		if len(claims.Audience) != 1 || claims.Audience[0] != "miSchedule" {
			t.Errorf("Audience = %v", claims.Audience)
		}
		if claims.Subject != user.ID.String() {
			t.Errorf("Subject = %q", claims.Subject)
		}
		if claims.ExpiresAt == nil {
			t.Fatal("ExpiresAt must be set")
		}
		if d := time.Until(claims.ExpiresAt.Time); d <= 50*time.Minute || d > 61*time.Minute {
			t.Errorf("access token TTL = %v, want ~1h", d)
		}
	})

	t.Run("refresh token validates as refresh", func(t *testing.T) {
		claims, err := m.ValidateRefreshToken(refresh)
		if err != nil {
			t.Fatalf("ValidateRefreshToken: %v", err)
		}
		if claims.UserID != user.ID.String() {
			t.Fatalf("UserID = %q, want %q", claims.UserID, user.ID.String())
		}
		if claims.TokenType != "refresh" {
			t.Fatalf("TokenType = %q, want refresh", claims.TokenType)
		}
		if claims.TokenHash != "hash" {
			t.Errorf("TokenHash = %q, want hash", claims.TokenHash)
		}
		if claims.FamilyID != "family" {
			t.Errorf("FamilyID = %q, want family", claims.FamilyID)
		}
		if claims.ExpiresAt == nil {
			t.Fatal("ExpiresAt must be set")
		}
		if d := time.Until(claims.ExpiresAt.Time); d <= 6*24*time.Hour || d > 8*24*time.Hour {
			t.Errorf("refresh token TTL = %v, want ~7d", d)
		}
	})

	t.Run("refresh token does not validate as access (different secret)", func(t *testing.T) {
		if _, err := m.ValidateAccessToken(refresh); err == nil {
			t.Fatal("refresh token validated as access token")
		}
	})

	t.Run("access token does not validate as refresh (different secret)", func(t *testing.T) {
		if _, err := m.ValidateRefreshToken(access); err == nil {
			t.Fatal("access token validated as refresh token")
		}
	})

	t.Run("type separation with shared secret", func(t *testing.T) {
		shared := NewJWTManager("shared-secret", "shared-secret")
		a, err := shared.GenerateAccessToken(user)
		if err != nil {
			t.Fatalf("GenerateAccessToken: %v", err)
		}
		r, err := shared.GenerateRefreshToken(user.ID, "hash", "family")
		if err != nil {
			t.Fatalf("GenerateRefreshToken: %v", err)
		}
		if _, err := shared.ValidateAccessToken(r); err == nil {
			t.Fatal("refresh token validated as access token despite shared secret")
		}
		if _, err := shared.ValidateRefreshToken(a); err == nil {
			t.Fatal("access token validated as refresh token despite shared secret")
		}
	})
}

func TestJWTRejectsTamperedToken(t *testing.T) {
	m := NewJWTManager(testAccessSecret, testRefreshSecret)
	access, err := m.GenerateAccessToken(testUser())
	if err != nil {
		t.Fatalf("GenerateAccessToken: %v", err)
	}
	parts := strings.Split(access, ".")
	if len(parts) != 3 {
		t.Fatalf("token has %d parts, want 3", len(parts))
	}

	t.Run("signature bit flip", func(t *testing.T) {
		sig, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			t.Fatalf("decode signature: %v", err)
		}
		sig[0] ^= 0xFF
		tampered := parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(sig)
		if _, err := m.ValidateAccessToken(tampered); err == nil {
			t.Fatal("signature-tampered token validated")
		} else if !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("error = %v, want ErrInvalidToken", err)
		}
	})

	t.Run("payload bit flip", func(t *testing.T) {
		payload, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		payload[0] ^= 0xFF
		tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString(payload) + "." + parts[2]
		if _, err := m.ValidateAccessToken(tampered); err == nil {
			t.Fatal("payload-tampered token validated")
		}
	})
}

func TestJWTRejectsWrongIssuerOrAudience(t *testing.T) {
	m := NewJWTManager(testAccessSecret, testRefreshSecret)
	uid := uuid.New()

	build := func(issuer string, audience jwt.ClaimStrings) string {
		claims := AccessClaims{
			UserID:    uid.String(),
			TokenType: "access",
			RegisteredClaims: jwt.RegisteredClaims{
				Issuer:    issuer,
				Subject:   uid.String(),
				Audience:  audience,
				IssuedAt:  jwt.NewNumericDate(time.Now()),
				ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			},
		}
		tok, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testAccessSecret))
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		return tok
	}

	if _, err := m.ValidateAccessToken(build("other", jwt.ClaimStrings{"miSchedule"})); err == nil {
		t.Error("wrong issuer accepted")
	}
	if _, err := m.ValidateAccessToken(build("miSchedule", jwt.ClaimStrings{"other"})); err == nil {
		t.Error("wrong audience accepted")
	}
}

func TestHashTokenKnownVector(t *testing.T) {
	if got, want := HashToken("abc"), "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"; got != want {
		t.Errorf("HashToken(abc) = %q, want %q", got, want)
	}
}

func TestJWTRejectsExpiredToken(t *testing.T) {
	m := NewJWTManager(testAccessSecret, testRefreshSecret)
	uid := uuid.New()

	claims := AccessClaims{
		UserID:    uid.String(),
		TokenType: "access",
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "miSchedule",
			Subject:   uid.String(),
			Audience:  jwt.ClaimStrings{"miSchedule"},
			IssuedAt:  jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-1 * time.Hour)),
		},
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	expired, err := token.SignedString([]byte(testAccessSecret))
	if err != nil {
		t.Fatalf("SignedString: %v", err)
	}

	if _, err := m.ValidateAccessToken(expired); err == nil {
		t.Fatal("expired token validated successfully")
	} else if !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("ValidateAccessToken error = %v, want ErrInvalidToken", err)
	}
}
