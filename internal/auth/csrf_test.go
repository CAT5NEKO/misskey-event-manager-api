package auth

import "testing"

func TestCSRFGenerateAndValidate(t *testing.T) {
	store := NewCSRFStore()
	const session = "session-1"

	token := store.Generate(session)
	if token == "" {
		t.Fatal("Generate returned empty token")
	}

	t.Run("correct token validates", func(t *testing.T) {
		if !store.Validate(session, token) {
			t.Fatal("Validate returned false for correct token")
		}
	})

	t.Run("validation is not single-use in current implementation", func(t *testing.T) {
		// The store does not delete the token on successful validation, so the
		// same token remains valid until it expires or a new one is generated.
		if !store.Validate(session, token) {
			t.Fatal("second Validate returned false; expected current implementation to keep token valid")
		}
	})

	t.Run("wrong token fails", func(t *testing.T) {
		if store.Validate(session, "not-the-token") {
			t.Fatal("Validate returned true for wrong token")
		}
	})

	t.Run("wrong session fails", func(t *testing.T) {
		if store.Validate("other-session", token) {
			t.Fatal("Validate returned true for wrong session")
		}
	})

	t.Run("unknown session fails", func(t *testing.T) {
		if store.Validate("never-seen", token) {
			t.Fatal("Validate returned true for unknown session")
		}
	})
}

func TestCSRFRegenerateReplacesToken(t *testing.T) {
	store := NewCSRFStore()
	const session = "session-1"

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
	const session = "session-1"

	token := store.Generate(session)
	if !store.Validate(session, token) {
		t.Fatal("token should validate before removal")
	}
	store.Remove(session)
	if store.Validate(session, token) {
		t.Fatal("token should not validate after removal")
	}
}
