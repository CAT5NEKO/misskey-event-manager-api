package repository

import (
	"database/sql"
	"encoding/json"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type BrandingRepo struct {
	db *sqlx.DB
}

type brandingRow struct {
	LogoPNG     []byte    `db:"logo_png"`
	OGImageJPEG []byte    `db:"og_image_jpeg"`
	UpdatedAt   time.Time `db:"updated_at"`
}

type BrandingSave struct {
	AppName     json.RawMessage
	AccentColor json.RawMessage
	UpdatedBy   uuid.UUID
	HasImage    bool
	LogoPNG     []byte
	OGImageJPEG []byte
	RemoveImage bool
}

func NewBrandingRepo(db *sql.DB) *BrandingRepo {
	return &BrandingRepo{db: newSQLX(db)}
}

func (r *BrandingRepo) Get() (*model.InstanceBranding, error) {
	var row brandingRow
	err := namedGet(r.db, &row,
		`SELECT logo_png, og_image_jpeg, updated_at FROM instance_branding WHERE id = 1`,
		map[string]interface{}{},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &model.InstanceBranding{
		LogoPNG:     append([]byte(nil), row.LogoPNG...),
		OGImageJPEG: append([]byte(nil), row.OGImageJPEG...),
		UpdatedAt:   row.UpdatedAt,
	}, nil
}

func (r *BrandingRepo) Save(input BrandingSave) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	const settingSQL = `INSERT INTO system_settings (key, value, updated_by)
		VALUES (:key, :value, :updated_by)
		ON CONFLICT (key) DO UPDATE SET
			value = :value,
			updated_by = :updated_by,
			updated_at = NOW()`
	settings := []struct {
		Key   string
		Value json.RawMessage
	}{
		{Key: "app.name", Value: input.AppName},
		{Key: model.AccentColorSettingKey, Value: input.AccentColor},
	}
	for _, setting := range settings {
		if _, err := tx.NamedExec(settingSQL, map[string]interface{}{
			"key":        setting.Key,
			"value":      setting.Value,
			"updated_by": input.UpdatedBy,
		}); err != nil {
			return err
		}
	}

	if input.HasImage {
		if _, err := tx.NamedExec(
			`INSERT INTO instance_branding (id, logo_png, og_image_jpeg, updated_at)
			VALUES (1, :logo_png, :og_image_jpeg, NOW())
			ON CONFLICT (id) DO UPDATE SET
				logo_png = :logo_png,
				og_image_jpeg = :og_image_jpeg,
				updated_at = NOW()`,
			map[string]interface{}{"logo_png": input.LogoPNG, "og_image_jpeg": input.OGImageJPEG},
		); err != nil {
			return err
		}
	} else if input.RemoveImage {
		if _, err := tx.Exec(`DELETE FROM instance_branding WHERE id = 1`); err != nil {
			return err
		}
	}

	return tx.Commit()
}
