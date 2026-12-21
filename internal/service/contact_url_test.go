package service

import (
	"strings"
	"testing"
)

func strPtr(v string) *string {
	return &v
}

func TestNormalizeContactURL(t *testing.T) {
	valid := []struct {
		name     string
		raw      *string
		wantURL  string
		wantHost string
	}{
		{name: "nil", raw: nil, wantURL: "", wantHost: ""},
		{name: "blank", raw: strPtr("   "), wantURL: "", wantHost: ""},
		{name: "discord", raw: strPtr("https://discord.gg/abc"), wantURL: "https://discord.gg/abc", wantHost: "discord.gg"},
		{name: "http default port", raw: strPtr(" http://example.com:80/chat "), wantURL: "http://example.com:80/chat", wantHost: "example.com"},
		{name: "https default port", raw: strPtr("https://example.com:443/path?x=1#frag"), wantURL: "https://example.com:443/path?x=1#frag", wantHost: "example.com"},
		{name: "uppercase host and trailing dot", raw: strPtr("https://EXAMPLE.COM./room"), wantURL: "https://EXAMPLE.COM./room", wantHost: "example.com"},
	}
	for _, c := range valid {
		c := c
		t.Run(c.name, func(t *testing.T) {
			gotURL, gotHost, err := normalizeContactURL(c.raw)
			if err != nil {
				t.Fatalf("normalizeContactURL: %v", err)
			}
			if gotURL != c.wantURL || gotHost != c.wantHost {
				t.Errorf("got (%q, %q), want (%q, %q)", gotURL, gotHost, c.wantURL, c.wantHost)
			}
		})
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"javascript", "javascript:alert(1)"},
		{"data", "data:text/html,<script>alert(1)</script>"},
		{"file", "file:///etc/passwd"},
		{"ftp", "ftp://example.com/file"},
		{"scheme relative", "//example.com/path"},
		{"no host", "https:///path"},
		{"credentials", "https://user:pass@example.com/path"},
		{"username only", "https://user@example.com/path"},
		{"localhost", "http://localhost:8080/path"},
		{"localhost suffix", "http://app.localhost/path"},
		{"local suffix", "http://printer.local/path"},
		{"internal suffix", "http://service.internal/path"},
		{"ipv4 loopback", "http://127.0.0.1/path"},
		{"ipv4 private", "http://10.0.0.1/path"},
		{"ipv4 link local", "http://169.254.1.1/path"},
		{"ipv4 public literal", "http://8.8.8.8/path"},
		{"ipv6 loopback", "http://[::1]/path"},
		{"ipv6 private", "http://[fd00::1]/path"},
		{"nonstandard port", "https://example.com:8443/path"},
		{"http nonstandard port", "http://example.com:8080/path"},
		{"space in host", "https://exa mple.com/path"},
		{"newline", "https://example.com/path\nLocation: x"},
		{"tab", "https://example.com/\tpath"},
		{"backslash", `https://example.com\@evil.com/path`},
		{"underscore host", "https://bad_host.example/path"},
		{"unicode host", "https://例え.テスト/path"},
		{"too long", "https://example.com/" + strings.Repeat("a", maxContactURLLength)},
	}
	for _, c := range invalid {
		c := c
		t.Run(c.name, func(t *testing.T) {
			if gotURL, gotHost, err := normalizeContactURL(&c.raw); err == nil {
				t.Errorf("normalizeContactURL(%q) accepted: (%q, %q)", c.raw, gotURL, gotHost)
			}
		})
	}
}

func TestNormalizeAllowedHostsAndMatching(t *testing.T) {
	valid := []struct {
		input string
		want  string
	}{
		{"example.com", "example.com"},
		{" Example.COM. ", "example.com"},
		{"*.Example.com", "*.example.com"},
		{"*.sub.example.com", "*.sub.example.com"},
	}
	for _, c := range valid {
		got, err := normalizeAllowedHost(c.input)
		if err != nil || got != c.want {
			t.Errorf("normalizeAllowedHost(%q) = (%q, %v), want (%q, nil)", c.input, got, err, c.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"https://example.com",
		"example.com/path",
		"example.com:443",
		"user@example.com",
		"localhost",
		"foo.localhost",
		"example.local",
		"example.internal",
		"127.0.0.1",
		"10.0.0.1",
		"8.8.8.8",
		"::1",
		"*",
		"*.com",
		"*.*.example.com",
		"bad_host.example",
		"exa mple.com",
		"例え.テスト",
	}
	for _, input := range invalid {
		if got, err := normalizeAllowedHost(input); err == nil {
			t.Errorf("normalizeAllowedHost(%q) accepted: %q", input, got)
		}
	}

	normalized, err := normalizeAllowedHosts([]string{
		"Discord.GG.", "discord.gg", "*.Example.com", " ", "slack.com",
	})
	if err != nil {
		t.Fatalf("normalizeAllowedHosts: %v", err)
	}
	want := []string{"discord.gg", "*.example.com", "slack.com"}
	if len(normalized) != len(want) {
		t.Fatalf("normalizeAllowedHosts = %v, want %v", normalized, want)
	}
	for i := range want {
		if normalized[i] != want[i] {
			t.Errorf("normalized[%d] = %q, want %q", i, normalized[i], want[i])
		}
	}

	tooMany := make([]string, maxContactURLAllowedHosts+1)
	for i := range tooMany {
		tooMany[i] = "host.example.com"
	}
	if _, err := normalizeAllowedHosts(tooMany); err == nil {
		t.Errorf("normalizeAllowedHosts accepted %d entries", len(tooMany))
	}

	allowed := []string{"discord.gg", "*.example.com"}
	cases := []struct {
		host string
		want bool
	}{
		{"discord.gg", true},
		{"DISCORD.GG.", true},
		{"sub.discord.gg", false},
		{"example.com", false},
		{"chat.example.com", true},
		{"a.b.example.com", true},
		{"evil-example.com", false},
		{"example.com.evil.com", false},
		{"notexample.com", false},
	}
	for _, c := range cases {
		if got := contactURLHostAllowed(c.host, allowed); got != c.want {
			t.Errorf("contactURLHostAllowed(%q) = %v, want %v", c.host, got, c.want)
		}
	}
}
