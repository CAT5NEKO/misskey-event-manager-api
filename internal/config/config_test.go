package config

import (
	"reflect"
	"testing"
)

func TestParseList(t *testing.T) {
	t.Run("empty returns nil", func(t *testing.T) {
		if got := parseList(""); got != nil {
			t.Fatalf("parseList(\"\") = %#v, want nil", got)
		}
	})

	t.Run("trims and strips empty entries", func(t *testing.T) {
		got := parseList("a,b, c ")
		want := []string{"a", "b", "c"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("parseList = %#v, want %#v", got, want)
		}
	})

	t.Run("ignores empty entries", func(t *testing.T) {
		got := parseList("a,, b , ,c,")
		want := []string{"a", "b", "c"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("parseList = %#v, want %#v", got, want)
		}
	})
}

func TestParseHostMap(t *testing.T) {
	t.Run("parses and trims pairs", func(t *testing.T) {
		got := parseHostMap("a=b,c = d")
		want := map[string]string{"a": "b", "c": "d"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("parseHostMap = %#v, want %#v", got, want)
		}
	})

	t.Run("ignores malformed entries", func(t *testing.T) {
		got := parseHostMap("a=b,broken,c = d,=noKey,noValue=")
		want := map[string]string{"a": "b", "c": "d"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("parseHostMap = %#v, want %#v (malformed entries must be dropped)", got, want)
		}
		if _, ok := got[""]; ok {
			t.Fatalf("empty key must be dropped, got %#v", got)
		}
		if _, ok := got["noValue"]; ok {
			t.Fatalf("empty value must be dropped, got %#v", got)
		}
	})

	t.Run("empty returns empty map", func(t *testing.T) {
		got := parseHostMap("")
		if got == nil {
			t.Fatal("parseHostMap(\"\") = nil, want non-nil empty map")
		}
		if len(got) != 0 {
			t.Fatalf("parseHostMap(\"\") = %#v, want empty", got)
		}
	})
}

func TestGetEnvInt(t *testing.T) {
	t.Run("parses digits", func(t *testing.T) {
		t.Setenv("TEST_ENV_INT", "123")
		if got := getEnvInt("TEST_ENV_INT", 99); got != 123 {
			t.Fatalf("getEnvInt = %d, want 123", got)
		}
	})

	t.Run("non-digit returns fallback", func(t *testing.T) {
		t.Setenv("TEST_ENV_INT", "12x3")
		if got := getEnvInt("TEST_ENV_INT", 99); got != 99 {
			t.Fatalf("getEnvInt = %d, want fallback 99", got)
		}
	})

	t.Run("empty returns fallback", func(t *testing.T) {
		t.Setenv("TEST_ENV_INT", "")
		if got := getEnvInt("TEST_ENV_INT", 42); got != 42 {
			t.Fatalf("getEnvInt = %d, want fallback 42", got)
		}
	})

	for _, v := range []string{"-5", "+5", "1.5"} {
		t.Setenv("TEST_ENV_INT", v)
		if got := getEnvInt("TEST_ENV_INT", 7); got != 7 {
			t.Errorf("getEnvInt(%q) = %d, want fallback 7", v, got)
		}
	}

	t.Run("zero is valid", func(t *testing.T) {
		t.Setenv("TEST_ENV_INT", "0")
		if got := getEnvInt("TEST_ENV_INT", 7); got != 0 {
			t.Fatalf("getEnvInt(0) = %d, want 0", got)
		}
	})
}

func TestGetEnvBool(t *testing.T) {
	truthy := []string{"true", "1", "yes", "TRUE", " Yes "}
	for _, v := range truthy {
		v := v
		t.Run("true_"+v, func(t *testing.T) {
			t.Setenv("TEST_ENV_BOOL", v)
			if !getEnvBool("TEST_ENV_BOOL", false) {
				t.Fatalf("getEnvBool(%q) = false, want true", v)
			}
		})
	}

	t.Run("false value", func(t *testing.T) {
		t.Setenv("TEST_ENV_BOOL", "false")
		if getEnvBool("TEST_ENV_BOOL", true) {
			t.Fatal("getEnvBool(\"false\") = true, want false")
		}
	})

	for _, v := range []string{"0", "no", "off", "falsey"} {
		t.Setenv("TEST_ENV_BOOL", v)
		if getEnvBool("TEST_ENV_BOOL", true) {
			t.Errorf("getEnvBool(%q) = true, want false", v)
		}
	}

	t.Run("empty uses fallback", func(t *testing.T) {
		t.Setenv("TEST_ENV_BOOL", "")
		if !getEnvBool("TEST_ENV_BOOL", true) {
			t.Fatal("getEnvBool(\"\") = false, want fallback true")
		}
		if getEnvBool("TEST_ENV_BOOL", false) {
			t.Fatal("getEnvBool(\"\") = true, want fallback false")
		}
	})
}

func TestConfigValidate(t *testing.T) {
	base := func() *Config {
		return &Config{
			JWTSecret:        "access-secret",
			JWTRefreshSecret: "refresh-secret",
			EncryptionKey:    "0123456789abcdef0123456789abcdef",
		}
	}
	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr bool
	}{
		{"valid", func(c *Config) {}, false},
		{"empty jwt secret", func(c *Config) { c.JWTSecret = "" }, true},
		{"empty refresh secret", func(c *Config) { c.JWTRefreshSecret = "" }, true},
		{"empty encryption key", func(c *Config) { c.EncryptionKey = "" }, true},
		{"secrets equal", func(c *Config) { c.JWTRefreshSecret = c.JWTSecret }, true},
		{"encryption key 15 chars", func(c *Config) { c.EncryptionKey = "0123456789abcde" }, true},
		{"encryption key exactly 16", func(c *Config) { c.EncryptionKey = "0123456789abcdef" }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base()
			tc.mutate(cfg)
			err := cfg.Validate()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Validate() err = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

func TestLoadDefaultsAndPublicURLTrim(t *testing.T) {
	for _, k := range []string{"PUBLIC_URL", "NOTIFICATION_INTERVAL", "PORT", "ALLOWED_ORIGINS", "DATABASE_URL"} {
		t.Setenv(k, "")
	}
	t.Setenv("PUBLIC_URL", "https://example.com/")
	cfg := Load()
	if cfg.PublicURL != "https://example.com" {
		t.Errorf("PublicURL = %q, want trailing slash trimmed", cfg.PublicURL)
	}
	if cfg.NotificationInterval != 60 {
		t.Errorf("NotificationInterval = %d, want default 60", cfg.NotificationInterval)
	}
	if cfg.Port != "8080" {
		t.Errorf("Port = %q, want default 8080", cfg.Port)
	}
}

func TestConfigResolveHost(t *testing.T) {
	cfg := &Config{
		HostResolveMap: map[string]string{
			"exact.example.com":         "10.0.0.1",
			"plain.example.com":         "10.0.0.2",
			"http://scheme.example.com": "10.0.0.3",
		},
	}

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"exact map hit", "exact.example.com", "10.0.0.1"},
		{"map key without scheme", "http://plain.example.com", "10.0.0.2"},
		{"https map key without scheme", "https://plain.example.com", "10.0.0.2"},
		{"map key with http prefix", "scheme.example.com", "10.0.0.3"},
		{"no match returns host unchanged", "unknown.example.com", "unknown.example.com"},
	}
	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			if got := cfg.ResolveHost(tt.in); got != tt.want {
				t.Fatalf("ResolveHost(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestConfigIsInstanceAllowed(t *testing.T) {
	cfg := &Config{AllowedInstances: []string{"Example.COM", "other.social"}}

	if !cfg.IsInstanceAllowed("example.com") {
		t.Fatal("IsInstanceAllowed should match case-insensitively")
	}
	if !cfg.IsInstanceAllowed("EXAMPLE.COM") {
		t.Fatal("IsInstanceAllowed should match case-insensitively")
	}
	if cfg.IsInstanceAllowed("unknown.social") {
		t.Fatal("IsInstanceAllowed should be false for unknown host")
	}

	empty := &Config{}
	if empty.IsInstanceAllowed("example.com") {
		t.Fatal("IsInstanceAllowed should be false when list is empty")
	}
}
