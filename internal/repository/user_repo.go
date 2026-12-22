package repository

import (
	"database/sql"
	"strings"
	"time"

	"miSchedule/internal/auth"
	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type UserRepo struct {
	db     *sqlx.DB
	crypto *auth.TokenCrypto
}

type userRow struct {
	ID               uuid.UUID  `db:"id"`
	MisskeyUserID    string     `db:"misskey_user_id"`
	MisskeyUsername  string     `db:"misskey_username"`
	MisskeyHost      string     `db:"misskey_host"`
	MisskeyToken     string     `db:"misskey_token"`
	Name             string     `db:"name"`
	AvatarURL        *string    `db:"avatar_url"`
	IsAdmin          bool       `db:"is_admin"`
	IsActive         bool       `db:"is_active"`
	NotifyOnEventDay bool       `db:"notify_on_event_day"`
	Bio              string     `db:"bio"`
	HidePastEvents   bool       `db:"hide_past_events"`
	LastLoginAt      *time.Time `db:"last_login_at"`
	CreatedAt        time.Time  `db:"created_at"`
	UpdatedAt        time.Time  `db:"updated_at"`
}

func (r userRow) toModel() model.User {
	return model.User{
		ID:               r.ID,
		MisskeyUserID:    r.MisskeyUserID,
		MisskeyUsername:  r.MisskeyUsername,
		MisskeyHost:      r.MisskeyHost,
		MisskeyToken:     r.MisskeyToken,
		Name:             r.Name,
		AvatarURL:        r.AvatarURL,
		IsAdmin:          r.IsAdmin,
		IsActive:         r.IsActive,
		NotifyOnEventDay: r.NotifyOnEventDay,
		Bio:              r.Bio,
		HidePastEvents:   r.HidePastEvents,
		LastLoginAt:      r.LastLoginAt,
		CreatedAt:        r.CreatedAt,
		UpdatedAt:        r.UpdatedAt,
	}
}

func NewUserRepo(db *sql.DB, crypto *auth.TokenCrypto) *UserRepo {
	return &UserRepo{db: newSQLX(db), crypto: crypto}
}

func (r *UserRepo) Create(user *model.User) error {
	return namedQueryRow(r.db,
		`INSERT INTO users (misskey_user_id, misskey_username, misskey_host, misskey_token, name, avatar_url, is_admin, is_active)
		VALUES (:misskey_user_id, :misskey_username, :misskey_host, :misskey_token, :name, :avatar_url, :is_admin, :is_active)
		RETURNING id, created_at, updated_at`,
		map[string]interface{}{
			"misskey_user_id":  user.MisskeyUserID,
			"misskey_username": user.MisskeyUsername,
			"misskey_host":     user.MisskeyHost,
			"misskey_token":    user.MisskeyToken,
			"name":             user.Name,
			"avatar_url":       user.AvatarURL,
			"is_admin":         user.IsAdmin,
			"is_active":        user.IsActive,
		},
		&user.ID, &user.CreatedAt, &user.UpdatedAt,
	)
}

func (r *UserRepo) FindByMisskeyID(misskeyUserID, misskeyHost string) (*model.User, error) {
	var row userRow
	err := namedGet(r.db, &row,
		`SELECT id, misskey_user_id, misskey_username, misskey_host, misskey_token, name, avatar_url, is_admin, is_active, notify_on_event_day, bio, hide_past_events, last_login_at, created_at, updated_at
		FROM users WHERE misskey_user_id = :misskey_user_id AND misskey_host = :misskey_host`,
		map[string]interface{}{"misskey_user_id": misskeyUserID, "misskey_host": misskeyHost},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	user := row.toModel()
	return &user, nil
}

func (r *UserRepo) FindByID(id uuid.UUID) (*model.User, error) {
	var row userRow
	err := namedGet(r.db, &row,
		`SELECT id, misskey_user_id, misskey_username, misskey_host, misskey_token, name, avatar_url, is_admin, is_active, notify_on_event_day, bio, hide_past_events, last_login_at, created_at, updated_at
		FROM users WHERE id = :id`,
		map[string]interface{}{"id": id},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	user := row.toModel()
	return &user, nil
}

func (r *UserRepo) DecryptToken(user *model.User) (string, error) {
	return r.crypto.Decrypt(user.MisskeyToken)
}

func (r *UserRepo) UpdateToken(userID uuid.UUID, encryptedToken string) error {
	_, err := namedExec(r.db,
		`UPDATE users SET misskey_token = :misskey_token, updated_at = NOW() WHERE id = :id`,
		map[string]interface{}{"misskey_token": encryptedToken, "id": userID},
	)
	return err
}

func (r *UserRepo) UpdateLastLogin(userID uuid.UUID) error {
	_, err := namedExec(r.db, `UPDATE users SET last_login_at = NOW() WHERE id = :id`, map[string]interface{}{"id": userID})
	return err
}

func (r *UserRepo) UpdateNotifyOnEventDay(userID uuid.UUID, enabled bool) error {
	_, err := namedExec(r.db,
		`UPDATE users SET notify_on_event_day = :notify_on_event_day, updated_at = NOW() WHERE id = :id`,
		map[string]interface{}{"notify_on_event_day": enabled, "id": userID},
	)
	return err
}

func (r *UserRepo) UpdateProfile(userID uuid.UUID, bio string, hidePastEvents bool) error {
	_, err := namedExec(r.db,
		`UPDATE users SET bio = :bio, hide_past_events = :hide_past_events, updated_at = NOW() WHERE id = :id`,
		map[string]interface{}{"bio": bio, "hide_past_events": hidePastEvents, "id": userID},
	)
	return err
}

func (r *UserRepo) Deactivate(userID uuid.UUID) error {
	_, err := namedExec(r.db,
		`UPDATE users SET is_active = false, updated_at = NOW() WHERE id = :id`,
		map[string]interface{}{"id": userID},
	)
	return err
}

func (r *UserRepo) Activate(userID uuid.UUID) error {
	_, err := namedExec(r.db,
		`UPDATE users SET is_active = true, updated_at = NOW() WHERE id = :id`,
		map[string]interface{}{"id": userID},
	)
	return err
}

func (r *UserRepo) Delete(userID uuid.UUID) error {
	_, err := namedExec(r.db, `DELETE FROM users WHERE id = :id`, map[string]interface{}{"id": userID})
	return err
}

func escapeLikePattern(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

func (r *UserRepo) List(page, limit int, search string) ([]model.User, int, error) {
	var total int
	searchPattern := "%" + escapeLikePattern(search) + "%"
	args := map[string]interface{}{
		"search": searchPattern,
		"limit":  limit,
		"offset": (page - 1) * limit,
	}
	err := namedQueryRow(r.db,
		`SELECT COUNT(*) FROM users WHERE misskey_username ILIKE :search ESCAPE '\' OR name ILIKE :search ESCAPE '\' OR misskey_host ILIKE :search ESCAPE '\'`,
		args,
		&total,
	)
	if err != nil {
		return nil, 0, err
	}

	rows, err := namedQueryx(r.db,
		`SELECT id, misskey_user_id, misskey_username, misskey_host, misskey_token, name, avatar_url, is_admin, is_active, notify_on_event_day, bio, hide_past_events, last_login_at, created_at, updated_at
		FROM users WHERE misskey_username ILIKE :search ESCAPE '\' OR name ILIKE :search ESCAPE '\' OR misskey_host ILIKE :search ESCAPE '\'
		ORDER BY created_at DESC LIMIT :limit OFFSET :offset`,
		args,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	users := make([]model.User, 0)
	for rows.Next() {
		var row userRow
		if err := rows.StructScan(&row); err != nil {
			return nil, 0, err
		}
		users = append(users, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

func (r *UserRepo) HasActiveAdminOnHost(host string) (bool, error) {
	var exists bool
	err := namedQueryRow(r.db,
		`SELECT EXISTS (
			SELECT 1 FROM users
			WHERE LOWER(misskey_host) = :host AND is_admin = true AND is_active = true
		)`,
		map[string]interface{}{"host": strings.ToLower(host)},
		&exists,
	)
	return exists, err
}

func (r *UserRepo) CountActiveAdmins() (int, error) {
	var count int
	err := namedQueryRow(r.db, `SELECT COUNT(*) FROM users WHERE is_admin = true AND is_active = true`, map[string]interface{}{}, &count)
	return count, err
}

func (r *UserRepo) HasAdmin() (bool, error) {
	count, err := r.CountActiveAdmins()
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
