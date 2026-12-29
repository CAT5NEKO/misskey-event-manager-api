package integration

import (
	"bytes"
	"errors"
	"image/jpeg"
	"image/png"
	"testing"

	"miSchedule/internal/repository"
	"miSchedule/internal/service"
)

func TestUpdateBrandingStoresSettingsAndImages(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	if _, err := db.Exec(`DELETE FROM instance_branding`); err != nil {
		t.Fatalf("clear branding: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM system_settings WHERE key IN ('app.name', 'theme.accent_color')`); err != nil {
		t.Fatalf("clear settings: %v", err)
	}
	adminID := seedUser(t, db, "branding-admin")
	settingRepo := repository.NewSettingRepo(db)
	brandingRepo := repository.NewBrandingRepo(db)
	svc := service.NewAdminService(
		nil, nil, nil, nil, repository.NewAuditLogRepo(db), settingRepo, nil, brandingRepo,
	)

	updated, err := svc.UpdateBranding(service.BrandingUpdateInput{
		AppName:     "  Custom App  ",
		AccentColor: "#3366CC",
		IconData:    validJPEG(t, 600, 400),
		OGImageData: validJPEG(t, 1600, 900),
	}, adminID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("UpdateBranding: %v", err)
	}
	if updated.AppName != "Custom App" || updated.AccentColor != "#3366cc" || !updated.HasCustomImage {
		t.Errorf("unexpected branding response: %+v", updated)
	}
	if service.ResolveAppName(settingRepo) != "Custom App" {
		t.Errorf("app name not persisted")
	}
	if service.ResolveAccentColor(settingRepo) != "#3366cc" {
		t.Errorf("accent not persisted")
	}
	row, err := brandingRepo.Get()
	if err != nil || row == nil {
		t.Fatalf("branding row: %v %v", row, err)
	}
	iconCfg, err := png.DecodeConfig(bytes.NewReader(row.LogoPNG))
	if err != nil || iconCfg.Width != 512 || iconCfg.Height != 512 {
		t.Errorf("stored logo is not 512 square png: %v %+v", err, iconCfg)
	}
	ogCfg, err := jpeg.DecodeConfig(bytes.NewReader(row.OGImageJPEG))
	if err != nil || ogCfg.Width != 1200 || ogCfg.Height != 630 {
		t.Errorf("stored og image is not 1200x630 jpeg: %v %+v", err, ogCfg)
	}

	cfg := service.BuildAppConfig(settingRepo, brandingRepo)
	if !cfg.HasCustomBranding || cfg.AppName != "Custom App" || cfg.AccentColor != "#3366cc" {
		t.Errorf("public config = %+v", cfg)
	}
	if cfg.IconURL == "" || cfg.OGImageURL == "" || cfg.ThemeURL == "" {
		t.Errorf("public asset urls missing: %+v", cfg)
	}

	removed, err := svc.UpdateBranding(service.BrandingUpdateInput{
		AppName:     "Custom App",
		AccentColor: "#3366cc",
		RemoveImage: true,
	}, adminID, "127.0.0.1", "ua")
	if err != nil {
		t.Fatalf("remove branding image: %v", err)
	}
	if removed.HasCustomImage {
		t.Errorf("image should be removed")
	}
}

func TestBrandingRepoSaveRollsBackOnFailure(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	if _, err := db.Exec(`DELETE FROM instance_branding`); err != nil {
		t.Fatalf("clear branding: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM system_settings WHERE key IN ('app.name', 'theme.accent_color')`); err != nil {
		t.Fatalf("clear settings: %v", err)
	}
	adminID := seedUser(t, db, "transaction-admin")
	repo := repository.NewBrandingRepo(db)
	err := repo.Save(repository.BrandingSave{
		AppName:     []byte(`"Changed App"`),
		AccentColor: []byte(`not-json`),
		UpdatedBy:   adminID,
		HasImage:    true,
		LogoPNG:     []byte("logo"),
		OGImageJPEG: []byte("og"),
	})
	if err == nil {
		t.Fatal("expected invalid JSON to fail")
	}
	var settingCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM system_settings WHERE key = 'app.name'`).Scan(&settingCount); err != nil {
		t.Fatalf("count settings: %v", err)
	}
	if settingCount != 0 {
		t.Errorf("app.name must be rolled back, count = %d", settingCount)
	}
	var brandingCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM instance_branding`).Scan(&brandingCount); err != nil {
		t.Fatalf("count branding: %v", err)
	}
	if brandingCount != 0 {
		t.Errorf("branding row must not exist, count = %d", brandingCount)
	}
}

func TestUpdateBrandingValidation(t *testing.T) {
	db := testDB(t)
	resetDB(t, db)
	if _, err := db.Exec(`DELETE FROM instance_branding`); err != nil {
		t.Fatalf("clear branding: %v", err)
	}
	adminID := seedUser(t, db, "branding-admin")
	svc := service.NewAdminService(
		nil, nil, nil, nil, repository.NewAuditLogRepo(db), repository.NewSettingRepo(db), nil, repository.NewBrandingRepo(db),
	)

	cases := []service.BrandingUpdateInput{
		{AppName: "", AccentColor: "#3366cc"},
		{AppName: "App", AccentColor: "blue"},
		{AppName: "App", AccentColor: "#3366cc", IconData: validJPEG(t, 100, 100)},
		{AppName: "App", AccentColor: "#3366cc", IconData: validJPEG(t, 100, 100), OGImageData: validJPEG(t, 100, 100), RemoveImage: true},
		{AppName: "App", AccentColor: "#3366cc", IconData: []byte("bad"), OGImageData: validJPEG(t, 100, 100)},
	}
	for i, input := range cases {
		_, err := svc.UpdateBranding(input, adminID, "127.0.0.1", "ua")
		var ve *service.ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("case %d err = %v, want ValidationError", i, err)
		}
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM instance_branding`).Scan(&count); err != nil {
		t.Fatalf("count branding: %v", err)
	}
	if count != 0 {
		t.Errorf("invalid updates must not store branding, count = %d", count)
	}
}
