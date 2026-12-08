package repository

import (
	"database/sql"
	"errors"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

var ErrMarksLengthMismatch = errors.New("marks length does not match candidate dates")

type AvailabilityRepo struct {
	db *sql.DB
}

func NewAvailabilityRepo(db *sql.DB) *AvailabilityRepo {
	return &AvailabilityRepo{db: db}
}

func (r *AvailabilityRepo) Upsert(eventID, userID uuid.UUID, marks []string) error {
	_, err := r.db.Exec(
		`INSERT INTO event_availability (event_id, user_id, marks)
		VALUES ($1, $2, $3)
		ON CONFLICT (event_id, user_id) DO UPDATE SET marks = EXCLUDED.marks, updated_at = NOW()`,
		eventID, userID, pq.Array(marks),
	)
	return err
}

func (r *AvailabilityRepo) UpsertWithCandidateCount(eventID, userID uuid.UUID, marks []string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var count int
	if err := tx.QueryRow(
		`SELECT cardinality(candidate_dates) FROM events WHERE id = $1 FOR SHARE`, eventID,
	).Scan(&count); err != nil {
		return err
	}
	if count != len(marks) {
		return ErrMarksLengthMismatch
	}

	if _, err := tx.Exec(
		`INSERT INTO event_availability (event_id, user_id, marks)
		VALUES ($1, $2, $3)
		ON CONFLICT (event_id, user_id) DO UPDATE SET marks = EXCLUDED.marks, updated_at = NOW()`,
		eventID, userID, pq.Array(marks),
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (r *AvailabilityRepo) FindByEventAndUser(eventID, userID uuid.UUID) (*model.Availability, error) {
	a := &model.Availability{}
	err := r.db.QueryRow(
		`SELECT id, event_id, user_id, marks, created_at, updated_at
		FROM event_availability WHERE event_id = $1 AND user_id = $2`,
		eventID, userID,
	).Scan(&a.ID, &a.EventID, &a.UserID, &a.Marks, &a.CreatedAt, &a.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return a, nil
}

func (r *AvailabilityRepo) DeleteByEventAndUser(eventID, userID uuid.UUID) error {
	_, err := r.db.Exec(
		`DELETE FROM event_availability WHERE event_id = $1 AND user_id = $2`,
		eventID, userID,
	)
	return err
}

func (r *AvailabilityRepo) ListByEvent(eventID uuid.UUID) ([]model.Availability, error) {
	rows, err := r.db.Query(
		`SELECT id, event_id, user_id, marks, created_at, updated_at
		FROM event_availability WHERE event_id = $1
		ORDER BY created_at ASC`,
		eventID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]model.Availability, 0)
	for rows.Next() {
		var a model.Availability
		if err := rows.Scan(&a.ID, &a.EventID, &a.UserID, &a.Marks, &a.CreatedAt, &a.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return list, nil
}
