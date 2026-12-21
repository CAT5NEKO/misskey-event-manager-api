package repository

import (
	"database/sql"
	"encoding/json"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type SettingRepo struct {
	db *sqlx.DB
}

type settingRow struct {
	ID        uuid.UUID       `db:"id"`
	Key       string          `db:"key"`
	Value     json.RawMessage `db:"value"`
	UpdatedBy *uuid.UUID      `db:"updated_by"`
	UpdatedAt time.Time       `db:"updated_at"`
}

func (r settingRow) toModel() model.SystemSetting {
	return model.SystemSetting{
		ID:        r.ID,
		Key:       r.Key,
		Value:     append(json.RawMessage(nil), r.Value...),
		UpdatedBy: r.UpdatedBy,
		UpdatedAt: r.UpdatedAt,
	}
}

func NewSettingRepo(db *sql.DB) *SettingRepo {
	return &SettingRepo{db: newSQLX(db)}
}

func (r *SettingRepo) Get(key string) (*model.SystemSetting, error) {
	var row settingRow
	err := namedGet(r.db, &row,
		`SELECT id, key, value, updated_by, updated_at FROM system_settings WHERE key = :key`,
		map[string]interface{}{"key": key},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s := row.toModel()
	return &s, nil
}

func (r *SettingRepo) GetAll() ([]model.SystemSetting, error) {
	rows, err := namedQueryx(r.db,
		`SELECT id, key, value, updated_by, updated_at FROM system_settings ORDER BY key ASC`,
		map[string]interface{}{},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var settings []model.SystemSetting
	for rows.Next() {
		var row settingRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		settings = append(settings, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return settings, nil
}

func (r *SettingRepo) Upsert(key string, value json.RawMessage, updatedBy uuid.UUID) error {
	_, err := namedExec(r.db,
		`INSERT INTO system_settings (key, value, updated_by)
		VALUES (:key, :value, :updated_by)
		ON CONFLICT (key) DO UPDATE SET value = :value, updated_by = :updated_by, updated_at = NOW()`,
		map[string]interface{}{"key": key, "value": value, "updated_by": updatedBy},
	)
	return err
}

func (r *SettingRepo) InitDefaults(adminID uuid.UUID) error {
	defaults := map[string]string{
		"app.name":                    `"miSchedule"`,
		"notification.default_timing": `[1440, 180]`,
		"events.max_per_user":         `0`,
		"users.allow_self_delete":     `true`,
	}
	for key, val := range defaults {
		existing, _ := r.Get(key)
		if existing == nil {
			if err := r.Upsert(key, json.RawMessage(val), adminID); err != nil {
				return err
			}
		}
	}
	return nil
}
