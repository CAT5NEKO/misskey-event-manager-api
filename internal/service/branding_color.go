package service

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strings"

	"miSchedule/internal/model"
	"miSchedule/internal/repository"
)

const (
	DefaultAccentColor = "#86b300"
	AccentSettingKey   = model.AccentColorSettingKey
)

var accentHexPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

var LowContrastThreshold = math.Round((ContrastWithWhite(DefaultAccentColor)-0.2)*10) / 10

type ThemeTokens struct {
	Accent       string
	Hover        string
	Subtle       string
	SubtleSolid  string
	OnAccent     string
	Focus        string
	AccentText   string
	AccentBorder string
}

func NormalizeAccentColor(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if !accentHexPattern.MatchString(trimmed) {
		return "", false
	}
	return strings.ToLower(trimmed), true
}

func ResolveAccentColor(settingRepo *repository.SettingRepo) string {
	if settingRepo == nil {
		return DefaultAccentColor
	}
	setting, err := settingRepo.Get(AccentSettingKey)
	if err != nil || setting == nil {
		return DefaultAccentColor
	}
	var raw string
	if err := json.Unmarshal(setting.Value, &raw); err != nil {
		return DefaultAccentColor
	}
	normalized, ok := NormalizeAccentColor(raw)
	if !ok {
		return DefaultAccentColor
	}
	return normalized
}

func DeriveTheme(accent string) ThemeTokens {
	normalized, ok := NormalizeAccentColor(accent)
	if !ok {
		normalized = DefaultAccentColor
	}
	if normalized == DefaultAccentColor {
		return ThemeTokens{
			Accent:       DefaultAccentColor,
			Hover:        "#789f00",
			Subtle:       "rgba(134, 179, 0, 0.15)",
			SubtleSolid:  "#edf4d9",
			OnAccent:     "#ffffff",
			Focus:        "rgba(134, 179, 0, 0.3)",
			AccentText:   DefaultAccentColor,
			AccentBorder: "transparent",
		}
	}
	r, g, b := parseHexRGB(normalized)
	h, s, l := rgbToHSL(r, g, b)

	hoverL := l - 0.08
	if l <= 0.12 {
		hoverL = l + 0.10
	}
	hoverL = clamp01(hoverL)
	hr, hg, hb := hslToRGB(h, s, hoverL)

	solidR := int(math.Round(float64(r)*0.15 + 255*0.85))
	solidG := int(math.Round(float64(g)*0.15 + 255*0.85))
	solidB := int(math.Round(float64(b)*0.15 + 255*0.85))

	lum := relativeLuminance(r, g, b)
	blackContrast := (lum + 0.05) / 0.05
	whiteContrast := 1.05 / (lum + 0.05)
	onAccent := "#ffffff"
	if blackContrast >= whiteContrast {
		onAccent = "#000000"
	}

	focusR, focusG, focusB := r, g, b
	focusL := l
	for contrastWithWhite(focusR, focusG, focusB) < 3.0 && focusL > 0 {
		focusL = clamp01(focusL - 0.02)
		focusR, focusG, focusB = hslToRGB(h, s, focusL)
	}

	border := "transparent"
	if contrastWithWhite(r, g, b) < LowContrastThreshold {
		border = "rgba(0, 0, 0, 0.25)"
	}

	return ThemeTokens{
		Accent:       normalized,
		Hover:        formatHex(hr, hg, hb),
		Subtle:       fmt.Sprintf("rgba(%d, %d, %d, 0.15)", r, g, b),
		SubtleSolid:  formatHex(solidR, solidG, solidB),
		OnAccent:     onAccent,
		Focus:        fmt.Sprintf("rgba(%d, %d, %d, 0.3)", focusR, focusG, focusB),
		AccentText:   deriveAccentText(r, g, b, solidR, solidG, solidB),
		AccentBorder: border,
	}
}

func deriveAccentText(r, g, b, solidR, solidG, solidB int) string {
	h, s, l := rgbToHSL(r, g, b)
	solidLum := relativeLuminance(solidR, solidG, solidB)
	textR, textG, textB := r, g, b
	textL := l
	for (contrastWithWhite(textR, textG, textB) < 4.5 || contrastWithLuminance(textR, textG, textB, solidLum) < 4.5) && textL > 0 {
		textL = clamp01(textL - 0.02)
		textR, textG, textB = hslToRGB(h, s, textL)
	}
	return formatHex(textR, textG, textB)
}

func ThemeCSS(tokens ThemeTokens) string {
	var b strings.Builder
	b.WriteString(":root {\n")
	b.WriteString("  --ds-color-accent: " + tokens.Accent + ";\n")
	b.WriteString("  --ds-color-accent-hover: " + tokens.Hover + ";\n")
	b.WriteString("  --ds-color-accent-subtle: " + tokens.Subtle + ";\n")
	b.WriteString("  --ds-color-accent-subtle-solid: " + tokens.SubtleSolid + ";\n")
	b.WriteString("  --ds-color-on-accent: " + tokens.OnAccent + ";\n")
	b.WriteString("  --ds-color-focus: " + tokens.Focus + ";\n")
	b.WriteString("  --ds-color-accent-text: " + tokens.AccentText + ";\n")
	b.WriteString("  --ds-color-accent-border: " + tokens.AccentBorder + ";\n")
	b.WriteString("}\n")
	return b.String()
}

func IconColorFor(accent string) string {
	normalized, ok := NormalizeAccentColor(accent)
	if !ok {
		normalized = DefaultAccentColor
	}
	if contrastWithWhiteFromHex(normalized) >= LowContrastThreshold {
		return normalized
	}
	return DeriveTheme(normalized).AccentText
}

func contrastWithWhiteFromHex(hex string) float64 {
	r, g, b := parseHexRGB(hex)
	return contrastWithWhite(r, g, b)
}

func ContrastWithWhite(accent string) float64 {
	normalized, ok := NormalizeAccentColor(accent)
	if !ok {
		normalized = DefaultAccentColor
	}
	r, g, b := parseHexRGB(normalized)
	return contrastWithWhite(r, g, b)
}

func parseHexRGB(hex string) (int, int, int) {
	r := hexNibble(hex[1])*16 + hexNibble(hex[2])
	g := hexNibble(hex[3])*16 + hexNibble(hex[4])
	b := hexNibble(hex[5])*16 + hexNibble(hex[6])
	return r, g, b
}

func hexNibble(c byte) int {
	if c >= '0' && c <= '9' {
		return int(c - '0')
	}
	if c >= 'a' && c <= 'f' {
		return int(c-'a') + 10
	}
	return int(c-'A') + 10
}

func formatHex(r, g, b int) string {
	return fmt.Sprintf("#%02x%02x%02x", clampByte(r), clampByte(g), clampByte(b))
}

func clampByte(v int) int {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func rgbToHSL(r, g, b int) (float64, float64, float64) {
	rf := float64(r) / 255
	gf := float64(g) / 255
	bf := float64(b) / 255
	max := math.Max(rf, math.Max(gf, bf))
	min := math.Min(rf, math.Min(gf, bf))
	l := (max + min) / 2
	if max == min {
		return 0, 0, l
	}
	d := max - min
	var s float64
	if l > 0.5 {
		s = d / (2 - max - min)
	} else {
		s = d / (max + min)
	}
	var h float64
	switch max {
	case rf:
		h = (gf - bf) / d
		if gf < bf {
			h += 6
		}
	case gf:
		h = (bf-rf)/d + 2
	default:
		h = (rf-gf)/d + 4
	}
	h /= 6
	return h, s, l
}

func hslToRGB(h, s, l float64) (int, int, int) {
	if s == 0 {
		v := int(math.Round(l * 255))
		return v, v, v
	}
	var q float64
	if l < 0.5 {
		q = l * (1 + s)
	} else {
		q = l + s - l*s
	}
	p := 2*l - q
	r := hueToChannel(p, q, h+1.0/3.0)
	g := hueToChannel(p, q, h)
	b := hueToChannel(p, q, h-1.0/3.0)
	return int(math.Round(r * 255)), int(math.Round(g * 255)), int(math.Round(b * 255))
}

func hueToChannel(p, q, t float64) float64 {
	if t < 0 {
		t += 1
	}
	if t > 1 {
		t -= 1
	}
	if t < 1.0/6.0 {
		return p + (q-p)*6*t
	}
	if t < 1.0/2.0 {
		return q
	}
	if t < 2.0/3.0 {
		return p + (q-p)*(2.0/3.0-t)*6
	}
	return p
}

func channelLuminance(v int) float64 {
	c := float64(v) / 255
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func relativeLuminance(r, g, b int) float64 {
	return 0.2126*channelLuminance(r) + 0.7152*channelLuminance(g) + 0.0722*channelLuminance(b)
}

func contrastWithWhite(r, g, b int) float64 {
	lum := relativeLuminance(r, g, b)
	return 1.05 / (lum + 0.05)
}

func contrastWithLuminance(r, g, b int, backgroundLuminance float64) float64 {
	lum := relativeLuminance(r, g, b)
	return (backgroundLuminance + 0.05) / (lum + 0.05)
}
