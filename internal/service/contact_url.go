package service

import (
	"net"
	"net/url"
	"strings"
	"unicode"

	"miSchedule/internal/hostutil"
)

const maxContactURLLength = 2048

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
