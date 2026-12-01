package integration

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"sync"
	"testing"

	"miSchedule/internal/model"
	"miSchedule/internal/service"

	"github.com/google/uuid"
)

func validJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, nil); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

func TestSetEventImageRequiresExistingEvent(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	err := svc.SetEventImage(uuid.New(), creator, false, validJPEG(t, 1600, 900), "127.0.0.1", "ua")
	if !errors.Is(err, service.ErrEventNotFound) {
		t.Fatalf("err = %v, want ErrEventNotFound (upload must follow creation)", err)
	}
}

func TestSetEventImageRejectsNonOwner(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	other := seedUser(t, db, "other")
	svc := newService(t, db)

	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "ogp",
		"notification_timing": []any{},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.SetEventImage(ev.ID, other, false, validJPEG(t, 1600, 900), "127.0.0.1", "ua"); !errors.Is(err, service.ErrPermissionDenied) {
		t.Fatalf("err = %v, want ErrPermissionDenied", err)
	}
	if err := svc.SetEventImage(ev.ID, other, true, validJPEG(t, 1600, 900), "127.0.0.1", "ua"); err != nil {
		t.Fatalf("admin SetEventImage: %v", err)
	}
}

func TestSetEventImagePersistsAndDeletes(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "ogp",
		"notification_timing": []any{},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.SetEventImage(ev.ID, creator, false, validJPEG(t, 800, 400), "127.0.0.1", "ua"); err != nil {
		t.Fatalf("SetEventImage: %v", err)
	}

	img, err := svc.GetEventImage(ev.ID)
	if err != nil {
		t.Fatalf("GetEventImage: %v", err)
	}
	if len(img) == 0 {
		t.Fatal("image not stored")
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(img))
	if err != nil {
		t.Fatalf("stored image is not a valid JPEG: %v", err)
	}
	if cfg.Width != 800 || cfg.Height != 400 {
		t.Errorf("dims = %dx%d, want 800x400 (must not upscale small images)", cfg.Width, cfg.Height)
	}

	title, hasImage, _, width, height, err := svc.OGPMeta(ev.ID)
	if err != nil {
		t.Fatalf("OGPMeta: %v", err)
	}
	if title != "ogp" || !hasImage || width != 800 || height != 400 {
		t.Errorf("OGPMeta = (%q, %v, %d, %d), want (ogp, true, 800, 400)", title, hasImage, width, height)
	}

	if err := svc.DeleteEventImage(ev.ID, creator, false, "127.0.0.1", "ua"); err != nil {
		t.Fatalf("DeleteEventImage: %v", err)
	}
	img, err = svc.GetEventImage(ev.ID)
	if err != nil {
		t.Fatalf("GetEventImage after delete: %v", err)
	}
	if len(img) != 0 {
		t.Errorf("image not cleared, got %d bytes", len(img))
	}
	_, hasImage, _, _, _, err = svc.OGPMeta(ev.ID)
	if err != nil {
		t.Fatalf("OGPMeta after delete: %v", err)
	}
	if hasImage {
		t.Error("hasImage = true after delete, want false")
	}
}

func TestSetEventImageDownscalesLargeImage(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "ogp",
		"notification_timing": []any{},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	if err := svc.SetEventImage(ev.ID, creator, false, validJPEG(t, 1600, 900), "127.0.0.1", "ua"); err != nil {
		t.Fatalf("SetEventImage: %v", err)
	}
	img, err := svc.GetEventImage(ev.ID)
	if err != nil {
		t.Fatalf("GetEventImage: %v", err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(img))
	if err != nil {
		t.Fatalf("stored image: %v", err)
	}
	if cfg.Width != 1200 || cfg.Height != 630 {
		t.Errorf("dims = %dx%d, want 1200x630", cfg.Width, cfg.Height)
	}
}

func TestSetEventImageConcurrentUploads(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	creator := seedUser(t, db, "creator")
	svc := newService(t, db)

	in := makeInput[model.CreateEventInput](t, map[string]any{
		"title":               "ogp",
		"notification_timing": []any{},
	})
	ev, err := svc.Create(in, creator, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs[i] = svc.SetEventImage(ev.ID, creator, false, validJPEG(t, 800+i*100, 400+i*50), "127.0.0.1", "ua")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("concurrent upload %d: %v", i, err)
		}
	}

	img, err := svc.GetEventImage(ev.ID)
	if err != nil {
		t.Fatalf("GetEventImage: %v", err)
	}
	if len(img) == 0 {
		t.Fatal("no image after concurrent uploads")
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(img)); err != nil {
		t.Fatalf("final image corrupt after concurrent uploads: %v", err)
	}
	_, hasImage, _, width, height, err := svc.OGPMeta(ev.ID)
	if err != nil {
		t.Fatalf("OGPMeta: %v", err)
	}
	if !hasImage || width <= 0 || height <= 0 {
		t.Errorf("OGPMeta after concurrent uploads = (%v, %d, %d), want a valid image", hasImage, width, height)
	}
}
