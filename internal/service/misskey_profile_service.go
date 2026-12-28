package service

import (
	"context"
	"errors"
	"net/http"

	"miSchedule/internal/auth"

	"github.com/google/uuid"
)

func (s *AuthService) GetMisskeyProfileBio(ctx context.Context, userID uuid.UUID) (string, error) {
	user, err := s.userRepo.FindByID(userID)
	if err != nil {
		return "", err
	}
	if user == nil || !user.IsActive {
		return "", ErrMisskeyProfileUnavailable
	}
	if user.MisskeyToken == "" {
		return "", ErrMisskeyProfileUnauthorized
	}
	token, err := s.userRepo.DecryptToken(user)
	if err != nil {
		return "", ErrMisskeyProfileUnavailable
	}
	key := user.ID.String() + ":" + auth.HashToken(token)
	return s.misskeyProfileGuard.get(ctx, key, func() (string, error) {
		if !s.IsHostAllowed(user.MisskeyHost) {
			return "", ErrMisskeyProfileUnavailable
		}
		fetchCtx, cancel := context.WithTimeout(context.Background(), misskeyProfileFetchTimeout)
		defer cancel()
		bio, err := s.misskeyProfileClient.FetchBio(fetchCtx, user.MisskeyHost, token)
		if err != nil {
			var apiErr *auth.MisskeyAPIError
			if errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden) {
				return "", ErrMisskeyProfileUnauthorized
			}
			return "", ErrMisskeyProfileUnavailable
		}
		return bio, nil
	})
}
