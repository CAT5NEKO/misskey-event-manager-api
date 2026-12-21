package repository

import (
	"database/sql"
	"errors"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

var ErrMarksLengthMismatch = errors.New("marks length does not match candidate dates")

type AvailabilityRepo struct {
	db *sqlx.DB
}

type availabilityRow struct {
	ID        uuid.UUID      `db:"id"`
	EventID   uuid.UUID      `db:"event_id"`
	UserID    uuid.UUID      `db:"user_id"`
	Marks     pq.StringArray `db:"marks"`
	CreatedAt time.Time      `db:"created_at"`
	UpdatedAt time.Time      `db:"updated_at"`
}

func (r availabilityRow) toModel() model.Availability {
	return model.Availability{
		ID:        r.ID,
		EventID:   r.EventID,
		UserID:    r.UserID,
		Marks:     r.Marks,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

func NewAvailabilityRepo(db *sql.DB) *AvailabilityRepo {
	return &AvailabilityRepo{db: newSQLX(db)}
}

func (r *AvailabilityRepo) Upsert(eventID, userID uuid.UUID, marks []string) error {
	_, err := namedExec(r.db,
		`INSERT INTO event_availability (event_id, user_id, marks)
		VALUES (:event_id, :user_id, :marks)
		ON CONFLICT (event_id, user_id) DO UPDATE SET marks = EXCLUDED.marks, updated_at = NOW()`,
		map[string]interface{}{"event_id": eventID, "user_id": userID, "marks": pq.Array(marks)},
	)
	return err
}

func (r *AvailabilityRepo) UpsertWithCandidateCount(eventID, userID uuid.UUID, marks []string) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var count int
	if err := namedQueryRow(tx,
		`SELECT cardinality(candidate_dates) FROM events WHERE id = :id FOR SHARE`,
		map[string]interface{}{"id": eventID},
		&count,
	); err != nil {
		return err
	}
	if count != len(marks) {
		return ErrMarksLengthMismatch
	}

	if _, err := namedExec(tx,
		`INSERT INTO event_availability (event_id, user_id, marks)
		VALUES (:event_id, :user_id, :marks)
		ON CONFLICT (event_id, user_id) DO UPDATE SET marks = EXCLUDED.marks, updated_at = NOW()`,
		map[string]interface{}{"event_id": eventID, "user_id": userID, "marks": pq.Array(marks)},
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *AvailabilityRepo) FindByEventAndUser(eventID, userID uuid.UUID) (*model.Availability, error) {
	var row availabilityRow
	err := namedGet(r.db, &row,
		`SELECT id, event_id, user_id, marks, created_at, updated_at
		FROM event_availability WHERE event_id = :event_id AND user_id = :user_id`,
		map[string]interface{}{"event_id": eventID, "user_id": userID},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a := row.toModel()
	return &a, nil
}

func (r *AvailabilityRepo) DeleteByEventAndUser(eventID, userID uuid.UUID) error {
	_, err := namedExec(r.db,
		`DELETE FROM event_availability WHERE event_id = :event_id AND user_id = :user_id`,
		map[string]interface{}{"event_id": eventID, "user_id": userID},
	)
	return err
}

func (r *AvailabilityRepo) ListByEvent(eventID uuid.UUID) ([]model.Availability, error) {
	rows, err := namedQueryx(r.db,
		`SELECT id, event_id, user_id, marks, created_at, updated_at
		FROM event_availability WHERE event_id = :event_id
		ORDER BY created_at ASC`,
		map[string]interface{}{"event_id": eventID},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.Availability, 0)
	for rows.Next() {
		var row availabilityRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		list = append(list, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}
