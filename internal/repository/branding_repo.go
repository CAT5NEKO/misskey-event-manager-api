package repository

import (
	"database/sql"
	"time"

	"miSchedule/internal/model"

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

func (r *BrandingRepo) Upsert(logoPNG, ogImageJPEG []byte) error {
	_, err := namedExec(r.db,
		`INSERT INTO instance_branding (id, logo_png, og_image_jpeg, updated_at)
		VALUES (1, :logo_png, :og_image_jpeg, NOW())
		ON CONFLICT (id) DO UPDATE SET
			logo_png = :logo_png,
			og_image_jpeg = :og_image_jpeg,
			updated_at = NOW()`,
		map[string]interface{}{"logo_png": logoPNG, "og_image_jpeg": ogImageJPEG},
	)
	return err
}

func (r *BrandingRepo) Delete() error {
	_, err := namedExec(r.db,
		`DELETE FROM instance_branding WHERE id = 1`,
		map[string]interface{}{},
	)
	return err
}
