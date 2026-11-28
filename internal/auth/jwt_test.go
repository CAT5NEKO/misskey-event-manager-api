package auth

import (
	"errors"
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

	last := access[len(access)-1]
	replacement := byte('A')
	if last == replacement {
		replacement = 'B'
	}
	tampered := access[:len(access)-1] + string(replacement)

	if _, err := m.ValidateAccessToken(tampered); err == nil {
		t.Fatal("tampered token validated successfully")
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

func TestJWTErrorsAreDistinct(t *testing.T) {
	if ErrTokenReuse == nil {
		t.Fatal("ErrTokenReuse must not be nil")
	}
	others := []error{ErrInvalidToken, ErrExpiredToken, ErrUserInactive}
	for _, other := range others {
		if ErrTokenReuse == other {
			t.Fatalf("ErrTokenReuse should be distinct from %v", other)
		}
		if errors.Is(ErrTokenReuse, other) {
			t.Fatalf("ErrTokenReuse should not wrap %v", other)
		}
	}
}
