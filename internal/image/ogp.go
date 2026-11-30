package image

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"math"

	"golang.org/x/image/draw"
)

const (
	MaxInputBytes = 10 << 20
	OGPWidth      = 1200
	OGPHeight     = 630
	MaxDimension  = 8000
	MaxPixels     = 40_000_000
)

var (
	ErrEmptyImage        = errors.New("empty image")
	ErrTooLarge          = errors.New("image too large")
	ErrUnsupportedFormat = errors.New("unsupported image format")
	ErrInvalidImage      = errors.New("invalid image")
)

func SanitizeOGP(data []byte) ([]byte, int, int, error) {
	if len(data) == 0 {
		return nil, 0, 0, ErrEmptyImage
	}
	if len(data) > MaxInputBytes {
		return nil, 0, 0, ErrTooLarge
	}
	if !supportedFormat(data) {
		return nil, 0, 0, ErrUnsupportedFormat
	}

	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, ErrInvalidImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > MaxDimension || cfg.Height > MaxDimension {
		return nil, 0, 0, ErrInvalidImage
	}
	if cfg.Width*cfg.Height > MaxPixels {
		return nil, 0, 0, ErrInvalidImage
	}

	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, ErrInvalidImage
	}

	sw, sh := src.Bounds().Dx(), src.Bounds().Dy()
	drawSrc := src
	ow, oh := sw, sh
	if sw > OGPWidth || sh > OGPHeight {
		drawSrc = cropToAspect(src, OGPWidth, OGPHeight)
		cw, ch := drawSrc.Bounds().Dx(), drawSrc.Bounds().Dy()
		ow, oh = OGPWidth, OGPHeight
		if cw < OGPWidth || ch < OGPHeight {
			ow, oh = cw, ch
		}
	}

	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	if drawSrc.Bounds().Dx() == ow && drawSrc.Bounds().Dy() == oh {
		draw.Draw(out, out.Bounds(), drawSrc, drawSrc.Bounds().Min, draw.Over)
	} else {
		draw.CatmullRom.Scale(out, out.Bounds(), drawSrc, drawSrc.Bounds(), draw.Over, nil)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: 85}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), ow, oh, nil
}

func supportedFormat(data []byte) bool {
	if len(data) >= 3 && data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return true
	}
	pngSig := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	if len(data) >= len(pngSig) && bytes.Equal(data[:len(pngSig)], pngSig) {
		return true
	}
	return false
}

func cropToAspect(src image.Image, tw, th int) *image.RGBA {
	sb := src.Bounds()
	sw := sb.Dx()
	sh := sb.Dy()
	targetRatio := float64(tw) / float64(th)
	srcRatio := float64(sw) / float64(sh)

	var cw, ch int
	if srcRatio > targetRatio {
		ch = sh
		cw = int(math.Round(float64(sh) * targetRatio))
	} else {
		cw = sw
		ch = int(math.Round(float64(sw) / targetRatio))
	}
	if cw < 1 {
		cw = 1
	}
	if ch < 1 {
		ch = 1
	}

	x0 := sb.Min.X + (sw-cw)/2
	y0 := sb.Min.Y + (sh-ch)/2

	crop := image.NewRGBA(image.Rect(0, 0, cw, ch))
	draw.Draw(crop, crop.Bounds(), src, image.Point{x0, y0}, draw.Src)
	return crop
}
