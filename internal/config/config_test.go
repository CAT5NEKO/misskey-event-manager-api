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
		if got["a"] != "b" || got["c"] != "d" {
			t.Fatalf("parseHostMap missing expected pairs: %#v", got)
		}
		if _, ok := got["broken"]; ok {
			t.Fatalf("parseHostMap should ignore entry without '=', got %#v", got)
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
