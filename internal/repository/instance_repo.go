package repository

import (
	"database/sql"
	"errors"
	"time"

	"miSchedule/internal/hostutil"
	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

var ErrInstanceAlreadyExists = errors.New("instance already exists")

type InstanceRepo struct {
	db *sqlx.DB
}

type instanceAllowRow struct {
	ID              uuid.UUID `db:"id"`
	Host            string    `db:"host"`
	Description     *string   `db:"description"`
	Enabled         bool      `db:"enabled"`
	Protected       bool      `db:"protected"`
	AlsoInOtherList bool      `db:"also_in_other_list"`
	CreatedBy       uuid.UUID `db:"created_by"`
	CreatedAt       time.Time `db:"created_at"`
	UpdatedAt       time.Time `db:"updated_at"`
}

func (r instanceAllowRow) toModel() model.InstanceAllow {
	return model.InstanceAllow{
		ID:              r.ID,
		Host:            r.Host,
		Description:     r.Description,
		Enabled:         r.Enabled,
		Protected:       r.Protected,
		AlsoInOtherList: r.AlsoInOtherList,
		CreatedBy:       r.CreatedBy,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

type instanceBlockRow struct {
	ID              uuid.UUID `db:"id"`
	Host            string    `db:"host"`
	Description     *string   `db:"description"`
	Enabled         bool      `db:"enabled"`
	AlsoInOtherList bool      `db:"also_in_other_list"`
	CreatedBy       uuid.UUID `db:"created_by"`
	CreatedAt       time.Time `db:"created_at"`
	UpdatedAt       time.Time `db:"updated_at"`
}

func (r instanceBlockRow) toModel() model.InstanceBlock {
	return model.InstanceBlock{
		ID:              r.ID,
		Host:            r.Host,
		Description:     r.Description,
		Enabled:         r.Enabled,
		AlsoInOtherList: r.AlsoInOtherList,
		CreatedBy:       r.CreatedBy,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}

func NewInstanceRepo(db *sql.DB) *InstanceRepo {
	return &InstanceRepo{db: newSQLX(db)}
}

func NormalizeHost(host string) string {
	return hostutil.Normalize(host)
}

func mapInstanceCreateError(err error) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return ErrInstanceAlreadyExists
	}
	return err
}

func (r *InstanceRepo) Create(id *model.InstanceAllow) error {
	var createdBy interface{}
	if id.CreatedBy != uuid.Nil {
		createdBy = id.CreatedBy
	}
	id.Host = NormalizeHost(id.Host)
	err := namedQueryRow(r.db,
		`INSERT INTO instance_allowlist (host, description, enabled, protected, created_by)
		VALUES (:host, :description, :enabled, :protected, :created_by)
		RETURNING id, created_at, updated_at`,
		map[string]interface{}{
			"host":        id.Host,
			"description": id.Description,
			"enabled":     id.Enabled,
			"protected":   id.Protected,
			"created_by":  createdBy,
		},
		&id.ID, &id.CreatedAt, &id.UpdatedAt,
	)
	return mapInstanceCreateError(err)
}

func (r *InstanceRepo) List(page, limit int) ([]model.InstanceAllow, int, error) {
	var total int
	if err := namedQueryRow(r.db, `SELECT COUNT(*) FROM instance_allowlist`, map[string]interface{}{}, &total); err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * limit
	rows, err := namedQueryx(r.db,
		`SELECT a.id, a.host, a.description, a.enabled, a.protected,
		 EXISTS (
			SELECT 1 FROM instance_blocklist b WHERE LOWER(b.host) = LOWER(a.host)
		 ) AS also_in_other_list,
		 a.created_by, a.created_at, a.updated_at
		FROM instance_allowlist a
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT :limit OFFSET :offset`,
		map[string]interface{}{"limit": limit, "offset": offset},
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	instances := make([]model.InstanceAllow, 0)
	for rows.Next() {
		var row instanceAllowRow
		if err := rows.StructScan(&row); err != nil {
			return nil, 0, err
		}
		instances = append(instances, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return instances, total, nil
}

func (r *InstanceRepo) FindByID(id uuid.UUID) (*model.InstanceAllow, error) {
	var row instanceAllowRow
	err := namedGet(r.db, &row,
		`SELECT id, host, description, enabled, protected, created_by, created_at, updated_at
		FROM instance_allowlist WHERE id = :id`,
		map[string]interface{}{"id": id},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	instance := row.toModel()
	return &instance, nil
}

func (r *InstanceRepo) FindByHost(host string) (*model.InstanceAllow, error) {
	var row instanceAllowRow
	err := namedGet(r.db, &row,
		`SELECT id, host, description, enabled, protected, created_by, created_at, updated_at
		FROM instance_allowlist WHERE LOWER(host) = :host`,
		map[string]interface{}{"host": NormalizeHost(host)},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	instance := row.toModel()
	return &instance, nil
}

func (r *InstanceRepo) Update(i *model.InstanceAllow) error {
	_, err := namedExec(r.db,
		`UPDATE instance_allowlist SET description=:description, enabled=:enabled, updated_at=NOW()
		WHERE id=:id`,
		map[string]interface{}{"description": i.Description, "enabled": i.Enabled, "id": i.ID},
	)
	return err
}

func (r *InstanceRepo) Delete(id uuid.UUID) error {
	_, err := namedExec(r.db, `DELETE FROM instance_allowlist WHERE id = :id`, map[string]interface{}{"id": id})
	return err
}

func (r *InstanceRepo) IsHostAllowed(host string) (bool, error) {
	var count int
	err := namedQueryRow(r.db,
		`SELECT COUNT(*) FROM instance_allowlist WHERE LOWER(host) = :host AND enabled = true`,
		map[string]interface{}{"host": NormalizeHost(host)},
		&count,
	)
	return count > 0, err
}

func (r *InstanceRepo) CreateBlock(id *model.InstanceBlock) error {
	var createdBy interface{}
	if id.CreatedBy != uuid.Nil {
		createdBy = id.CreatedBy
	}
	id.Host = NormalizeHost(id.Host)
	err := namedQueryRow(r.db,
		`INSERT INTO instance_blocklist (host, description, enabled, created_by)
		VALUES (:host, :description, :enabled, :created_by)
		RETURNING id, created_at, updated_at`,
		map[string]interface{}{
			"host":        id.Host,
			"description": id.Description,
			"enabled":     id.Enabled,
			"created_by":  createdBy,
		},
		&id.ID, &id.CreatedAt, &id.UpdatedAt,
	)
	return mapInstanceCreateError(err)
}

func (r *InstanceRepo) ListBlocks(page, limit int) ([]model.InstanceBlock, int, error) {
	var total int
	if err := namedQueryRow(r.db, `SELECT COUNT(*) FROM instance_blocklist`, map[string]interface{}{}, &total); err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * limit
	rows, err := namedQueryx(r.db,
		`SELECT b.id, b.host, b.description, b.enabled,
		 EXISTS (
			SELECT 1 FROM instance_allowlist a WHERE LOWER(a.host) = LOWER(b.host)
		 ) AS also_in_other_list,
		 b.created_by, b.created_at, b.updated_at
		FROM instance_blocklist b
		ORDER BY b.created_at DESC, b.id DESC
		LIMIT :limit OFFSET :offset`,
		map[string]interface{}{"limit": limit, "offset": offset},
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	instances := make([]model.InstanceBlock, 0)
	for rows.Next() {
		var row instanceBlockRow
		if err := rows.StructScan(&row); err != nil {
			return nil, 0, err
		}
		instances = append(instances, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return instances, total, nil
}

func (r *InstanceRepo) FindBlockByID(id uuid.UUID) (*model.InstanceBlock, error) {
	var row instanceBlockRow
	err := namedGet(r.db, &row,
		`SELECT id, host, description, enabled, created_by, created_at, updated_at
		FROM instance_blocklist WHERE id = :id`,
		map[string]interface{}{"id": id},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	block := row.toModel()
	return &block, nil
}

func (r *InstanceRepo) FindBlockByHost(host string) (*model.InstanceBlock, error) {
	var row instanceBlockRow
	err := namedGet(r.db, &row,
		`SELECT id, host, description, enabled, created_by, created_at, updated_at
		FROM instance_blocklist WHERE LOWER(host) = :host`,
		map[string]interface{}{"host": NormalizeHost(host)},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	block := row.toModel()
	return &block, nil
}

func (r *InstanceRepo) UpdateBlock(i *model.InstanceBlock) error {
	_, err := namedExec(r.db,
		`UPDATE instance_blocklist SET description=:description, enabled=:enabled, updated_at=NOW()
		WHERE id=:id`,
		map[string]interface{}{"description": i.Description, "enabled": i.Enabled, "id": i.ID},
	)
	return err
}

func (r *InstanceRepo) DeleteBlock(id uuid.UUID) error {
	_, err := namedExec(r.db, `DELETE FROM instance_blocklist WHERE id = :id`, map[string]interface{}{"id": id})
	return err
}

func (r *InstanceRepo) IsHostBlocked(host string) (bool, error) {
	var count int
	err := namedQueryRow(r.db,
		`SELECT COUNT(*) FROM instance_blocklist WHERE LOWER(host) = :host AND enabled = true`,
		map[string]interface{}{"host": NormalizeHost(host)},
		&count,
	)
	return count > 0, err
}

func (r *InstanceRepo) HasEnabledAdminBlock() (bool, error) {
	var exists bool
	err := namedQueryRow(r.db,
		`SELECT EXISTS (
			SELECT 1
			FROM instance_blocklist b
			JOIN users u ON LOWER(u.misskey_host) = LOWER(b.host)
			WHERE b.enabled = true AND u.is_admin = true AND u.is_active = true
		)`,
		map[string]interface{}{},
		&exists,
	)
	return exists, err
}
