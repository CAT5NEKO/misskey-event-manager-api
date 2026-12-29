package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"miSchedule/internal/config"
	"miSchedule/internal/hostutil"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

type AdminService struct {
	cfg          *config.Config
	userRepo     *repository.UserRepo
	eventRepo    *repository.EventRepo
	instanceRepo *repository.InstanceRepo
	auditRepo    *repository.AuditLogRepo
	settingRepo  *repository.SettingRepo
	refreshRepo  *repository.RefreshTokenRepo
	brandingRepo *repository.BrandingRepo
}

func NewAdminService(
	cfg *config.Config,
	userRepo *repository.UserRepo,
	eventRepo *repository.EventRepo,
	instanceRepo *repository.InstanceRepo,
	auditRepo *repository.AuditLogRepo,
	settingRepo *repository.SettingRepo,
	refreshRepo *repository.RefreshTokenRepo,
	brandingRepo *repository.BrandingRepo,
) *AdminService {
	return &AdminService{
		cfg: cfg, userRepo: userRepo, eventRepo: eventRepo,
		instanceRepo: instanceRepo, auditRepo: auditRepo,
		settingRepo: settingRepo, refreshRepo: refreshRepo,
		brandingRepo: brandingRepo,
	}
}

func (s *AdminService) ListUsers(page, limit int, search string) (*model.PaginatedUsers, error) {
	if limit <= 0 {
		limit = 20
	}
	if page <= 0 {
		page = 1
	}
	users, total, err := s.userRepo.List(page, limit, search)
	if err != nil {
		return nil, err
	}
	return &model.PaginatedUsers{Users: users, TotalCount: total, Page: page, Limit: limit}, nil
}

func (s *AdminService) GetUser(userID uuid.UUID) (*model.User, error) {
	return s.userRepo.FindByID(userID)
}

func (s *AdminService) DeleteUser(userID, adminID uuid.UUID, ipAddress, userAgent string) error {
	if userID == adminID {
		return fmt.Errorf("自分のアカウントは削除できません")
	}

	user, err := s.userRepo.FindByID(userID)
	if err != nil || user == nil {
		return fmt.Errorf("ユーザーが見つかりません")
	}
	if user.IsAdmin {
		return fmt.Errorf("管理者アカウントは削除できません")
	}

	s.refreshRepo.RevokeAllForUser(userID)

	if err := s.userRepo.Delete(userID); err != nil {
		return err
	}

	s.logAudit(adminID, "admin.delete_user", "user", &userID, ipAddress, userAgent, nil)
	return nil
}

func (s *AdminService) DeactivateUser(userID, adminID uuid.UUID, ipAddress, userAgent string) error {
	if userID == adminID {
		return fmt.Errorf("自分のアカウントは無効化できません")
	}

	user, err := s.userRepo.FindByID(userID)
	if err != nil || user == nil {
		return fmt.Errorf("ユーザーが見つかりません")
	}
	if user.IsAdmin {
		return fmt.Errorf("管理者アカウントは無効化できません")
	}

	if err := s.userRepo.Deactivate(userID); err != nil {
		return err
	}

	s.refreshRepo.RevokeAllForUser(userID)
	s.logAudit(adminID, "admin.deactivate_user", "user", &userID, ipAddress, userAgent, nil)
	return nil
}

func (s *AdminService) ActivateUser(userID, adminID uuid.UUID, ipAddress, userAgent string) error {
	user, err := s.userRepo.FindByID(userID)
	if err != nil || user == nil {
		return fmt.Errorf("ユーザーが見つかりません")
	}
	if user.IsActive {
		return fmt.Errorf("すでに有効なユーザーです")
	}

	if err := s.userRepo.Activate(userID); err != nil {
		return err
	}

	s.logAudit(adminID, "admin.activate_user", "user", &userID, ipAddress, userAgent, nil)
	return nil
}

func (s *AdminService) ListEvents(page, limit int) (*model.PaginatedEvents, error) {
	if limit <= 0 {
		limit = 20
	}
	if page <= 0 {
		page = 1
	}
	events, total, err := s.eventRepo.ListAll(page, limit)
	if err != nil {
		return nil, err
	}
	for i := range events {
		creator, _ := s.userRepo.FindByID(events[i].CreatorID)
		if creator != nil {
			events[i].Creator = creator
		}
	}
	return &model.PaginatedEvents{Events: events, TotalCount: total, Page: page, Limit: limit}, nil
}

func (s *AdminService) DeleteEvent(eventID, adminID uuid.UUID, ipAddress, userAgent string) error {
	event, err := s.eventRepo.FindByID(eventID)
	if err != nil {
		return err
	}
	if event == nil {
		return ErrEventNotFound
	}
	if err := s.eventRepo.Delete(eventID); err != nil {
		return err
	}
	s.logAudit(adminID, "admin.delete_event", "event", &eventID, ipAddress, userAgent, nil)
	return nil
}

func normalizeInstancePagination(page, limit int) (int, int) {
	if page < 1 {
		page = 1
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return page, limit
}

func (s *AdminService) ListInstances(page, limit int) (*model.PaginatedInstanceAllows, error) {
	page, limit = normalizeInstancePagination(page, limit)
	instances, total, err := s.instanceRepo.List(page, limit)
	if err != nil {
		return nil, err
	}
	return &model.PaginatedInstanceAllows{
		Instances: instances, TotalCount: total, Page: page, Limit: limit,
	}, nil
}

func (s *AdminService) AddInstance(host, description string, adminID uuid.UUID, ipAddress, userAgent string) (*model.InstanceAllow, error) {
	normalizedHost, err := hostutil.ValidateAndNormalize(host)
	if err != nil {
		return nil, &ValidationError{Message: "インスタンスのホスト形式が不正です"}
	}
	if !s.cfg.IsDev() && hostutil.IsLocalOrPrivateHost(normalizedHost) {
		return nil, &ValidationError{Message: "ローカルまたはプライベートなインスタンスは登録できません"}
	}
	desc, err := validateInstanceDescription(description)
	if err != nil {
		return nil, err
	}
	existing, err := s.instanceRepo.FindByHost(normalizedHost)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, &ValidationError{Message: "このインスタンスはすでに許可リストに登録されています"}
	}
	inst := model.InstanceAllow{
		Host:        normalizedHost,
		Description: desc,
		Enabled:     true,
		CreatedBy:   adminID,
	}
	if err := s.instanceRepo.Create(&inst); err != nil {
		return nil, instanceDuplicateError(err, "このインスタンスはすでに許可リストに登録されています")
	}
	s.logAudit(adminID, "instance.add", "instance", &inst.ID, ipAddress, userAgent, nil)
	return &inst, nil
}

func (s *AdminService) UpdateInstance(instanceID uuid.UUID, enabled *bool, description *string, adminID uuid.UUID, ipAddress, userAgent string) (*model.InstanceAllow, error) {
	inst, err := s.instanceRepo.FindByID(instanceID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, ErrInstanceNotFound
	}
	if inst.Protected && enabled != nil && !*enabled {
		return nil, &ValidationError{Message: "保護されたインスタンスは無効化できません"}
	}
	if enabled != nil {
		inst.Enabled = *enabled
	}
	desc, err := updatedInstanceDescription(description)
	if err != nil {
		return nil, err
	}
	if desc != nil {
		inst.Description = desc
	}
	if err := s.instanceRepo.Update(inst); err != nil {
		return nil, err
	}
	s.logAudit(adminID, "instance.update", "instance", &instanceID, ipAddress, userAgent, nil)
	return inst, nil
}

func (s *AdminService) DeleteInstance(instanceID, adminID uuid.UUID, ipAddress, userAgent string) error {
	inst, err := s.instanceRepo.FindByID(instanceID)
	if err != nil {
		return err
	}
	if inst == nil {
		return ErrInstanceNotFound
	}
	if inst.Protected {
		return &ValidationError{Message: "保護されたインスタンスは削除できません"}
	}
	if err := s.instanceRepo.Delete(instanceID); err != nil {
		return err
	}
	s.logAudit(adminID, "instance.delete", "instance", &instanceID, ipAddress, userAgent, nil)
	return nil
}

func (s *AdminService) ListBlockedInstances(page, limit int) (*model.PaginatedInstanceBlocks, error) {
	page, limit = normalizeInstancePagination(page, limit)
	instances, total, err := s.instanceRepo.ListBlocks(page, limit)
	if err != nil {
		return nil, err
	}
	return &model.PaginatedInstanceBlocks{
		Instances: instances, TotalCount: total, Page: page, Limit: limit,
	}, nil
}

func (s *AdminService) AddBlockedInstance(host, description string, adminID uuid.UUID, ipAddress, userAgent string) (*model.InstanceBlock, error) {
	normalizedHost, err := hostutil.ValidateAndNormalize(host)
	if err != nil {
		return nil, &ValidationError{Message: "インスタンスのホスト形式が不正です"}
	}
	hasAdmin, err := s.userRepo.HasActiveAdminOnHost(normalizedHost)
	if err != nil {
		return nil, err
	}
	if hasAdmin {
		return nil, &ValidationError{Message: "管理者が利用しているインスタンスは拒否リストに登録できません"}
	}
	desc, err := validateInstanceDescription(description)
	if err != nil {
		return nil, err
	}
	existing, err := s.instanceRepo.FindBlockByHost(normalizedHost)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, &ValidationError{Message: "このインスタンスはすでに拒否リストに登録されています"}
	}
	inst := model.InstanceBlock{
		Host:        normalizedHost,
		Description: desc,
		Enabled:     true,
		CreatedBy:   adminID,
	}
	if err := s.instanceRepo.CreateBlock(&inst); err != nil {
		return nil, instanceDuplicateError(err, "このインスタンスはすでに拒否リストに登録されています")
	}
	s.logAudit(adminID, "instance.block.add", "instance", &inst.ID, ipAddress, userAgent, nil)
	return &inst, nil
}

func (s *AdminService) UpdateBlockedInstance(instanceID uuid.UUID, enabled *bool, description *string, adminID uuid.UUID, ipAddress, userAgent string) (*model.InstanceBlock, error) {
	inst, err := s.instanceRepo.FindBlockByID(instanceID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, ErrInstanceNotFound
	}
	if enabled != nil && *enabled {
		hasAdmin, err := s.userRepo.HasActiveAdminOnHost(inst.Host)
		if err != nil {
			return nil, err
		}
		if hasAdmin {
			return nil, &ValidationError{Message: "管理者が利用しているインスタンスは拒否リストに登録できません"}
		}
	}
	if enabled != nil {
		inst.Enabled = *enabled
	}
	desc, err := updatedInstanceDescription(description)
	if err != nil {
		return nil, err
	}
	if desc != nil {
		inst.Description = desc
	}
	if err := s.instanceRepo.UpdateBlock(inst); err != nil {
		return nil, err
	}
	s.logAudit(adminID, "instance.block.update", "instance", &instanceID, ipAddress, userAgent, nil)
	return inst, nil
}

func (s *AdminService) DeleteBlockedInstance(instanceID, adminID uuid.UUID, ipAddress, userAgent string) error {
	inst, err := s.instanceRepo.FindBlockByID(instanceID)
	if err != nil {
		return err
	}
	if inst == nil {
		return ErrInstanceNotFound
	}
	if err := s.instanceRepo.DeleteBlock(instanceID); err != nil {
		return err
	}
	s.logAudit(adminID, "instance.block.delete", "instance", &instanceID, ipAddress, userAgent, nil)
	return nil
}

func (s *AdminService) GetInstanceMode() (string, error) {
	return readInstanceMode(s.settingRepo)
}

func (s *AdminService) UpdateInstanceMode(mode string, adminID uuid.UUID, ipAddress, userAgent string) (string, error) {
	if !model.IsValidInstanceMode(mode) {
		return "", &ValidationError{Message: "インスタンスの許可方式が不正です"}
	}
	if mode == model.InstanceModeBlocklist {
		hasAdminBlock, err := s.instanceRepo.HasEnabledAdminBlock()
		if err != nil {
			return "", err
		}
		if hasAdminBlock {
			return "", &ValidationError{Message: "管理者が利用しているインスタンスが拒否リストに含まれているため切り替えできません"}
		}
	}
	encoded, err := json.Marshal(mode)
	if err != nil {
		return "", err
	}
	if err := s.settingRepo.Upsert(model.InstanceModeSettingKey, json.RawMessage(encoded), adminID); err != nil {
		return "", err
	}
	s.logAudit(adminID, "instance.mode.update", "instance", nil, ipAddress, userAgent, map[string]interface{}{"mode": mode})
	return mode, nil
}

func (s *AdminService) ListAuditLogs(params model.AuditLogListParams) (*model.PaginatedAuditLogs, error) {
	return s.auditRepo.List(params)
}

func (s *AdminService) GetSettings() (map[string]json.RawMessage, error) {
	settings, err := s.settingRepo.GetAll()
	if err != nil {
		return nil, err
	}
	result := make(map[string]json.RawMessage)
	for _, s := range settings {
		result[s.Key] = s.Value
	}
	return result, nil
}

func (s *AdminService) UpdateSettings(input map[string]json.RawMessage, adminID uuid.UUID, ipAddress, userAgent string) error {
	normalized := make(map[string]json.RawMessage, len(input))
	for key, value := range input {
		next, err := normalizeSettingValue(key, value)
		if err != nil {
			return err
		}
		normalized[key] = next
	}

	var restrict bool
	if raw, ok := normalized[settingContactURLRestrict]; ok {
		_ = json.Unmarshal(raw, &restrict)
	} else if existing, err := s.settingRepo.Get(settingContactURLRestrict); err != nil {
		return err
	} else if existing != nil && len(existing.Value) > 0 {
		if err := json.Unmarshal(existing.Value, &restrict); err != nil {
			return err
		}
	}
	if restrict {
		var hosts []string
		if raw, ok := normalized[settingContactURLAllowedHosts]; ok {
			_ = json.Unmarshal(raw, &hosts)
		} else if existing, err := s.settingRepo.Get(settingContactURLAllowedHosts); err != nil {
			return err
		} else if existing != nil && len(existing.Value) > 0 {
			if err := json.Unmarshal(existing.Value, &hosts); err != nil {
				return err
			}
		}
		if len(hosts) == 0 {
			return &ValidationError{Message: "許可リストを有効にする場合は1件以上登録してください"}
		}
	}

	keys := make([]string, 0, len(normalized))
	for key, value := range normalized {
		if err := s.settingRepo.Upsert(key, value, adminID); err != nil {
			return err
		}
		keys = append(keys, key)
	}
	s.logAudit(adminID, "setting.update", "setting", nil, ipAddress, userAgent, map[string]interface{}{"keys": keys})
	return nil
}

func validateSetting(key string, value json.RawMessage) error {
	_, err := normalizeSettingValue(key, value)
	return err
}

func normalizeSettingValue(key string, value json.RawMessage) (json.RawMessage, error) {
	switch key {
	case "app.name":
		var name string
		if err := json.Unmarshal(value, &name); err != nil {
			return nil, &ValidationError{Message: "アプリ名は文字列で指定してください"}
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, &ValidationError{Message: "アプリ名を入力してください"}
		}
		if strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return nil, &ValidationError{Message: "アプリ名に制御文字は使用できません"}
		}
		if utf8.RuneCountInString(name) > 100 {
			return nil, &ValidationError{Message: "アプリ名は100文字以内で指定してください"}
		}
		encoded, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		return encoded, nil
	case AccentSettingKey:
		var color string
		if err := json.Unmarshal(value, &color); err != nil {
			return nil, &ValidationError{Message: "アクセントカラーは文字列で指定してください"}
		}
		normalized, ok := NormalizeAccentColor(color)
		if !ok {
			return nil, &ValidationError{Message: "アクセントカラーは#RRGGBB形式で指定してください"}
		}
		encoded, err := json.Marshal(normalized)
		if err != nil {
			return nil, err
		}
		return encoded, nil
	case "notification.default_timing":
		var timings []int
		if err := json.Unmarshal(value, &timings); err != nil {
			return nil, &ValidationError{Message: "通知タイミングは整数の配列で指定してください"}
		}
		for _, v := range timings {
			if v <= 0 {
				return nil, &ValidationError{Message: "通知タイミングは正の値で指定してください"}
			}
			if v > maxTimingMinutes {
				return nil, &ValidationError{Message: "通知タイミングが大きすぎます"}
			}
		}
	case "events.max_per_user":
		var maxPerUser int
		if err := json.Unmarshal(value, &maxPerUser); err != nil {
			return nil, &ValidationError{Message: "イベント上限数は整数で指定してください"}
		}
		if maxPerUser < 0 {
			return nil, &ValidationError{Message: "イベント上限数は0以上で指定してください"}
		}
	case "users.allow_self_delete":
		var allow bool
		if err := json.Unmarshal(value, &allow); err != nil {
			return nil, &ValidationError{Message: "自己削除設定は真偽値で指定してください"}
		}
	case model.InstanceModeSettingKey:
		var mode string
		if err := json.Unmarshal(value, &mode); err != nil || !model.IsValidInstanceMode(mode) {
			return nil, &ValidationError{Message: "インスタンスの許可方式が不正です"}
		}
	case settingContactURLRestrict:
		var restrict bool
		if err := json.Unmarshal(value, &restrict); err != nil {
			return nil, &ValidationError{Message: "連絡ツールURLの許可リスト制限は真偽値で指定してください"}
		}
		encoded, err := json.Marshal(restrict)
		if err != nil {
			return nil, err
		}
		return encoded, nil
	case settingContactURLAllowedHosts:
		var hosts []string
		if err := json.Unmarshal(value, &hosts); err != nil {
			return nil, &ValidationError{Message: "許可ホストは文字列の配列で指定してください"}
		}
		normalized, err := normalizeAllowedHosts(hosts)
		if err != nil {
			return nil, err
		}
		encoded, err := json.Marshal(normalized)
		if err != nil {
			return nil, err
		}
		return encoded, nil
	default:
		return nil, &ValidationError{Message: fmt.Sprintf("不明な設定キーです: %s", key)}
	}
	return value, nil
}

func (s *AdminService) CleanupAuditLogs() error {
	cutoff := time.Now().AddDate(0, 0, -90)
	return s.auditRepo.DeleteOlderThan(cutoff)
}

func (s *AdminService) SeedInstances() {
	go func() {
		for _, rawHost := range s.cfg.AllowedInstances {
			host, err := hostutil.ValidateAndNormalize(rawHost)
			if err != nil {
				continue
			}
			if !s.cfg.IsDev() && hostutil.IsLocalOrPrivateHost(host) {
				continue
			}
			existing, _ := s.instanceRepo.FindByHost(host)
			if existing == nil {
				s.instanceRepo.Create(&model.InstanceAllow{
					Host:      host,
					Enabled:   true,
					Protected: true,
				})
			}
		}
	}()
}

func (s *AdminService) logAudit(actorID uuid.UUID, action, targetType string, targetID *uuid.UUID, ipAddress, userAgent string, details map[string]interface{}) {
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
