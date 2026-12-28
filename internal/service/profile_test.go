package service

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizeProfileBio(t *testing.T) {
	got, err := normalizeProfileBio("  hello\r\nworld  ")
	if err != nil || got != "hello\nworld" {
		t.Fatalf("normalize = %q, %v", got, err)
	}
	emoji := strings.Repeat("😀", 1500)
	got, err = normalizeProfileBio(emoji)
	if err != nil || utf8.RuneCountInString(got) != 1500 {
		t.Fatalf("1500 emoji should be accepted: runes=%d err=%v", utf8.RuneCountInString(got), err)
	}
	family := "👨‍👩‍👧‍👦"
	if got, err := normalizeProfileBio(family); err != nil || got != family {
		t.Fatalf("ZWJ emoji should be accepted: got=%q err=%v", got, err)
	}
	cases := []struct {
		name string
		in   string
	}{
		{"too long", strings.Repeat("あ", 1501)},
		{"bidi", "abc\u202edef"},
		{"zero width space", "abc\u200bdef"},
		{"line separator", "abc\u2028def"},
		{"nul", "abc\x00def"},
		{"tab", "abc\tdef"},
		{"c1 control", "abc\u0085def"},
		{"invalid utf8", string([]byte{0xff, 0xfe})},
	}
	for _, tc := range cases {
		if _, err := normalizeProfileBio(tc.in); err == nil {
			t.Errorf("%s: expected validation error", tc.name)
		}
	}
	if got, err := normalizeProfileBio("   \n\t "); err != nil || got != "" {
		t.Errorf("whitespace only = %q, %v", got, err)
	}
}

func TestBuildMisskeyProfileURL(t *testing.T) {
	got, err := buildMisskeyProfileURL("Misskey.EXAMPLE:443/", "alice?x")
	if err != nil {
		t.Fatalf("build url: %v", err)
	}
	if got != "https://misskey.example:443/@alice%3Fx" {
		t.Errorf("url = %q", got)
	}
	if _, err := buildMisskeyProfileURL("misskey.example/path", "alice"); err == nil {
		t.Error("invalid host should fail")
	}
	if _, err := buildMisskeyProfileURL("misskey.example", ""); err == nil {
		t.Error("empty username should fail")
	}
}
