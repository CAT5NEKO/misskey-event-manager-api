package auth

import (
	"testing"
	"time"
)

func TestCSRFValidateCorrectTokenIsSingleUse(t *testing.T) {
	store := NewCSRFStore()
	const session = "session-1"

	token := store.Generate(session)
	if token == "" {
		t.Fatal("Generate returned empty token")
	}
	if !store.Validate(session, token) {
		t.Fatal("Validate returned false for correct token")
	}
	if store.Validate(session, token) {
		t.Fatal("second Validate returned true; token should be single-use")
	}
}

func TestCSRFWrongTokenDoesNotConsumeValidToken(t *testing.T) {
	store := NewCSRFStore()
	const session = "session-2"

	token := store.Generate(session)
	if store.Validate(session, "not-the-token") {
		t.Fatal("Validate returned true for wrong token")
	}
	// A failed attempt must not delete the entry; the real token must still work.
	if !store.Validate(session, token) {
		t.Fatal("valid token was consumed by a failed attempt")
	}
}

func TestCSRFWrongSessionFails(t *testing.T) {
	store := NewCSRFStore()

	tokenA := store.Generate("session-A")
	if store.Validate("session-B", tokenA) {
		t.Fatal("token for session A validated against session B")
	}
	if !store.Validate("session-A", tokenA) {
		t.Fatal("valid token for session A should still validate")
	}
}

func TestCSRFUnknownSessionFails(t *testing.T) {
	store := NewCSRFStore()
	if store.Validate("never-seen", "whatever") {
		t.Fatal("Validate returned true for unknown session")
	}
}

func TestCSRFRegenerateReplacesToken(t *testing.T) {
	store := NewCSRFStore()
	const session = "session-regen"

	first := store.Generate(session)
	second := store.Generate(session)

	if first == second {
		t.Fatal("Generate should return a new token on each call")
	}
	if store.Validate(session, first) {
		t.Fatal("old token still validates after regeneration")
	}
	if !store.Validate(session, second) {
		t.Fatal("new token does not validate after regeneration")
	}
}

func TestCSRFRemove(t *testing.T) {
	store := NewCSRFStore()
	const session = "session-remove"

	token := store.Generate(session)
	store.Remove(session)
	if store.Validate(session, token) {
		t.Fatal("token should not validate after removal")
	}
}

func TestCSRFExpiredTokenRejectedAndDeleted(t *testing.T) {
	store := NewCSRFStore()
	const session = "session-expired"

	store.mu.Lock()
	store.tokens[session] = csrfEntry{Token: "tok", SessionID: session, ExpiresAt: time.Now().Add(-time.Second)}
	store.mu.Unlock()

	if store.Validate(session, "tok") {
		t.Fatal("expired token validated")
	}
	store.mu.RLock()
	_, stillThere := store.tokens[session]
	store.mu.RUnlock()
	if stillThere {
		t.Fatal("expired token entry must be deleted on validation")
	}
}
