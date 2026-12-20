package hostutil

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

var ErrInvalidHost = errors.New("invalid instance host")

func IsLocalOrPrivateHost(host string) bool {
	normalized := Normalize(host)
	if normalized == "" {
		return true
	}
	hostname := normalized
	if splitHost, _, err := net.SplitHostPort(normalized); err == nil {
		hostname = splitHost
	}
	hostname = strings.TrimSuffix(strings.ToLower(strings.Trim(hostname, "[]")), ".")
	if hostname == "localhost" || strings.HasSuffix(hostname, ".localhost") ||
		strings.HasSuffix(hostname, ".local") || strings.HasSuffix(hostname, ".internal") {
		return true
	}
	if ip := net.ParseIP(hostname); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsUnspecified()
	}
	return false
}

func Normalize(host string) string {
	host = strings.TrimSpace(host)
	lower := strings.ToLower(host)
	if strings.HasPrefix(lower, "https://") {
		host = host[len("https://"):]
	} else if strings.HasPrefix(lower, "http://") {
		host = host[len("http://"):]
	}
	host = strings.TrimRight(host, "/")
	return strings.ToLower(host)
}

func ValidateAndNormalize(raw string) (string, error) {
	host := Normalize(raw)
	if host == "" || len(host) > 253 {
		return "", ErrInvalidHost
	}
	for _, r := range host {
		if r <= 0x20 || r == 0x7f {
			return "", ErrInvalidHost
		}
	}
	if strings.ContainsAny(host, "/\\?#@[]") {
		return "", ErrInvalidHost
	}
	hostname := host
	if strings.Count(host, ":") > 1 {
		return "", ErrInvalidHost
	}
	if strings.Contains(host, ":") {
		splitHost, port, err := net.SplitHostPort(host)
		if err != nil || splitHost == "" || port == "" {
			return "", ErrInvalidHost
		}
		portNum, err := strconv.Atoi(port)
		if err != nil || portNum < 1 || portNum > 65535 {
			return "", ErrInvalidHost
		}
		for _, r := range port {
			if r < '0' || r > '9' {
				return "", ErrInvalidHost
			}
		}
		hostname = splitHost
	}
	if !validHostname(hostname) {
		return "", ErrInvalidHost
	}
	return host, nil
}

func validHostname(hostname string) bool {
	if hostname == "" || len(hostname) > 253 || strings.HasSuffix(hostname, ".") {
		return false
	}
	labels := strings.Split(hostname, ".")
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}
