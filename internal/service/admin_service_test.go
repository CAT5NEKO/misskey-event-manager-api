package service

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeSettingValueAppName(t *testing.T) {
	valid := []struct {
		name string
		raw  string
		want string
	}{
		{"plain", `"MyApp"`, "MyApp"},
		{"trims surrounding whitespace", `"  My App  "`, "My App"},
		{"keeps special characters", `"<My & \"App\"> $1"`, `<My & "App"> $1`},
		{"japanese 100 chars", `"` + strings.Repeat("あ", 100) + `"`, strings.Repeat("あ", 100)},
	}
	for _, c := range valid {
		t.Run(c.name, func(t *testing.T) {
			got, err := normalizeSettingValue("app.name", json.RawMessage(c.raw))
			if err != nil {
				t.Fatalf("normalizeSettingValue: %v", err)
			}
			var decoded string
			if err := json.Unmarshal(got, &decoded); err != nil {
				t.Fatalf("unmarshal result: %v", err)
			}
			if decoded != c.want {
				t.Errorf("got %q, want %q", decoded, c.want)
			}
		})
	}

	invalid := []struct {
		name string
		raw  string
	}{
		{"not a string", `123`},
		{"empty", `""`},
		{"whitespace only", `"   "`},
		{"newline", `"My\nApp"`},
		{"tab inside", `"My\tApp"`},
		{"null char", `"My\u0000App"`},
		{"101 runes", `"` + strings.Repeat("あ", 101) + `"`},
	}
	for _, c := range invalid {
		t.Run(c.name, func(t *testing.T) {
			_, err := normalizeSettingValue("app.name", json.RawMessage(c.raw))
			if err == nil {
				t.Fatalf("expected validation error")
			}
			var ve *ValidationError
			if !isValidationError(err, &ve) {
				t.Errorf("expected ValidationError, got %T", err)
			}
		})
	}
}

func TestResolveAppNameValue(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"custom", `"  My App  "`, "My App"},
		{"special chars", `"<My & \"App\"> $1"`, `<My & "App"> $1`},
		{"empty", `""`, DefaultAppName},
		{"whitespace", `"   "`, DefaultAppName},
		{"control char", `"Bad\nName"`, DefaultAppName},
		{"invalid json", `not-json`, DefaultAppName},
		{"non string", `123`, DefaultAppName},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := resolveAppNameValue([]byte(c.raw)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestNormalizeSettingValueAccentColor(t *testing.T) {
	got, err := normalizeSettingValue(AccentSettingKey, json.RawMessage(`"#AABBCC"`))
	if err != nil {
		t.Fatalf("normalize accent: %v", err)
	}
	var decoded string
	if err := json.Unmarshal(got, &decoded); err != nil {
		t.Fatalf("unmarshal accent: %v", err)
	}
	if decoded != "#aabbcc" {
		t.Errorf("accent = %q, want #aabbcc", decoded)
	}
	for _, raw := range []string{`"red"`, `"#fff"`, `123`, `"#gggggg"`} {
		if _, err := normalizeSettingValue(AccentSettingKey, json.RawMessage(raw)); err == nil {
			t.Errorf("accent %s accepted", raw)
		}
	}
}

func isValidationError(err error, target **ValidationError) bool {
	ve, ok := err.(*ValidationError)
	if ok {
		*target = ve
	}
	return ok
}
