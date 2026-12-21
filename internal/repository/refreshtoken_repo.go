package repository

import (
	"database/sql"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type RefreshTokenRepo struct {
	db *sqlx.DB
}

func NewRefreshTokenRepo(db *sql.DB) *RefreshTokenRepo {
	return &RefreshTokenRepo{db: newSQLX(db)}
}

func (r *RefreshTokenRepo) Create(userID uuid.UUID, tokenHash, familyID string, expiresAt time.Time) error {
	_, err := namedExec(r.db,
		`INSERT INTO refresh_tokens (user_id, token_hash, family_id, expires_at)
		VALUES (:user_id, :token_hash, :family_id, :expires_at)`,
		map[string]interface{}{
			"user_id":    userID,
			"token_hash": tokenHash,
			"family_id":  familyID,
			"expires_at": expiresAt,
		},
	)
	return err
}

func (r *RefreshTokenRepo) FindByHash(tokenHash string) (userID uuid.UUID, familyID string, revoked bool, err error) {
	err = namedQueryRow(r.db,
		`SELECT user_id, family_id, revoked FROM refresh_tokens WHERE token_hash = :token_hash`,
		map[string]interface{}{"token_hash": tokenHash},
		&userID, &familyID, &revoked,
	)
	if err == sql.ErrNoRows {
		return uuid.Nil, "", false, nil
	}
	return userID, familyID, revoked, err
}

func (r *RefreshTokenRepo) Consume(tokenHash string) (userID uuid.UUID, familyID string, ok bool, err error) {
	err = namedQueryRow(r.db,
		`UPDATE refresh_tokens SET revoked = true
		WHERE token_hash = :token_hash AND revoked = false AND expires_at > NOW()
		RETURNING user_id, family_id`,
		map[string]interface{}{"token_hash": tokenHash},
		&userID, &familyID,
	)
	if err == sql.ErrNoRows {
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, err
	}
	return userID, familyID, true, nil
}

func (r *RefreshTokenRepo) RevokeAllInFamily(familyID string) error {
	_, err := namedExec(r.db,
		`UPDATE refresh_tokens SET revoked = true WHERE family_id = :family_id`,
		map[string]interface{}{"family_id": familyID},
	)
	return err
}

func (r *RefreshTokenRepo) RevokeAllForUser(userID uuid.UUID) error {
	_, err := namedExec(r.db,
		`UPDATE refresh_tokens SET revoked = true WHERE user_id = :user_id`,
		map[string]interface{}{"user_id": userID},
	)
	return err
}

func (r *RefreshTokenRepo) CleanExpired() error {
	_, err := namedExec(r.db, `DELETE FROM refresh_tokens WHERE expires_at < NOW()`, map[string]interface{}{})
	return err
}
