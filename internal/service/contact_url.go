package service

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"strings"
	"unicode"

	"miSchedule/internal/hostutil"
	"miSchedule/internal/model"
	"miSchedule/internal/repository"

	"github.com/google/uuid"
)

const (
	maxContactURLLength           = 2048
	maxContactURLAllowedHosts     = 500
	settingContactURLRestrict     = "contact_url.restrict_to_allowlist"
	settingContactURLAllowedHosts = "contact_url.allowed_hosts"
)

func normalizeContactURL(raw *string) (string, string, error) {
	if raw == nil {
		return "", "", nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return "", "", nil
	}
	if len(trimmed) > maxContactURLLength {
		return "", "", &ValidationError{Message: "連絡ツールURLは2048文字以内で指定してください"}
	}
	if strings.Contains(trimmed, `\`) {
		return "", "", &ValidationError{Message: "連絡ツールURLの形式が不正です"}
	}
	for _, r := range trimmed {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", "", &ValidationError{Message: "連絡ツールURLに空白や制御文字は使用できません"}
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" || u.Opaque != "" {
		return "", "", &ValidationError{Message: "連絡ツールURLの形式が不正です"}
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", &ValidationError{Message: "連絡ツールURLはhttp://またはhttps://のURLを指定してください"}
	}
	if u.User != nil {
		return "", "", &ValidationError{Message: "連絡ツールURLに認証情報は含められません"}
	}
	if port := u.Port(); port != "" {
		if (scheme == "http" && port != "80") || (scheme == "https" && port != "443") {
			return "", "", &ValidationError{Message: "連絡ツールURLには標準ポートのみ指定できます"}
		}
	}
	hostname := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if hostname == "" || net.ParseIP(hostname) != nil || hostutil.IsLocalOrPrivateHost(hostname) {
		return "", "", &ValidationError{Message: "連絡ツールURLにローカルまたはプライベートなホストは使用できません"}
	}
	if _, err := hostutil.ValidateAndNormalize(hostname); err != nil {
		return "", "", &ValidationError{Message: "連絡ツールURLのホスト形式が不正です"}
	}
	return trimmed, hostname, nil
}

func normalizeAllowedHost(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", &ValidationError{Message: "許可ホストを入力してください"}
	}
	if strings.ContainsAny(trimmed, `/\?#@:`) || strings.ContainsAny(trimmed, " \t\r\n") {
		return "", &ValidationError{Message: fmt.Sprintf("許可ホストの形式が不正です: %s", raw)}
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return "", &ValidationError{Message: fmt.Sprintf("許可ホストの形式が不正です: %s", raw)}
		}
	}
	lower := strings.ToLower(trimmed)
	wildcard := strings.HasPrefix(lower, "*.")
	hostPart := lower
	if wildcard {
		hostPart = strings.TrimPrefix(lower, "*.")
	}
	hostPart = strings.TrimSuffix(hostPart, ".")
	if hostPart == "" || !strings.Contains(hostPart, ".") || net.ParseIP(hostPart) != nil || hostutil.IsLocalOrPrivateHost(hostPart) {
		return "", &ValidationError{Message: fmt.Sprintf("許可ホストの形式が不正です: %s", raw)}
	}
	normalized, err := hostutil.ValidateAndNormalize(hostPart)
	if err != nil {
		return "", &ValidationError{Message: fmt.Sprintf("許可ホストの形式が不正です: %s", raw)}
	}
	if wildcard {
		return "*." + normalized, nil
	}
	return normalized, nil
}

func normalizeAllowedHosts(raw []string) ([]string, error) {
	if len(raw) > maxContactURLAllowedHosts {
		return nil, &ValidationError{Message: fmt.Sprintf("許可ホストは最大%d件まで登録できます", maxContactURLAllowedHosts)}
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, value := range raw {
		if strings.TrimSpace(value) == "" {
			continue
		}
		normalized, err := normalizeAllowedHost(value)
		if err != nil {
			return nil, err
		}
		if seen[normalized] {
			continue
		}
		seen[normalized] = true
		out = append(out, normalized)
	}
	return out, nil
}

func contactURLHostAllowed(host string, allowed []string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, entry := range allowed {
		if strings.HasPrefix(entry, "*.") {
			suffix := entry[1:]
			if len(host) > len(suffix) && strings.HasSuffix(host, suffix) {
				return true
			}
			continue
		}
		if host == entry {
			return true
		}
	}
	return false
}

func loadContactURLPolicy(settingRepo *repository.SettingRepo) (bool, []string, error) {
	restrict := false
	restrictSetting, err := settingRepo.Get(settingContactURLRestrict)
	if err != nil {
		return false, nil, err
	}
	if restrictSetting != nil && len(restrictSetting.Value) > 0 {
		if err := json.Unmarshal(restrictSetting.Value, &restrict); err != nil {
			return false, nil, err
		}
	}

	var hosts []string
	hostsSetting, err := settingRepo.Get(settingContactURLAllowedHosts)
	if err != nil {
		return false, nil, err
	}
	if hostsSetting != nil && len(hostsSetting.Value) > 0 {
		var raw []string
		if err := json.Unmarshal(hostsSetting.Value, &raw); err != nil {
			return false, nil, err
		}
		normalized, err := normalizeAllowedHosts(raw)
		if err != nil {
			return false, nil, err
		}
		hosts = normalized
	}
	return restrict, hosts, nil
}

func (s *EventService) validateContactURL(raw *string) (string, string, error) {
	value, host, err := normalizeContactURL(raw)
	if err != nil || value == "" {
		return value, host, err
	}
	restrict, allowedHosts, err := loadContactURLPolicy(s.settingRepo)
	if err != nil {
		return "", "", err
	}
	if restrict && !contactURLHostAllowed(host, allowedHosts) {
		return "", "", &ValidationError{Message: "この連絡ツールURLのホストは許可されていません"}
	}
	return value, host, nil
}

func (s *EventService) contactURLVisibleForUser(event *model.Event, currentUserID uuid.UUID) bool {
	if event == nil || event.ContactURL == nil {
		return false
	}
	if event.CreatorID == currentUserID {
		return true
	}
	_, host, err := normalizeContactURL(event.ContactURL)
	if err != nil {
		return false
	}
	restrict, allowedHosts, err := loadContactURLPolicy(s.settingRepo)
	if err != nil {
		return false
	}
	return !restrict || contactURLHostAllowed(host, allowedHosts)
}
