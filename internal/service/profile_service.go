package service

import (
	"errors"
	"fmt"
	neturl "net/url"
	"strings"
	"unicode/utf8"

	"miSchedule/internal/hostutil"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

const (
	maxProfileBioLength = 200
	profileEventLimit   = 50
)

var ErrProfileNotFound = errors.New("profile not found")

type ProfileService struct {
	userRepo    *repository.UserRepo
	eventRepo   *repository.EventRepo
	authService *AuthService
}

func NewProfileService(userRepo *repository.UserRepo, eventRepo *repository.EventRepo, authService *AuthService) *ProfileService {
	return &ProfileService{userRepo: userRepo, eventRepo: eventRepo, authService: authService}
}

func normalizeProfileBio(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", &ValidationError{Message: "自己紹介文の形式が不正です"}
	}
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = strings.TrimSpace(normalized)
	for _, r := range normalized {
		if disallowedProfileBioRune(r) {
			return "", &ValidationError{Message: "自己紹介文に使用できない文字が含まれています"}
		}
	}
	if utf8.RuneCountInString(normalized) > maxProfileBioLength {
		return "", &ValidationError{Message: "自己紹介文は200文字以内で入力してください"}
	}
	return normalized, nil
}

func disallowedProfileBioRune(r rune) bool {
	if r == '\n' {
		return false
	}
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
		return true
	}
	switch r {
	case 0x061c, 0x200b, 0x200e, 0x200f, 0x2028, 0x2029,
		0x202a, 0x202b, 0x202c, 0x202d, 0x202e,
		0x2066, 0x2067, 0x2068, 0x2069:
		return true
	}
	return false
}

func buildMisskeyProfileURL(host, username string) (string, error) {
	normalizedHost, err := hostutil.ValidateAndNormalize(host)
	if err != nil || username == "" {
		return "", fmt.Errorf("invalid misskey profile")
	}
	raw := "https://" + normalizedHost + "/@" + neturl.PathEscape(username)
	parsed, err := neturl.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host != normalizedHost {
		return "", fmt.Errorf("invalid misskey profile")
	}
	return parsed.String(), nil
}

func (s *ProfileService) GetProfile(targetID uuid.UUID) (*model.UserProfile, error) {
	user, err := s.userRepo.FindByID(targetID)
	if err != nil {
		return nil, err
	}
	if user == nil || !user.IsActive || !s.authService.IsHostAllowed(user.MisskeyHost) {
		return nil, ErrProfileNotFound
	}
	profileURL, err := buildMisskeyProfileURL(user.MisskeyHost, user.MisskeyUsername)
	if err != nil {
		return nil, ErrProfileNotFound
	}
	upcoming, upcomingHasMore, err := s.eventRepo.ListProfileEvents(targetID, false, profileEventLimit)
	if err != nil {
		return nil, err
	}
	past := []model.ProfileEvent{}
	pastHasMore := false
	if !user.HidePastEvents {
		past, pastHasMore, err = s.eventRepo.ListProfileEvents(targetID, true, profileEventLimit)
		if err != nil {
			return nil, err
		}
	}
	return &model.UserProfile{
		ID:                user.ID,
		Name:              user.Name,
		AvatarURL:         user.AvatarURL,
		MisskeyUsername:   user.MisskeyUsername,
		MisskeyHost:       user.MisskeyHost,
		Bio:               user.Bio,
		MisskeyProfileURL: profileURL,
		UpcomingEvents:    upcoming,
		PastEvents:        past,
		UpcomingHasMore:   upcomingHasMore,
		PastHasMore:       pastHasMore,
	}, nil
}
