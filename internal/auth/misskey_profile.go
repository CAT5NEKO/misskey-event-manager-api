package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"miSchedule/internal/config"
	"miSchedule/internal/hostutil"
	"miSchedule/internal/netguard"
)

const (
	misskeyProfileTimeout     = 10 * time.Second
	maxMisskeyProfileResponse = 1 << 20
)

type MisskeyAPIError struct {
	StatusCode int
}

func (e *MisskeyAPIError) Error() string {
	return fmt.Sprintf("misskey api returned status %d", e.StatusCode)
}

type MisskeyProfileClient struct {
	cfg *config.Config
}

func NewMisskeyProfileClient(cfg *config.Config) *MisskeyProfileClient {
	return &MisskeyProfileClient{cfg: cfg}
}

func (c *MisskeyProfileClient) endpoint(host string) (*url.URL, error) {
	normalizedHost, err := hostutil.ValidateAndNormalize(host)
	if err != nil {
		return nil, err
	}
	raw := strings.TrimRight(c.cfg.ResolveHost(normalizedHost), "/")
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		scheme := "https"
		if c.cfg.IsDev() {
			scheme = "http"
		}
		raw = scheme + "://" + raw
	}
	parsed, err := url.Parse(raw + "/api/i")
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("invalid misskey instance url")
	}
	if parsed.Scheme != "https" && !c.cfg.IsDev() {
		return nil, fmt.Errorf("https is required")
	}
	return parsed, nil
}

func (c *MisskeyProfileClient) FetchBio(ctx context.Context, host, token string) (string, error) {
	if token == "" {
		return "", fmt.Errorf("missing misskey token")
	}
	endpoint, err := c.endpoint(host)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader("{}"))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)

	client := &http.Client{
		Timeout: misskeyProfileTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			if req.URL.Scheme != endpoint.Scheme || req.URL.Host != endpoint.Host {
				return fmt.Errorf("redirect target is not allowed")
			}
			return nil
		},
	}
	if !c.cfg.IsDev() {
		client.Transport = netguard.PrivateBlockedTransport(misskeyProfileTimeout)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &MisskeyAPIError{StatusCode: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMisskeyProfileResponse+1))
	if err != nil {
		return "", err
	}
	if len(body) > maxMisskeyProfileResponse {
		return "", fmt.Errorf("misskey response is too large")
	}
	var payload struct {
		Description json.RawMessage `json:"description"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", fmt.Errorf("invalid misskey response: %w", err)
	}
	if len(payload.Description) == 0 || string(payload.Description) == "null" {
		return "", nil
	}
	var bio string
	if err := json.Unmarshal(payload.Description, &bio); err != nil {
		return "", nil
	}
	return bio, nil
}
