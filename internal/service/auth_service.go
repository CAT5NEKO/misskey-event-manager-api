package service

import (
	"encoding/json"
	"fmt"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/config"
	"miSchedule/internal/hostutil"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

type AuthService struct {
	cfg                  *config.Config
	userRepo             *repository.UserRepo
	instanceRepo         *repository.InstanceRepo
	refreshRepo          *repository.RefreshTokenRepo
	settingRepo          *repository.SettingRepo
	auditRepo            *repository.AuditLogRepo
	miauth               *auth.MiAuthClient
	misskeyProfileClient *auth.MisskeyProfileClient
	misskeyProfileGuard  *misskeyProfileGuard
	jwtManager           *auth.JWTManager
	csrfStore            *auth.CSRFStore
	crypto               *auth.TokenCrypto
}

func NewAuthService(
	cfg *config.Config,
	userRepo *repository.UserRepo,
	instanceRepo *repository.InstanceRepo,
	refreshRepo *repository.RefreshTokenRepo,
	settingRepo *repository.SettingRepo,
	auditRepo *repository.AuditLogRepo,
	miauth *auth.MiAuthClient,
	jwtManager *auth.JWTManager,
	csrfStore *auth.CSRFStore,
	crypto *auth.TokenCrypto,
) *AuthService {
	return &AuthService{
		cfg: cfg, userRepo: userRepo, instanceRepo: instanceRepo,
		refreshRepo: refreshRepo, settingRepo: settingRepo, auditRepo: auditRepo,
		miauth: miauth, misskeyProfileClient: auth.NewMisskeyProfileClient(cfg),
		misskeyProfileGuard: newMisskeyProfileGuard(),
		jwtManager:          jwtManager, csrfStore: csrfStore, crypto: crypto,
	}
}

func (s *AuthService) Login(host string) (*model.LoginResponse, error) {
	normalizedHost, err := hostutil.ValidateAndNormalize(host)
	if err != nil {
		return nil, fmt.Errorf("Misskeyサーバーのホスト形式が不正です")
	}
	if !s.IsHostAllowed(normalizedHost) {
		return nil, fmt.Errorf("許可されていないインスタンスです: %s", normalizedHost)
	}

	session, err := s.miauth.CreateSession(normalizedHost)
	if err != nil {
		return nil, err
	}

	csrfToken := s.csrfStore.Generate(session.ID)

	return &model.LoginResponse{
		MiauthURL: session.MiauthURL,
		SessionID: session.ID,
		CSRFToken: csrfToken,
	}, nil
}

func (s *AuthService) IsHostAllowed(host string) bool {
	normalizedHost := hostutil.Normalize(host)
	if normalizedHost == "" {
		return false
	}
	if !s.cfg.IsDev() && hostutil.IsLocalOrPrivateHost(normalizedHost) {
		return false
	}
	mode, err := readInstanceMode(s.settingRepo)
	if err != nil {
		return false
	}
	switch mode {
	case model.InstanceModeAllowlist:
		if s.cfg.IsInstanceAllowed(normalizedHost) {
			return true
		}
		allowed, err := s.instanceRepo.IsHostAllowed(normalizedHost)
		return err == nil && allowed
	case model.InstanceModeBlocklist:
		blocked, err := s.instanceRepo.IsHostBlocked(normalizedHost)
		return err == nil && !blocked
	default:
		return false
	}
}

func (s *AuthService) Callback(sessionID, csrfToken string, ipAddress, userAgent string) (*model.CallbackResponse, error) {
	if !s.csrfStore.Validate(sessionID, csrfToken) {
		return nil, fmt.Errorf("CSRFトークンが無効です")
	}
	s.csrfStore.Remove(sessionID)

	sessionHost := s.miauth.GetSessionHost(sessionID)
	if sessionHost == "" {
		return nil, fmt.Errorf("セッションが見つかりません")
	}

	userHost, err := hostutil.ValidateAndNormalize(sessionHost)
	if err != nil || !s.IsHostAllowed(userHost) {
		return nil, fmt.Errorf("許可されていないインスタンスです: %s", hostutil.Normalize(sessionHost))
	}

	session := &model.MiAuthSession{
		ID:        sessionID,
		Host:      sessionHost,
		CreatedAt: time.Now().Add(-5 * time.Minute),
	}

	resp, err := s.miauth.GetToken(session)
	if err != nil {
		return nil, err
	}

	userDescription := s.getUserDisplayName(resp.User)

	encryptedToken, err := s.crypto.Encrypt(resp.Token)
	if err != nil {
		return nil, fmt.Errorf("トークンの暗号化に失敗しました: %w", err)
	}

	existingUser, err := s.userRepo.FindByMisskeyID(resp.User.ID, userHost)
	if err != nil {
		return nil, err
	}

	var localUser *model.User
	if existingUser != nil {
		localUser, err = s.updateExistingUser(existingUser, encryptedToken, userDescription, resp.User.AvatarURL)
	} else {
		localUser, err = s.createNewUser(resp.User, userHost, encryptedToken, userDescription)
	}
	if err != nil {
		return nil, err
	}

	if !localUser.IsActive {
		return nil, auth.ErrUserInactive
	}

	s.logAudit(localUser.ID, "user.login", "user", &localUser.ID, ipAddress, userAgent, nil)

	jwt, err := s.jwtManager.GenerateAccessToken(*localUser)
	if err != nil {
		return nil, err
	}

	familyID := uuid.New().String()
	refreshTokenStr, err := s.jwtManager.GenerateRefreshToken(localUser.ID, "", familyID)
	if err != nil {
		return nil, err
	}
	refreshHash := auth.HashToken(refreshTokenStr)
	expiresAt := time.Now().Add(7 * 24 * time.Hour)
	if err := s.refreshRepo.Create(localUser.ID, refreshHash, familyID, expiresAt); err != nil {
		return nil, err
	}

	return &model.CallbackResponse{
		JWT:          jwt,
		RefreshToken: refreshTokenStr,
		User:         *localUser,
	}, nil
}

func (s *AuthService) Refresh(refreshTokenStr, ipAddress, userAgent string) (*model.RefreshResponse, error) {
	claims, err := s.jwtManager.ValidateRefreshToken(refreshTokenStr)
	if err != nil {
		return nil, err
	}

	parsedUserID, _ := uuid.Parse(claims.UserID)
	user, err := s.userRepo.FindByID(parsedUserID)
	if err != nil || user == nil {
		return nil, auth.ErrInvalidToken
	}
	if !user.IsActive {
		return nil, auth.ErrUserInactive
	}
	if !s.IsHostAllowed(user.MisskeyHost) {
		return nil, fmt.Errorf("許可されていないインスタンスです")
	}

	tokenHash := auth.HashToken(refreshTokenStr)
	consumedUserID, familyID, consumed, err := s.refreshRepo.Consume(tokenHash)
	if err != nil {
		return nil, err
	}
	if !consumed {
		if _, fam, revoked, findErr := s.refreshRepo.FindByHash(tokenHash); findErr == nil && fam != "" && revoked {
			_ = s.refreshRepo.RevokeAllInFamily(fam)
			s.logAudit(user.ID, "user.refresh_reuse", "user", &user.ID, ipAddress, userAgent, nil)
			return nil, auth.ErrTokenReuse
		}
		return nil, auth.ErrInvalidToken
	}
	if consumedUserID != user.ID {
		return nil, auth.ErrInvalidToken
	}

	newRefreshStr, err := s.jwtManager.GenerateRefreshToken(user.ID, "", familyID)
	if err != nil {
		return nil, err
	}
	newHash := auth.HashToken(newRefreshStr)
	expiresAt := time.Now().Add(7 * 24 * time.Hour)
	if err := s.refreshRepo.Create(user.ID, newHash, familyID, expiresAt); err != nil {
		return nil, err
	}

	jwt, err := s.jwtManager.GenerateAccessToken(*user)
	if err != nil {
		return nil, err
	}

	s.logAudit(user.ID, "user.token_refresh", "user", &user.ID, ipAddress, userAgent, nil)

	return &model.RefreshResponse{
		JWT:          jwt,
		RefreshToken: newRefreshStr,
	}, nil
}

func (s *AuthService) Revoke(userID uuid.UUID, ipAddress, userAgent string) error {
	user, err := s.userRepo.FindByID(userID)
	if err != nil || user == nil {
		return fmt.Errorf("ユーザーが見つかりません")
	}

	s.refreshRepo.RevokeAllForUser(userID)

	s.logAudit(userID, "user.revoke_token", "user", &userID, ipAddress, userAgent, nil)
	return nil
}

func (s *AuthService) DeleteAccount(userID uuid.UUID, ipAddress, userAgent string) error {
	user, err := s.userRepo.FindByID(userID)
	if err != nil || user == nil {
		return fmt.Errorf("ユーザーが見つかりません")
	}

	if !s.selfDeleteAllowed() {
		return fmt.Errorf("アカウント削除は無効化されています")
	}

	if user.IsAdmin {
		count, err := s.userRepo.CountActiveAdmins()
		if err != nil {
			return err
		}
		if count <= 1 {
			return fmt.Errorf("最後の管理者は削除できません")
		}
	}

	s.refreshRepo.RevokeAllForUser(userID)

	s.logAudit(userID, "user.delete", "user", &userID, ipAddress, userAgent, nil)

	return s.userRepo.Delete(userID)
}

func (s *AuthService) selfDeleteAllowed() bool {
	setting, err := s.settingRepo.Get("users.allow_self_delete")
	if err != nil {
		return false
	}
	if setting == nil || len(setting.Value) == 0 {
		return true
	}
	var allowed bool
	if err := json.Unmarshal(setting.Value, &allowed); err != nil {
		return false
	}
	return allowed
}

func (s *AuthService) UpdateNotificationSettings(userID uuid.UUID, notifyOnEventDay bool, ipAddress, userAgent string) (*model.User, error) {
	user, err := s.userRepo.FindByID(userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, fmt.Errorf("ユーザーが見つかりません")
	}
	if err := s.userRepo.UpdateNotifyOnEventDay(userID, notifyOnEventDay); err != nil {
		return nil, err
	}
	user.NotifyOnEventDay = notifyOnEventDay
	s.logAudit(userID, "user.notification_settings.update", "user", &userID, ipAddress, userAgent, map[string]interface{}{"notify_on_event_day": notifyOnEventDay})
	return user, nil
}

func (s *AuthService) GetProfileSettings(userID uuid.UUID) (*model.ProfileSettings, error) {
	user, err := s.userRepo.FindByID(userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, fmt.Errorf("ユーザーが見つかりません")
	}
	return &model.ProfileSettings{Bio: user.Bio, HidePastEvents: user.HidePastEvents}, nil
}

func (s *AuthService) UpdateProfile(userID uuid.UUID, bio string, hidePastEvents bool, ipAddress, userAgent string) (*model.ProfileSettings, error) {
	normalizedBio, err := normalizeProfileBio(bio)
	if err != nil {
		return nil, err
	}
	user, err := s.userRepo.FindByID(userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, fmt.Errorf("ユーザーが見つかりません")
	}
	if err := s.userRepo.UpdateProfile(userID, normalizedBio, hidePastEvents); err != nil {
		return nil, err
	}
	s.logAudit(userID, "user.profile.update", "user", &userID, ipAddress, userAgent, map[string]interface{}{
		"bio_changed":      user.Bio != normalizedBio,
		"hide_past_events": hidePastEvents,
	})
	return &model.ProfileSettings{Bio: normalizedBio, HidePastEvents: hidePastEvents}, nil
}

func (s *AuthService) GetUser(userID uuid.UUID) (*model.User, error) {
	user, err := s.userRepo.FindByID(userID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, fmt.Errorf("ユーザーが見つかりません")
	}
	return user, nil
}

func (s *AuthService) logAudit(actorID uuid.UUID, action, targetType string, targetID *uuid.UUID, ipAddress, userAgent string, details map[string]interface{}) {
	var detailsBytes []byte
	if details != nil {
		detailsBytes, _ = json.Marshal(details)
	}
	s.auditRepo.Create(&model.AuditLog{
		ActorID:    &actorID,
		Action:     action,
		TargetType: &targetType,
		TargetID:   targetID,
		Details:    json.RawMessage(detailsBytes),
		IPAddress:  &ipAddress,
		UserAgent:  &userAgent,
	})
}

func (s *AuthService) getUserDisplayName(user model.MiAuthUser) string {
	if user.Name != nil && *user.Name != "" {
		return *user.Name
	}
	return user.Username
}

func timePtr(t time.Time) *time.Time { return &t }

func (s *AuthService) updateExistingUser(user *model.User, encryptedToken, name string, avatarURL *string) (*model.User, error) {
	user.MisskeyToken = encryptedToken
	user.Name = name
	if avatarURL != nil {
		user.AvatarURL = avatarURL
	}
	if err := s.userRepo.UpdateToken(user.ID, encryptedToken); err != nil {
		return nil, err
	}
	if err := s.userRepo.UpdateLastLogin(user.ID); err != nil {
		return nil, err
	}
	return user, nil
}

func (s *AuthService) createNewUser(miauthUser model.MiAuthUser, userHost, encryptedToken, name string) (*model.User, error) {
	hasAdmin, err := s.userRepo.HasAdmin()
	if err != nil {
		return nil, err
	}

	isAdmin := !hasAdmin && s.IsHostAllowed(userHost)

	newUser := &model.User{
		MisskeyUserID:   miauthUser.ID,
		MisskeyUsername: miauthUser.Username,
		MisskeyHost:     userHost,
		MisskeyToken:    encryptedToken,
		Name:            name,
		AvatarURL:       miauthUser.AvatarURL,
		IsAdmin:         isAdmin,
		IsActive:        true,
		LastLoginAt:     timePtr(time.Now()),
	}
	if err := s.userRepo.Create(newUser); err != nil {
		return nil, err
	}
	if isAdmin {
		s.settingRepo.InitDefaults(newUser.ID)
	}
	return newUser, nil
}
