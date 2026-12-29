package image

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func fixturePNG(t *testing.T, w, h int, transparent bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint8(255)
			if transparent && x < w/2 {
				a = 0
			}
			img.SetRGBA(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 80, a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func fixtureJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{uint8(x % 256), 120, uint8(y % 256), 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func TestProcessBrandingIconProducesExactSquare(t *testing.T) {
	out, err := ProcessBrandingIcon(fixturePNG(t, 900, 600, true))
	if err != nil {
		t.Fatalf("ProcessBrandingIcon: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("output is not png: %v", err)
	}
	if img.Bounds().Dx() != BrandingIconSize || img.Bounds().Dy() != BrandingIconSize {
		t.Errorf("dims = %dx%d, want 512x512", img.Bounds().Dx(), img.Bounds().Dy())
	}
	_, _, _, a := img.At(0, 0).RGBA()
	if a != 0 {
		t.Errorf("transparent source should preserve alpha, got %d", a)
	}
}

func TestProcessBrandingOGPProducesFixedSizeJPEG(t *testing.T) {
	out, err := ProcessBrandingOGP(fixtureJPEG(t, 2000, 1000))
	if err != nil {
		t.Fatalf("ProcessBrandingOGP: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("output is not jpeg: %v", err)
	}
	if cfg.Width != OGPWidth || cfg.Height != OGPHeight {
		t.Errorf("dims = %dx%d, want %dx%d", cfg.Width, cfg.Height, OGPWidth, OGPHeight)
	}
}

func TestBrandingImageValidation(t *testing.T) {
	webp := append([]byte{'R', 'I', 'F', 'F', 0, 0, 0, 0, 'W', 'E', 'B', 'P'}, make([]byte, 16)...)
	if _, err := ProcessBrandingIcon(webp); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("webp err = %v, want ErrUnsupportedFormat", err)
	}
	if _, err := ProcessBrandingOGP(nil); !errors.Is(err, ErrEmptyImage) {
		t.Errorf("empty err = %v, want ErrEmptyImage", err)
	}
	big := make([]byte, BrandingMaxInputBytes+1)
	if _, err := ProcessBrandingIcon(big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big err = %v, want ErrTooLarge", err)
	}
	if _, err := ProcessBrandingIcon([]byte("not an image")); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("garbage err = %v, want ErrUnsupportedFormat", err)
	}
}

func TestDefaultBrandingAssets(t *testing.T) {
	icon, err := DefaultBrandingIcon("#336699", 512)
	if err != nil {
		t.Fatalf("DefaultBrandingIcon: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		t.Fatalf("default icon decode: %v", err)
	}
	if img.Bounds().Dx() != 512 || img.Bounds().Dy() != 512 {
		t.Errorf("default icon dims = %v", img.Bounds())
	}
	opaque := 0
	for y := 0; y < 512; y++ {
		for x := 0; x < 512; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a > 0 {
				opaque++
			}
		}
	}
	if opaque == 0 {
		t.Errorf("default icon should draw a visible calendar")
	}
	ogp, err := DefaultBrandingOGP("#336699")
	if err != nil {
		t.Fatalf("DefaultBrandingOGP: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(ogp))
	if err != nil {
		t.Fatalf("default ogp decode: %v", err)
	}
	if cfg.Width != OGPWidth || cfg.Height != OGPHeight {
		t.Errorf("default ogp dims = %dx%d", cfg.Width, cfg.Height)
	}
}

func TestResizeBrandingIcon(t *testing.T) {
	icon, err := DefaultBrandingIcon("#336699", 512)
	if err != nil {
		t.Fatalf("DefaultBrandingIcon: %v", err)
	}
	resized, err := ResizeBrandingIcon(icon, 192)
	if err != nil {
		t.Fatalf("ResizeBrandingIcon: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(resized))
	if err != nil {
		t.Fatalf("decode resized: %v", err)
	}
	if img.Bounds().Dx() != 192 || img.Bounds().Dy() != 192 {
		t.Errorf("resized dims = %v", img.Bounds())
	}
}
