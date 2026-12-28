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
	maxProfileBioLength  = 1500
	profileEventPageSize = 50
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
		return "", &ValidationError{Message: fmt.Sprintf("自己紹介文は%d文字以内で入力してください", maxProfileBioLength)}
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

func (s *ProfileService) visibleProfileUser(targetID uuid.UUID) (*model.User, error) {
	user, err := s.userRepo.FindByID(targetID)
	if err != nil {
		return nil, err
	}
	if user == nil || !user.IsActive || !s.authService.IsHostAllowed(user.MisskeyHost) {
		return nil, ErrProfileNotFound
	}
	return user, nil
}

func (s *ProfileService) GetProfile(targetID uuid.UUID) (*model.UserProfile, error) {
	user, err := s.visibleProfileUser(targetID)
	if err != nil {
		return nil, err
	}
	profileURL, err := buildMisskeyProfileURL(user.MisskeyHost, user.MisskeyUsername)
	if err != nil {
		return nil, ErrProfileNotFound
	}
	upcomingTotal, err := s.eventRepo.CountProfileEvents(targetID, false)
	if err != nil {
		return nil, err
	}
	upcoming, err := s.eventRepo.ListProfileEvents(targetID, false, profileEventPageSize, 0)
	if err != nil {
		return nil, err
	}
	past := []model.ProfileEvent{}
	pastTotal := 0
	if !user.HidePastEvents {
		pastTotal, err = s.eventRepo.CountProfileEvents(targetID, true)
		if err != nil {
			return nil, err
		}
		past, err = s.eventRepo.ListProfileEvents(targetID, true, profileEventPageSize, 0)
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
		UpcomingTotal:     upcomingTotal,
		PastTotal:         pastTotal,
		PageSize:          profileEventPageSize,
	}, nil
}

func (s *ProfileService) GetProfileEvents(targetID uuid.UUID, eventType string, offset int) (*model.ProfileEventPage, error) {
	if eventType != "upcoming" && eventType != "past" {
		return nil, &ValidationError{Message: "予定の種別が不正です"}
	}
	if offset < 0 {
		offset = 0
	}
	user, err := s.visibleProfileUser(targetID)
	if err != nil {
		return nil, err
	}
	if eventType == "past" && user.HidePastEvents {
		return &model.ProfileEventPage{Events: []model.ProfileEvent{}, Total: 0, HasMore: false}, nil
	}
	past := eventType == "past"
	total, err := s.eventRepo.CountProfileEvents(targetID, past)
	if err != nil {
		return nil, err
	}
	events, err := s.eventRepo.ListProfileEvents(targetID, past, profileEventPageSize, offset)
	if err != nil {
		return nil, err
	}
	return &model.ProfileEventPage{
		Events:  events,
		Total:   total,
		HasMore: offset+len(events) < total,
	}, nil
}
