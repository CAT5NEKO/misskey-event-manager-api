package hostutil

import (
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := map[string]string{
		"  Example.COM/ ":          "example.com",
		"https://Example.COM/path": "example.com/path",
		"http://localhost:3000///": "localhost:3000",
	}
	for input, want := range cases {
		if got := Normalize(input); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestValidateAndNormalizeValidHosts(t *testing.T) {
	cases := map[string]string{
		"misskey.io":              "misskey.io",
		"https://Misskey.IO/":     "misskey.io",
		"localhost:3000":          "localhost:3000",
		"sub.example.co.jp:443":   "sub.example.co.jp:443",
		"xn--bcher-kva.example":   "xn--bcher-kva.example",
		"a-b.example.com":         "a-b.example.com",
		"http://Example.com:8080": "example.com:8080",
	}
	for input, want := range cases {
		got, err := ValidateAndNormalize(input)
		if err != nil || got != want {
			t.Errorf("ValidateAndNormalize(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
}

func TestValidateAndNormalizeRejectsInvalidHosts(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"example.com/path",
		"example.com?x=1",
		"example.com#frag",
		"user@example.com",
		"example.com:0",
		"example.com:65536",
		"example.com:abc",
		"example.com:",
		"exa mple.com",
		"example.com\r\nX-Test: 1",
		"example..com",
		".example.com",
		"example.com.",
		"-example.com",
		"example-.com",
		"example.com:3000:4000",
		"[::1]:3000",
		"exa_mple.com",
		"example.com\\evil",
		"localhost:3000/path",
	}
	for _, input := range cases {
		if got, err := ValidateAndNormalize(input); err == nil {
			t.Errorf("ValidateAndNormalize(%q) = %q, want error", input, got)
		}
	}
}

func TestIsLocalOrPrivateHost(t *testing.T) {
	locals := []string{
		"localhost", "localhost:3000", "http://localhost:3000/", "sub.localhost",
		"host.docker.internal", "metadata.google.internal", "misskey.local",
		"127.0.0.1", "127.0.0.1:3000", "10.0.0.1", "10.0.0.1:3000",
		"172.16.0.1", "192.168.1.1", "169.254.169.254", "0.0.0.0",
		"::1", "[::1]", "", "   ",
	}
	for _, host := range locals {
		if !IsLocalOrPrivateHost(host) {
			t.Errorf("IsLocalOrPrivateHost(%q) = false, want true", host)
		}
	}
	public := []string{"example.com", "misskey.io", "localhost.example.com", "8.8.8.8", "2001:4860:4860::8888"}
	for _, host := range public {
		if IsLocalOrPrivateHost(host) {
			t.Errorf("IsLocalOrPrivateHost(%q) = true, want false", host)
		}
	}
}

func TestValidateAndNormalizeLengthBoundaries(t *testing.T) {
	label63 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	host253 := label63 + "." + label63 + "." + label63 + "." + strings.Repeat("a", 61)
	if len(host253) != 253 {
		t.Fatalf("test host length = %d, want 253", len(host253))
	}
	if _, err := ValidateAndNormalize(host253); err != nil {
		t.Errorf("253-char host rejected: %v", err)
	}
	if _, err := ValidateAndNormalize(host253 + "b"); err == nil {
		t.Error("254-char host accepted")
	}
	if _, err := ValidateAndNormalize(strings.Repeat("a", 64) + ".example.com"); err == nil {
		t.Error("64-char label accepted")
	}
}
