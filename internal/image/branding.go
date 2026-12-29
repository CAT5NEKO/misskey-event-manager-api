package image

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"

	"golang.org/x/image/draw"
)

const (
	BrandingMaxInputBytes = 5 << 20
	BrandingIconSize      = 512
)

func validateBrandingInput(data []byte) (image.Image, error) {
	if len(data) == 0 {
		return nil, ErrEmptyImage
	}
	if len(data) > BrandingMaxInputBytes {
		return nil, ErrTooLarge
	}
	if !supportedFormat(data) {
		return nil, ErrUnsupportedFormat
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrInvalidImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxDimension || cfg.Height > MaxDimension {
		return nil, ErrInvalidImage
	}
	if cfg.Width*cfg.Height > MaxPixels {
		return nil, ErrInvalidImage
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrInvalidImage
	}
	return src, nil
}

func ProcessBrandingIcon(data []byte) ([]byte, error) {
	src, err := validateBrandingInput(data)
	if err != nil {
		return nil, err
	}
	cropped := cropToAspect(src, 1, 1)
	out := image.NewRGBA(image.Rect(0, 0, BrandingIconSize, BrandingIconSize))
	draw.CatmullRom.Scale(out, out.Bounds(), cropped, cropped.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ProcessBrandingOGP(data []byte) ([]byte, error) {
	src, err := validateBrandingInput(data)
	if err != nil {
		return nil, err
	}
	cropped := cropToAspect(src, OGPWidth, OGPHeight)
	out := image.NewRGBA(image.Rect(0, 0, OGPWidth, OGPHeight))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(out, out.Bounds(), cropped, cropped.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ResizeBrandingIcon(data []byte, size int) ([]byte, error) {
	if size < 1 || size > BrandingIconSize {
		return nil, ErrInvalidImage
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrInvalidImage
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(out, out.Bounds(), src, src.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func DefaultBrandingIcon(accent string, size int) ([]byte, error) {
	if size < 1 || size > BrandingIconSize {
		size = BrandingIconSize
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	drawCalendar(out, size/2, size/2, int(float64(size)*0.72), parseAccentHex(accent), color.RGBA{}, true)
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func DefaultBrandingOGP(accent string) ([]byte, error) {
	out := image.NewRGBA(image.Rect(0, 0, OGPWidth, OGPHeight))
	accentColor := parseAccentHex(accent)
	draw.Draw(out, out.Bounds(), image.NewUniform(accentColor), image.Point{}, draw.Src)
	fg := color.RGBA{255, 255, 255, 255}
	if contrastWhite(accentColor) < contrastBlack(accentColor) {
		fg = color.RGBA{0, 0, 0, 255}
	}
	drawCalendar(out, OGPWidth/2, OGPHeight/2, 300, fg, accentColor, false)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func drawCalendar(dst *image.RGBA, cx, cy, size int, fg, bg color.RGBA, transparentInner bool) {
	unit := float64(size) / 24.0
	originX := float64(cx) - float64(size)/2
	originY := float64(cy) - float64(size)/2
	rect := func(x0, y0, x1, y1, r float64, c color.RGBA) {
		fillRoundedRect(dst,
			int(math.Round(originX+x0*unit)),
			int(math.Round(originY+y0*unit)),
			int(math.Round(originX+x1*unit)),
			int(math.Round(originY+y1*unit)),
			r*unit, c)
	}
	rect(3, 4, 21, 21, 2.5, fg)
	if transparentInner {
		clearRoundedRect(dst,
			int(math.Round(originX+4.5*unit)),
			int(math.Round(originY+5.5*unit)),
			int(math.Round(originX+19.5*unit)),
			int(math.Round(originY+18*unit)),
			1.4*unit)
	} else {
		rect(4.5, 5.5, 19.5, 18, 1.4, bg)
	}
	rect(7, 1.5, 9, 6.5, 0.8, fg)
	rect(15, 1.5, 17, 6.5, 0.8, fg)
	rect(3, 8.6, 21, 10.2, 0.4, fg)
	rect(12, 12, 17, 16, 1.0, fg)
}

func fillRoundedRect(dst *image.RGBA, x0, y0, x1, y1 int, radius float64, c color.RGBA) {
	if x0 > x1 {
		x0, x1 = x1, x0
	}
	if y0 > y1 {
		y0, y1 = y1, y0
	}
	r := radius
	if r < 0 {
		r = 0
	}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if insideRoundedRect(float64(x)+0.5, float64(y)+0.5, float64(x0), float64(y0), float64(x1), float64(y1), r) {
				blendPixel(dst, x, y, c)
			}
		}
	}
}

func clearRoundedRect(dst *image.RGBA, x0, y0, x1, y1 int, radius float64) {
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if insideRoundedRect(float64(x)+0.5, float64(y)+0.5, float64(x0), float64(y0), float64(x1), float64(y1), radius) {
				dst.SetRGBA(x, y, color.RGBA{0, 0, 0, 0})
			}
		}
	}
}

func insideRoundedRect(px, py, x0, y0, x1, y1, r float64) bool {
	if r > (x1-x0)/2 {
		r = (x1 - x0) / 2
	}
	if r > (y1-y0)/2 {
		r = (y1 - y0) / 2
	}
	if r <= 0 {
		return true
	}
	cx := px
	if px < x0+r {
		cx = x0 + r
	} else if px > x1-r {
		cx = x1 - r
	}
	cy := py
	if py < y0+r {
		cy = y0 + r
	} else if py > y1-r {
		cy = y1 - r
	}
	dx := px - cx
	dy := py - cy
	return dx*dx+dy*dy <= r*r
}

func blendPixel(dst *image.RGBA, x, y int, c color.RGBA) {
	if !image.Pt(x, y).In(dst.Bounds()) {
		return
	}
	if c.A == 255 {
		dst.SetRGBA(x, y, c)
		return
	}
	dst.SetRGBA(x, y, c)
}

func parseAccentHex(hex string) color.RGBA {
	if len(hex) != 7 || hex[0] != '#' {
		return color.RGBA{0x86, 0xb3, 0x00, 255}
	}
	nibble := func(c byte) int {
		switch {
		case c >= '0' && c <= '9':
			return int(c - '0')
		case c >= 'a' && c <= 'f':
			return int(c-'a') + 10
		case c >= 'A' && c <= 'F':
			return int(c-'A') + 10
		default:
			return 0
		}
	}
	return color.RGBA{
		uint8(nibble(hex[1])*16 + nibble(hex[2])),
		uint8(nibble(hex[3])*16 + nibble(hex[4])),
		uint8(nibble(hex[5])*16 + nibble(hex[6])),
		255,
	}
}

func relativeLuminanceRGBA(c color.RGBA) float64 {
	conv := func(v uint8) float64 {
		s := float64(v) / 255
		if s <= 0.04045 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*conv(c.R) + 0.7152*conv(c.G) + 0.0722*conv(c.B)
}

func contrastWhite(c color.RGBA) float64 {
	return 1.05 / (relativeLuminanceRGBA(c) + 0.05)
}

func contrastBlack(c color.RGBA) float64 {
	return (relativeLuminanceRGBA(c) + 0.05) / 0.05
}
