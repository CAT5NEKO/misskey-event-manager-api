package image

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
)

func jpegBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func transparentPNGBytes(w, h int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

func pngHeaderWithSize(w, h uint32) []byte {
	var b bytes.Buffer
	b.Write([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A})

	var ihdr bytes.Buffer
	binary.Write(&ihdr, binary.BigEndian, w)
	binary.Write(&ihdr, binary.BigEndian, h)
	ihdr.Write([]byte{8, 2, 0, 0, 0})

	chunk := append([]byte("IHDR"), ihdr.Bytes()...)
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(ihdr.Bytes())))
	b.Write(length[:])
	b.Write(chunk)
	var crc [4]byte
	binary.BigEndian.PutUint32(crc[:], crc32.ChecksumIEEE(chunk))
	b.Write(crc[:])
	return b.Bytes()
}

func decodeJPEG(t *testing.T, data []byte) (image.Image, int, int) {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("output is not a valid JPEG: %v", err)
	}
	return img, img.Bounds().Dx(), img.Bounds().Dy()
}

func TestSanitizeOGPDownscalesLargeImage(t *testing.T) {
	out, w, h, err := SanitizeOGP(jpegBytes(1600, 900))
	if err != nil {
		t.Fatalf("SanitizeOGP: %v", err)
	}
	_, dw, dh := decodeJPEG(t, out)
	if w != OGPWidth || h != OGPHeight || dw != OGPWidth || dh != OGPHeight {
		t.Errorf("dimensions = %dx%d (reported %dx%d), want %dx%d", dw, dh, w, h, OGPWidth, OGPHeight)
	}
}

func TestSanitizeOGPDownscalesLargeSquare(t *testing.T) {
	out, w, h, err := SanitizeOGP(jpegBytes(1600, 1600))
	if err != nil {
		t.Fatalf("SanitizeOGP: %v", err)
	}
	_, dw, dh := decodeJPEG(t, out)
	if w != OGPWidth || h != OGPHeight || dw != OGPWidth || dh != OGPHeight {
		t.Errorf("dimensions = %dx%d (reported %dx%d), want %dx%d", dw, dh, w, h, OGPWidth, OGPHeight)
	}
}

func TestSanitizeOGPKeepsSmallImageNatural(t *testing.T) {
	for _, tc := range []struct {
		name  string
		srcW  int
		srcH  int
		wantW int
		wantH int
	}{
		{"landscape", 800, 400, 800, 400},
		{"square", 400, 400, 400, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, w, h, err := SanitizeOGP(jpegBytes(tc.srcW, tc.srcH))
			if err != nil {
				t.Fatalf("SanitizeOGP: %v", err)
			}
			if w != tc.wantW || h != tc.wantH {
				t.Errorf("reported = %dx%d, want %dx%d", w, h, tc.wantW, tc.wantH)
			}
			_, dw, dh := decodeJPEG(t, out)
			if dw != tc.wantW || dh != tc.wantH {
				t.Errorf("decoded = %dx%d, want %dx%d", dw, dh, tc.wantW, tc.wantH)
			}
		})
	}
}

func TestSanitizeOGPNeverUpscales(t *testing.T) {
	for _, tc := range []struct {
		name string
		srcW int
		srcH int
	}{
		{"tall", 900, 1600},
		{"wide", 2000, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, w, h, err := SanitizeOGP(jpegBytes(tc.srcW, tc.srcH))
			if err != nil {
				t.Fatalf("SanitizeOGP: %v", err)
			}
			if w > tc.srcW || h > tc.srcH {
				t.Errorf("upscaled beyond source: %dx%d -> %dx%d", tc.srcW, tc.srcH, w, h)
			}
			if w > OGPWidth || h > OGPHeight {
				t.Errorf("exceeded OGP bounds: %dx%d", w, h)
			}
			_, _, _ = decodeJPEG(t, out)
		})
	}
}

func TestSanitizeOGPStripsEXIF(t *testing.T) {
	raw := jpegBytes(800, 400)
	exif := []byte("Exif\x00\x00fake-exif-metadata")
	payload := append(exif, []byte("some personal info")...)
	var app1 []byte
	app1 = append(app1, 0xFF, 0xE1)
	var length [2]byte
	binary.BigEndian.PutUint16(length[:], uint16(len(payload)+2))
	app1 = append(app1, length[:]...)
	app1 = append(app1, payload...)

	injected := append([]byte{0xFF, 0xD8}, app1...)
	injected = append(injected, raw[2:]...)

	out, _, _, err := SanitizeOGP(injected)
	if err != nil {
		t.Fatalf("SanitizeOGP: %v", err)
	}
	if bytes.Contains(out, []byte("Exif")) {
		t.Errorf("EXIF metadata must be stripped from output")
	}
}

func TestSanitizeOGPFlattensTransparency(t *testing.T) {
	out, _, _, err := SanitizeOGP(transparentPNGBytes(400, 400))
	if err != nil {
		t.Fatalf("SanitizeOGP: %v", err)
	}
	img, _, _ := decodeJPEG(t, out)
	r, g, b, _ := img.At(0, 0).RGBA()
	if r < 0xf000 || g < 0xf000 || b < 0xf000 {
		t.Errorf("transparent pixels must flatten to white, got (%x,%x,%x)", r, g, b)
	}
}

func TestSanitizeOGPRejectsUnsupportedFormat(t *testing.T) {
	gif := []byte("GIF89a" + "xxxx")
	if _, _, _, err := SanitizeOGP(gif); !errors.Is(err, ErrUnsupportedFormat) {
		t.Errorf("expected ErrUnsupportedFormat, got %v", err)
	}

	fake := []byte{0xFF, 0xD8, 0xFF, 0x00, 0x01, 0x02}
	if _, _, _, err := SanitizeOGP(fake); err == nil {
		t.Errorf("expected error for malformed JPEG")
	}
}

func TestSanitizeOGPRejectsEmptyAndOversized(t *testing.T) {
	if _, _, _, err := SanitizeOGP(nil); !errors.Is(err, ErrEmptyImage) {
		t.Errorf("expected ErrEmptyImage, got %v", err)
	}

	big := append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, MaxInputBytes+1)...)
	if _, _, _, err := SanitizeOGP(big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("expected ErrTooLarge, got %v", err)
	}
}

func TestSanitizeOGPRejectsHugeDimensions(t *testing.T) {
	if _, _, _, err := SanitizeOGP(pngHeaderWithSize(9000, 10)); !errors.Is(err, ErrInvalidImage) {
		t.Errorf("expected ErrInvalidImage for oversized width, got %v", err)
	}

	if _, _, _, err := SanitizeOGP(pngHeaderWithSize(8000, 6000)); !errors.Is(err, ErrInvalidImage) {
		t.Errorf("expected ErrInvalidImage for oversized pixel count, got %v", err)
	}
}
