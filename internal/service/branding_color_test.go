package service

import (
	"strings"
	"testing"
)

func TestNormalizeAccentColor(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"#AABBCC", "#aabbcc"},
		{"  #123456 ", "#123456"},
		{"#86B300", "#86b300"},
	}
	for _, c := range valid {
		got, ok := NormalizeAccentColor(c.in)
		if !ok || got != c.want {
			t.Errorf("NormalizeAccentColor(%q) = (%q, %v), want (%q, true)", c.in, got, ok, c.want)
		}
	}
	invalid := []string{"", "#fff", "86b300", "#12345g", "#1234567", "red", "rgba(0,0,0,0.5)"}
	for _, in := range invalid {
		if _, ok := NormalizeAccentColor(in); ok {
			t.Errorf("NormalizeAccentColor(%q) accepted invalid value", in)
		}
	}
}

func TestDeriveThemeDefaultMatchesTokens(t *testing.T) {
	tokens := DeriveTheme(DefaultAccentColor)
	if tokens.Accent != "#86b300" || tokens.Hover != "#789f00" || tokens.OnAccent != "#ffffff" ||
		tokens.Subtle != "rgba(134, 179, 0, 0.15)" || tokens.SubtleSolid != "#edf4d9" ||
		tokens.Focus != "rgba(134, 179, 0, 0.3)" || tokens.AccentText != "#86b300" || tokens.AccentBorder != "transparent" {
		t.Errorf("default tokens changed: %+v", tokens)
	}
}

func TestDeriveThemeLightColorUsesDarkTextAndBorder(t *testing.T) {
	tokens := DeriveTheme("#FFFFFF")
	if tokens.OnAccent != "#000000" {
		t.Errorf("on-accent for white = %q, want #000000", tokens.OnAccent)
	}
	if tokens.AccentBorder == "transparent" {
		t.Errorf("very light accent must get a border")
	}
	r, g, b := parseHexRGB(tokens.AccentText)
	if got := contrastWithWhite(r, g, b); got < 4.49 {
		t.Errorf("accent text for white = %q contrast %.2f, want >= 4.5", tokens.AccentText, got)
	}
}

func TestDeriveThemeDarkColorUsesLightTextAndLightenedHover(t *testing.T) {
	tokens := DeriveTheme("#050505")
	if tokens.OnAccent != "#ffffff" {
		t.Errorf("on-accent for near black = %q, want #ffffff", tokens.OnAccent)
	}
	if tokens.Hover == tokens.Accent {
		t.Errorf("hover must differ from accent")
	}
	hr, hg, hb := parseHexRGB(tokens.Hover)
	if hr+hg+hb <= 15 {
		t.Errorf("hover for near black should lighten, got %s", tokens.Hover)
	}
	if tokens.AccentBorder != "transparent" {
		t.Errorf("dark accent must not get a border, got %q", tokens.AccentBorder)
	}
}

func TestDeriveThemeTextAndFocusMeetContrast(t *testing.T) {
	colors := []string{"#ffff00", "#00ff00", "#ff0000", "#cccccc", "#777777", "#0000ff"}
	for _, c := range append(colors, "#3366cc") {
		tokens := DeriveTheme(c)
		r, g, b := parseHexRGB(tokens.AccentText)
		if got := contrastWithWhite(r, g, b); got < 4.49 {
			t.Errorf("accent text contrast for %s = %.2f (%s), want >= 4.5", c, got, tokens.AccentText)
		}
		sr, sg, sb := parseHexRGB(tokens.SubtleSolid)
		solidLum := relativeLuminance(sr, sg, sb)
		if got := contrastWithLuminance(r, g, b, solidLum); got < 4.49 {
			t.Errorf("accent text on subtle solid contrast for %s = %.2f (%s), want >= 4.5", c, got, tokens.AccentText)
		}
		if tokens.AccentText == "" || tokens.OnAccent == "" || tokens.Focus == "" {
			t.Errorf("empty derived token for %s: %+v", c, tokens)
		}
	}
}

func TestLowContrastThresholdUsesDefaultAccent(t *testing.T) {
	if LowContrastThreshold != 2.3 {
		t.Errorf("threshold = %v, want 2.3", LowContrastThreshold)
	}
	if ContrastWithWhite(DefaultAccentColor) < LowContrastThreshold {
		t.Errorf("default accent must not be treated as low contrast")
	}
	if hasLow := ContrastWithWhite("#ffffff") < LowContrastThreshold; !hasLow {
		t.Errorf("white accent must be treated as low contrast")
	}
}

func TestIconColorFor(t *testing.T) {
	if got := IconColorFor("#336699"); got != "#336699" {
		t.Errorf("normal accent icon color = %q", got)
	}
	if got := IconColorFor("#ffffff"); got == "#ffffff" {
		t.Errorf("very light accent icon color must be adjusted")
	}
}

func TestThemeCSSContainsAllOverrides(t *testing.T) {
	css := ThemeCSS(DeriveTheme("#336699"))
	for _, name := range []string{
		"--ds-color-accent:",
		"--ds-color-accent-hover:",
		"--ds-color-accent-subtle:",
		"--ds-color-accent-subtle-solid:",
		"--ds-color-on-accent:",
		"--ds-color-focus:",
		"--ds-color-accent-text:",
		"--ds-color-accent-border:",
	} {
		if !strings.Contains(css, name) {
			t.Errorf("theme css missing %s: %s", name, css)
		}
	}
}
