package repository

import (
	"database/sql"
	"errors"

	"miSchedule/internal/hostutil"
	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

var ErrInstanceAlreadyExists = errors.New("instance already exists")

type InstanceRepo struct {
	db *sql.DB
}

func NewInstanceRepo(db *sql.DB) *InstanceRepo {
	return &InstanceRepo{db: db}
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
	err := r.db.QueryRow(
		`INSERT INTO instance_allowlist (host, description, enabled, protected, created_by)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, created_at, updated_at`,
		id.Host, id.Description, id.Enabled, id.Protected, createdBy,
	).Scan(&id.ID, &id.CreatedAt, &id.UpdatedAt)
	return mapInstanceCreateError(err)
}

func (r *InstanceRepo) List(page, limit int) ([]model.InstanceAllow, int, error) {
	var total int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM instance_allowlist`).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * limit
	rows, err := r.db.Query(
		`SELECT a.id, a.host, a.description, a.enabled, a.protected,
		 EXISTS (
			SELECT 1 FROM instance_blocklist b WHERE LOWER(b.host) = LOWER(a.host)
		 ) AS also_in_other_list,
		 a.created_by, a.created_at, a.updated_at
		FROM instance_allowlist a
		ORDER BY a.created_at DESC, a.id DESC
		LIMIT $1 OFFSET $2`,
		limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	instances := make([]model.InstanceAllow, 0)
	for rows.Next() {
		var i model.InstanceAllow
		if err := rows.Scan(&i.ID, &i.Host, &i.Description, &i.Enabled,
			&i.Protected, &i.AlsoInOtherList, &i.CreatedBy, &i.CreatedAt, &i.UpdatedAt); err != nil {
			return nil, 0, err
		}
		instances = append(instances, i)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return instances, total, nil
}

func (r *InstanceRepo) FindByID(id uuid.UUID) (*model.InstanceAllow, error) {
	i := &model.InstanceAllow{}
	err := r.db.QueryRow(
		`SELECT id, host, description, enabled, protected, created_by, created_at, updated_at
		FROM instance_allowlist WHERE id = $1`, id,
	).Scan(&i.ID, &i.Host, &i.Description, &i.Enabled,
		&i.Protected, &i.CreatedBy, &i.CreatedAt, &i.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return i, err
}

func (r *InstanceRepo) FindByHost(host string) (*model.InstanceAllow, error) {
	i := &model.InstanceAllow{}
	err := r.db.QueryRow(
		`SELECT id, host, description, enabled, protected, created_by, created_at, updated_at
		FROM instance_allowlist WHERE LOWER(host) = $1`, NormalizeHost(host),
	).Scan(&i.ID, &i.Host, &i.Description, &i.Enabled,
		&i.Protected, &i.CreatedBy, &i.CreatedAt, &i.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return i, err
}

func (r *InstanceRepo) Update(i *model.InstanceAllow) error {
	_, err := r.db.Exec(
		`UPDATE instance_allowlist SET description=$1, enabled=$2, updated_at=NOW()
		WHERE id=$3`,
		i.Description, i.Enabled, i.ID,
	)
	return err
}

func (r *InstanceRepo) Delete(id uuid.UUID) error {
	_, err := r.db.Exec(`DELETE FROM instance_allowlist WHERE id = $1`, id)
	return err
}

func (r *InstanceRepo) IsHostAllowed(host string) (bool, error) {
	var count int
	err := r.db.QueryRow(
		`SELECT COUNT(*) FROM instance_allowlist WHERE LOWER(host) = $1 AND enabled = true`, NormalizeHost(host),
	).Scan(&count)
	return count > 0, err
}

func (r *InstanceRepo) CreateBlock(id *model.InstanceBlock) error {
	var createdBy interface{}
	if id.CreatedBy != uuid.Nil {
		createdBy = id.CreatedBy
	}
	id.Host = NormalizeHost(id.Host)
	err := r.db.QueryRow(
		`INSERT INTO instance_blocklist (host, description, enabled, created_by)
		VALUES ($1, $2, $3, $4)
		RETURNING id, created_at, updated_at`,
		id.Host, id.Description, id.Enabled, createdBy,
	).Scan(&id.ID, &id.CreatedAt, &id.UpdatedAt)
	return mapInstanceCreateError(err)
}

func (r *InstanceRepo) ListBlocks(page, limit int) ([]model.InstanceBlock, int, error) {
	var total int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM instance_blocklist`).Scan(&total); err != nil {
		return nil, 0, err
	}
	offset := (page - 1) * limit
	rows, err := r.db.Query(
		`SELECT b.id, b.host, b.description, b.enabled,
		 EXISTS (
			SELECT 1 FROM instance_allowlist a WHERE LOWER(a.host) = LOWER(b.host)
		 ) AS also_in_other_list,
		 b.created_by, b.created_at, b.updated_at
		FROM instance_blocklist b
		ORDER BY b.created_at DESC, b.id DESC
		LIMIT $1 OFFSET $2`,
		limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	instances := make([]model.InstanceBlock, 0)
	for rows.Next() {
		var i model.InstanceBlock
		if err := rows.Scan(&i.ID, &i.Host, &i.Description, &i.Enabled,
			&i.AlsoInOtherList, &i.CreatedBy, &i.CreatedAt, &i.UpdatedAt); err != nil {
			return nil, 0, err
		}
		instances = append(instances, i)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return instances, total, nil
}

func (r *InstanceRepo) FindBlockByID(id uuid.UUID) (*model.InstanceBlock, error) {
	i := &model.InstanceBlock{}
	err := r.db.QueryRow(
		`SELECT id, host, description, enabled, created_by, created_at, updated_at
		FROM instance_blocklist WHERE id = $1`, id,
	).Scan(&i.ID, &i.Host, &i.Description, &i.Enabled,
		&i.CreatedBy, &i.CreatedAt, &i.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return i, err
}

func (r *InstanceRepo) FindBlockByHost(host string) (*model.InstanceBlock, error) {
	i := &model.InstanceBlock{}
	err := r.db.QueryRow(
		`SELECT id, host, description, enabled, created_by, created_at, updated_at
		FROM instance_blocklist WHERE LOWER(host) = $1`, NormalizeHost(host),
	).Scan(&i.ID, &i.Host, &i.Description, &i.Enabled,
		&i.CreatedBy, &i.CreatedAt, &i.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return i, err
}

func (r *InstanceRepo) UpdateBlock(i *model.InstanceBlock) error {
	_, err := r.db.Exec(
		`UPDATE instance_blocklist SET description=$1, enabled=$2, updated_at=NOW()
		WHERE id=$3`,
		i.Description, i.Enabled, i.ID,
	)
	return err
}

func (r *InstanceRepo) DeleteBlock(id uuid.UUID) error {
	_, err := r.db.Exec(`DELETE FROM instance_blocklist WHERE id = $1`, id)
	return err
}

func (r *InstanceRepo) IsHostBlocked(host string) (bool, error) {
	var count int
	err := r.db.QueryRow(
		`SELECT COUNT(*) FROM instance_blocklist WHERE LOWER(host) = $1 AND enabled = true`, NormalizeHost(host),
	).Scan(&count)
	return count > 0, err
}

func (r *InstanceRepo) HasEnabledAdminBlock() (bool, error) {
	var exists bool
	err := r.db.QueryRow(
		`SELECT EXISTS (
			SELECT 1
			FROM instance_blocklist b
			JOIN users u ON LOWER(u.misskey_host) = LOWER(b.host)
			WHERE b.enabled = true AND u.is_admin = true AND u.is_active = true
		)`,
	).Scan(&exists)
	return exists, err
}
