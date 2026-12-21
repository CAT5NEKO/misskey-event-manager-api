package repository

import (
	"database/sql"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

type ParticipantRepo struct {
	db *sqlx.DB
}

type participantRow struct {
	ID        uuid.UUID `db:"id"`
	EventID   uuid.UUID `db:"event_id"`
	UserID    uuid.UUID `db:"user_id"`
	Status    string    `db:"status"`
	Comment   *string   `db:"comment"`
	CreatedAt time.Time `db:"created_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

func (r participantRow) toModel() model.Participant {
	return model.Participant{
		ID:        r.ID,
		EventID:   r.EventID,
		UserID:    r.UserID,
		Status:    r.Status,
		Comment:   r.Comment,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

func NewParticipantRepo(db *sql.DB) *ParticipantRepo {
	return &ParticipantRepo{db: newSQLX(db)}
}

func (r *ParticipantRepo) Create(p *model.Participant) error {
	return namedQueryRow(r.db,
		`INSERT INTO event_participants (event_id, user_id, status, comment)
		VALUES (:event_id, :user_id, :status, :comment)
		RETURNING id, created_at, updated_at`,
		map[string]interface{}{
			"event_id": p.EventID,
			"user_id":  p.UserID,
			"status":   p.Status,
			"comment":  p.Comment,
		},
		&p.ID, &p.CreatedAt, &p.UpdatedAt,
	)
}

func (r *ParticipantRepo) FindByEventAndUser(eventID, userID uuid.UUID) (*model.Participant, error) {
	var row participantRow
	err := namedGet(r.db, &row,
		`SELECT id, event_id, user_id, status, comment, created_at, updated_at
		FROM event_participants WHERE event_id = :event_id AND user_id = :user_id`,
		map[string]interface{}{"event_id": eventID, "user_id": userID},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := row.toModel()
	return &p, nil
}

func (r *ParticipantRepo) UpdateStatus(id uuid.UUID, status string, comment *string) error {
	_, err := namedExec(r.db,
		`UPDATE event_participants SET status = :status, comment = COALESCE(:comment, comment), updated_at = NOW()
		WHERE id = :id`,
		map[string]interface{}{"status": status, "comment": comment, "id": id},
	)
	return err
}

func (r *ParticipantRepo) Delete(id uuid.UUID) error {
	_, err := namedExec(r.db, `DELETE FROM event_participants WHERE id = :id`, map[string]interface{}{"id": id})
	return err
}

func (r *ParticipantRepo) ListStatusesByUser(userID uuid.UUID, eventIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	statuses := make(map[uuid.UUID]string)
	if len(eventIDs) == 0 {
		return statuses, nil
	}

	rows, err := namedQueryx(r.db,
		`SELECT event_id, status FROM event_participants WHERE user_id = :user_id AND event_id = ANY(:event_ids)`,
		map[string]interface{}{"user_id": userID, "event_ids": pq.Array(eventIDs)},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var row struct {
			EventID uuid.UUID `db:"event_id"`
			Status  string    `db:"status"`
		}
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		statuses[row.EventID] = row.Status
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return statuses, nil
}

func (r *ParticipantRepo) ListByEvent(eventID uuid.UUID) ([]model.Participant, error) {
	rows, err := namedQueryx(r.db,
		`SELECT id, event_id, user_id, status, comment, created_at, updated_at
		FROM event_participants WHERE event_id = :event_id
		ORDER BY created_at ASC`,
		map[string]interface{}{"event_id": eventID},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanParticipantRows(rows)
}

func (r *ParticipantRepo) ListByEventWithUsers(eventID uuid.UUID) ([]model.Participant, error) {
	rows, err := namedQueryx(r.db,
		`SELECT ep.id, ep.event_id, ep.user_id, ep.status, ep.comment, ep.created_at, ep.updated_at
		FROM event_participants ep
		WHERE ep.event_id = :event_id
		ORDER BY ep.created_at ASC`,
		map[string]interface{}{"event_id": eventID},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanParticipantRows(rows)
}

func scanParticipantRows(rows *sqlx.Rows) ([]model.Participant, error) {
	participants := make([]model.Participant, 0)
	for rows.Next() {
		var row participantRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		participants = append(participants, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return participants, nil
}
