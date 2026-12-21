package repository

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

var (
	ErrEventFinalized        = errors.New("event finalized")
	ErrCandidateNotFound     = errors.New("candidate date not found")
	ErrCandidateDatesChanged = errors.New("candidate dates changed")
	ErrDeadlineConflict      = errors.New("deadline conflicts with candidate dates")
)

type EventRepo struct {
	db *sql.DB
}

func NewEventRepo(db *sql.DB) *EventRepo {
	return &EventRepo{db: db}
}

func (r *EventRepo) Create(event *model.Event) error {
	notifTiming := make([]int64, 0, len(event.NotificationTiming))
	for _, n := range event.NotificationTiming {
		notifTiming = append(notifTiming, int64(n))
	}

	if event.CandidateDates == nil {
		event.CandidateDates = pq.StringArray{}
	}

	return r.db.QueryRow(
		`INSERT INTO events (creator_id, title, description, location, notes, event_date, deadline, notification_timing, status, link_only, login_required, schedule_mode, candidate_dates)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id, created_at, updated_at`,
		event.CreatorID, event.Title, event.Description, event.Location, event.Notes,
		event.EventDate, event.Deadline, pq.Array(notifTiming), event.Status, event.LinkOnly,
		event.LoginRequired, event.ScheduleMode, event.CandidateDates,
	).Scan(&event.ID, &event.CreatedAt, &event.UpdatedAt)
}

func (r *EventRepo) FindByID(id uuid.UUID) (*model.Event, error) {
	event := &model.Event{}
	var notifTiming []int64

	err := r.db.QueryRow(
		`SELECT id, creator_id, title, description, location, notes, event_date, deadline,
		 notification_timing, notified_at, status, link_only, login_required, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at,
		 ogp_image IS NOT NULL AS has_ogp_image
		FROM events WHERE id = $1`, id,
	).Scan(&event.ID, &event.CreatorID, &event.Title, &event.Description, &event.Location,
		&event.Notes, &event.EventDate, &event.Deadline, pq.Array(&notifTiming),
		&event.NotifiedAt, &event.Status, &event.LinkOnly, &event.LoginRequired, &event.ScheduleMode,
		&event.CandidateDates, &event.FinalizedAt, &event.DecisionNotifiedAt,
		&event.FinalizeNotifiedAt, &event.CreatedAt, &event.UpdatedAt, &event.HasOGPImage)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	event.NotificationTiming = make([]int, 0, len(notifTiming))
	for _, n := range notifTiming {
		event.NotificationTiming = append(event.NotificationTiming, int(n))
	}
	return event, nil
}

func (r *EventRepo) SetOGPImage(eventID uuid.UUID, img []byte, width, height int) error {
	_, err := r.db.Exec(
		`UPDATE events SET ogp_image = $1, ogp_image_width = $2, ogp_image_height = $3, updated_at = NOW() WHERE id = $4`,
		img, width, height, eventID,
	)
	return err
}

func (r *EventRepo) GetOGPImage(eventID uuid.UUID) ([]byte, error) {
	var img []byte
	err := r.db.QueryRow(`SELECT ogp_image FROM events WHERE id = $1`, eventID).Scan(&img)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return img, nil
}

func (r *EventRepo) GetPublicOGPImage(eventID uuid.UUID) ([]byte, error) {
	var img []byte
	err := r.db.QueryRow(`SELECT ogp_image FROM events WHERE id = $1 AND login_required = FALSE`, eventID).Scan(&img)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return img, nil
}

func (r *EventRepo) ClearOGPImage(eventID uuid.UUID) error {
	_, err := r.db.Exec(
		`UPDATE events SET ogp_image = NULL, ogp_image_width = NULL, ogp_image_height = NULL, updated_at = NOW() WHERE id = $1`,
		eventID,
	)
	return err
}

func (r *EventRepo) FindOGPMeta(id uuid.UUID) (string, bool, time.Time, int, int, error) {
	var title string
	var hasImage bool
	var updatedAt time.Time
	var width, height int
	err := r.db.QueryRow(
		`SELECT title, ogp_image IS NOT NULL, updated_at, COALESCE(ogp_image_width, 0), COALESCE(ogp_image_height, 0) FROM events WHERE id = $1 AND login_required = FALSE`,
		id,
	).Scan(&title, &hasImage, &updatedAt, &width, &height)
	if err == sql.ErrNoRows {
		return "", false, time.Time{}, 0, 0, nil
	}
	if err != nil {
		return "", false, time.Time{}, 0, 0, err
	}
	return title, hasImage, updatedAt, width, height, nil
}

type eventListQuery struct {
	countSQL  string
	countArgs []interface{}
	querySQL  string
	queryArgs []interface{}
}

const eventEffectiveExpiry = `CASE WHEN schedule_mode = 'ambiguous' AND finalized_at IS NULL THEN NULL
		WHEN schedule_mode = 'ambiguous' AND finalized_at IS NOT NULL THEN event_date
		ELSE COALESCE(event_date, deadline) END`

const eventEffectiveExpiryAliased = `CASE WHEN e.schedule_mode = 'ambiguous' AND e.finalized_at IS NULL THEN NULL
		WHEN e.schedule_mode = 'ambiguous' AND e.finalized_at IS NOT NULL THEN e.event_date
		ELSE COALESCE(e.event_date, e.deadline) END`

const (
	eventNeedsFinalizeCondition = `(e.status = 'active' AND e.schedule_mode = 'ambiguous' AND e.finalized_at IS NULL AND e.deadline IS NOT NULL AND e.deadline <= NOW())`
	eventConfirmedCondition     = `(e.status = 'active' AND ((e.schedule_mode = 'ambiguous' AND e.finalized_at IS NOT NULL AND (e.event_date IS NULL OR e.event_date > NOW())) OR (e.schedule_mode <> 'ambiguous' AND e.event_date IS NOT NULL AND e.event_date > NOW() AND e.deadline IS NOT NULL AND e.deadline <= NOW())))`
	eventRecruitingCondition    = `(e.status = 'active' AND ((e.schedule_mode = 'ambiguous' AND e.finalized_at IS NULL AND (e.deadline IS NULL OR e.deadline > NOW())) OR (e.schedule_mode <> 'ambiguous' AND (e.event_date IS NULL OR e.event_date > NOW()) AND (e.deadline IS NULL OR e.deadline > NOW()))))`
)

func eventListFilterSQL(filter string, creatorArg int) string {
	switch filter {
	case "active", "upcoming":
		return " AND e.status = 'active' AND (" + eventEffectiveExpiryAliased + " IS NULL OR " + eventEffectiveExpiryAliased + " > NOW())"
	case "recruiting":
		return " AND " + eventRecruitingCondition
	case "confirmed":
		return " AND " + eventConfirmedCondition
	case "needs_finalize":
		if creatorArg <= 0 {
			return ""
		}
		return " AND " + eventNeedsFinalizeCondition + fmt.Sprintf(" AND e.creator_id = $%d", creatorArg)
	case "past":
		return " AND (e.status IN ('completed', 'cancelled') OR (e.status = 'active' AND " + eventEffectiveExpiryAliased + " IS NOT NULL AND " + eventEffectiveExpiryAliased + " <= NOW()))"
	}
	return ""
}

func buildEventListQuery(filterStatus, filter string, userID uuid.UUID, participating bool, limit, offset int) eventListQuery {
	if participating {
		args := []interface{}{userID}
		where := " WHERE ep.user_id = $1 AND ep.status IN ('attending', 'pending')"
		if filter == "" && filterStatus != "" {
			args = append(args, filterStatus)
			where += fmt.Sprintf(" AND e.status = $%d", len(args))
		}
		where += eventListFilterSQL(filter, 1)

		limitArg := len(args) + 1
		offsetArg := len(args) + 2
		queryArgs := append(append([]interface{}{}, args...), limit, offset)
		return eventListQuery{
			countSQL: `SELECT COUNT(DISTINCT e.id) FROM events e
			INNER JOIN event_participants ep ON e.id = ep.event_id` + where,
			countArgs: args,
			querySQL: `SELECT DISTINCT e.id, e.creator_id, e.title, e.description, e.location, e.notes,
			 e.event_date, e.deadline, e.notification_timing, e.notified_at,
			 e.status, e.link_only, e.login_required, e.schedule_mode, e.candidate_dates,
			 e.finalized_at, e.decision_notified_at, e.finalize_notified_at, e.created_at, e.updated_at
			FROM events e
			INNER JOIN event_participants ep ON e.id = ep.event_id` + where + `
			ORDER BY e.deadline ASC NULLS LAST, e.created_at DESC
			LIMIT $` + fmt.Sprintf("%d", limitArg) + ` OFFSET $` + fmt.Sprintf("%d", offsetArg),
			queryArgs: queryArgs,
		}
	}

	args := []interface{}{}
	where := " WHERE 1=1"
	if filter == "" && filterStatus != "" {
		args = append(args, filterStatus)
		where += fmt.Sprintf(" AND e.status = $%d", len(args))
	}
	args = append(args, userID)
	userArg := len(args)
	where += fmt.Sprintf(" AND (e.link_only = FALSE OR e.creator_id = $%d)", userArg)
	where += eventListFilterSQL(filter, userArg)

	limitArg := len(args) + 1
	offsetArg := len(args) + 2
	queryArgs := append(append([]interface{}{}, args...), limit, offset)
	return eventListQuery{
		countSQL:  `SELECT COUNT(*) FROM events e` + where,
		countArgs: args,
		querySQL: `SELECT e.id, e.creator_id, e.title, e.description, e.location, e.notes,
			 e.event_date, e.deadline, e.notification_timing, e.notified_at,
			 e.status, e.link_only, e.login_required, e.schedule_mode, e.candidate_dates,
			 e.finalized_at, e.decision_notified_at, e.finalize_notified_at, e.created_at, e.updated_at
			FROM events e` + where + `
			ORDER BY e.created_at DESC
			LIMIT $` + fmt.Sprintf("%d", limitArg) + ` OFFSET $` + fmt.Sprintf("%d", offsetArg),
		queryArgs: queryArgs,
	}
}

func (r *EventRepo) CountNeedsFinalizeByUser(userID uuid.UUID) (int, error) {
	var count int
	err := r.db.QueryRow(
		`SELECT COUNT(*) FROM events e
		WHERE e.creator_id = $1 AND `+eventNeedsFinalizeCondition,
		userID,
	).Scan(&count)
	return count, err
}

func (r *EventRepo) List(filterStatus, filter string, userID uuid.UUID, participating bool, page, limit int) ([]model.Event, int, error) {
	offset := (page - 1) * limit
	q := buildEventListQuery(filterStatus, filter, userID, participating, limit, offset)

	var total int
	if err := r.db.QueryRow(q.countSQL, q.countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := r.db.Query(q.querySQL, q.queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var e model.Event
		var nt []int64
		if err := rows.Scan(&e.ID, &e.CreatorID, &e.Title, &e.Description, &e.Location,
			&e.Notes, &e.EventDate, &e.Deadline, pq.Array(&nt), &e.NotifiedAt,
			&e.Status, &e.LinkOnly, &e.LoginRequired, &e.ScheduleMode, &e.CandidateDates, &e.FinalizedAt,
			&e.DecisionNotifiedAt, &e.FinalizeNotifiedAt, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, 0, err
		}
		e.NotificationTiming = make([]int, 0, len(nt))
		for _, n := range nt {
			e.NotificationTiming = append(e.NotificationTiming, int(n))
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

func (r *EventRepo) ListAll(page, limit int) ([]model.Event, int, error) {
	var total int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM events`).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	rows, err := r.db.Query(
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at,
		 status, link_only, login_required, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at
		FROM events ORDER BY created_at DESC LIMIT $1 OFFSET $2`,
		limit, offset,
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var e model.Event
		var nt []int64
		if err := rows.Scan(&e.ID, &e.CreatorID, &e.Title, &e.Description, &e.Location,
			&e.Notes, &e.EventDate, &e.Deadline, pq.Array(&nt), &e.NotifiedAt,
			&e.Status, &e.LinkOnly, &e.LoginRequired, &e.ScheduleMode, &e.CandidateDates, &e.FinalizedAt,
			&e.DecisionNotifiedAt, &e.FinalizeNotifiedAt, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, 0, err
		}
		e.NotificationTiming = make([]int, 0, len(nt))
		for _, n := range nt {
			e.NotificationTiming = append(e.NotificationTiming, int(n))
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

func (r *EventRepo) Update(event *model.Event, candidateDatesChanged bool, creatorMarks []string, marksProvided bool) error {
	notifTiming := make([]int64, 0, len(event.NotificationTiming))
	for _, n := range event.NotificationTiming {
		notifTiming = append(notifTiming, int64(n))
	}
	if event.CandidateDates == nil {
		event.CandidateDates = pq.StringArray{}
	}

	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var currentDates pq.StringArray
	var finalizedAt *time.Time
	if err := tx.QueryRow(
		`SELECT candidate_dates, finalized_at FROM events WHERE id = $1 FOR UPDATE`, event.ID,
	).Scan(&currentDates, &finalizedAt); err != nil {
		return err
	}
	if (candidateDatesChanged || marksProvided) && finalizedAt != nil {
		return ErrEventFinalized
	}
	if marksProvided && !candidateDatesChanged && !slices.Equal(currentDates, event.CandidateDates) {
		return ErrCandidateDatesChanged
	}
	if marksProvided {
		expected := currentDates
		if candidateDatesChanged {
			expected = event.CandidateDates
		}
		if len(creatorMarks) != len(expected) {
			return ErrMarksLengthMismatch
		}
	}

	if event.ScheduleMode == model.EventScheduleModeAmbiguous && event.Deadline != nil {
		effectiveDates := currentDates
		if candidateDatesChanged {
			effectiveDates = event.CandidateDates
		}
		earliest := ""
		for i, d := range effectiveDates {
			if i == 0 || d < earliest {
				earliest = d
			}
		}
		if earliest != "" {
			earliestTime, err := time.ParseInLocation("2006-01-02", earliest, time.Local)
			if err == nil && !event.Deadline.Before(earliestTime) {
				return ErrDeadlineConflict
			}
		}
	}

	var candidateParam interface{}
	if candidateDatesChanged {
		candidateParam = event.CandidateDates
	}

	err = tx.QueryRow(
		`UPDATE events SET title=$1, description=$2, location=$3, notes=$4,
		 event_date=$5, deadline=$6, notification_timing=$7, status=$8, link_only=$9,
		 login_required=$10,
		 candidate_dates=COALESCE($11::date[], candidate_dates), updated_at=NOW()
		WHERE id=$12
		RETURNING updated_at`,
		event.Title, event.Description, event.Location, event.Notes,
		event.EventDate, event.Deadline, pq.Array(notifTiming),
		event.Status, event.LinkOnly, event.LoginRequired, candidateParam, event.ID,
	).Scan(&event.UpdatedAt)
	if err != nil {
		return err
	}
	if !candidateDatesChanged {
		event.CandidateDates = currentDates
	}

	if candidateDatesChanged {
		type availabilityRow struct {
			id    uuid.UUID
			marks pq.StringArray
		}
		rows, err := tx.Query(
			`SELECT id, marks FROM event_availability WHERE event_id = $1 FOR UPDATE`, event.ID,
		)
		if err != nil {
			return err
		}
		availabilities := make([]availabilityRow, 0)
		for rows.Next() {
			var a availabilityRow
			if err := rows.Scan(&a.id, &a.marks); err != nil {
				rows.Close()
				return err
			}
			availabilities = append(availabilities, a)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()

		for _, a := range availabilities {
			newMarks := model.RemapMarks(currentDates, a.marks, event.CandidateDates)
			if _, err := tx.Exec(
				`UPDATE event_availability SET marks = $1, updated_at = NOW() WHERE id = $2`,
				pq.Array(newMarks), a.id,
			); err != nil {
				return err
			}
		}
	}

	if marksProvided {
		if _, err := tx.Exec(
			`INSERT INTO event_availability (event_id, user_id, marks)
			VALUES ($1, $2, $3)
			ON CONFLICT (event_id, user_id) DO UPDATE SET marks = EXCLUDED.marks, updated_at = NOW()`,
			event.ID, event.CreatorID, pq.Array(creatorMarks),
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (r *EventRepo) Delete(id uuid.UUID) error {
	_, err := r.db.Exec(`DELETE FROM events WHERE id = $1`, id)
	return err
}

func (r *EventRepo) ResetNotifiedAt(eventID uuid.UUID) error {
	_, err := r.db.Exec(`UPDATE events SET notified_at = '{}' WHERE id = $1`, eventID)
	return err
}

func (r *EventRepo) ResetDeadlineNotificationState(eventID uuid.UUID) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(
		`UPDATE events SET notified_at = '{}', decision_notified_at = NULL WHERE id = $1`,
		eventID,
	); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`DELETE FROM event_notification_deliveries
		WHERE event_id = $1 AND notification_type IN ('reminder', 'decision')`,
		eventID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *EventRepo) ClaimEventNotification(eventID, userID uuid.UUID, notificationType string, timingMinutes int) (bool, error) {
	res, err := r.db.Exec(
		`INSERT INTO event_notification_deliveries (event_id, user_id, notification_type, timing_minutes)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (event_id, user_id, notification_type, timing_minutes) DO NOTHING`,
		eventID, userID, notificationType, timingMinutes,
	)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

func (r *EventRepo) SetNotifiedAt(eventID uuid.UUID, notifiedAt model.TimeArray) error {
	_, err := r.db.Exec(`UPDATE events SET notified_at = $1 WHERE id = $2`, notifiedAt, eventID)
	return err
}

func (r *EventRepo) UpdateNotifiedAt(eventID uuid.UUID, timingIndex int, notifiedAt time.Time) error {
	var nt []int64
	var na model.TimeArray

	err := r.db.QueryRow(
		`SELECT notification_timing, notified_at FROM events WHERE id = $1`,
		eventID,
	).Scan(pq.Array(&nt), &na)
	if err != nil {
		return err
	}

	for len(na) <= timingIndex {
		na = append(na, time.Time{})
	}
	na[timingIndex] = notifiedAt

	_, err = r.db.Exec(
		`UPDATE events SET notified_at = $1 WHERE id = $2`,
		na, eventID,
	)
	return err
}

func (r *EventRepo) FindEventsNeedingNotification() ([]model.Event, error) {
	rows, err := r.db.Query(
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at, status, link_only, created_at, updated_at
		FROM events WHERE status = 'active' AND deadline IS NOT NULL AND notification_timing IS NOT NULL
		AND cardinality(notification_timing) > 0 AND (schedule_mode <> 'ambiguous' OR finalized_at IS NULL)`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var e model.Event
		var nt []int64
		if err := rows.Scan(&e.ID, &e.CreatorID, &e.Title, &e.Description, &e.Location,
			&e.Notes, &e.EventDate, &e.Deadline, pq.Array(&nt), &e.NotifiedAt,
			&e.Status, &e.LinkOnly, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.NotificationTiming = make([]int, 0, len(nt))
		for _, n := range nt {
			e.NotificationTiming = append(e.NotificationTiming, int(n))
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (r *EventRepo) MarkExpired() (int64, error) {
	res, err := r.db.Exec(
		`UPDATE events SET status='completed', updated_at=NOW()
		 WHERE status='active' AND ` + eventEffectiveExpiry + ` IS NOT NULL AND ` + eventEffectiveExpiry + ` <= NOW()`,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (r *EventRepo) CountActiveByUser(userID uuid.UUID) (int, error) {
	var count int
	err := r.db.QueryRow(
		`SELECT COUNT(*) FROM events WHERE creator_id = $1 AND status = 'active'
		AND (schedule_mode <> 'ambiguous' OR finalized_at IS NOT NULL)
		AND (`+eventEffectiveExpiry+` IS NULL OR `+eventEffectiveExpiry+` > NOW())`,
		userID,
	).Scan(&count)
	return count, err
}

func (r *EventRepo) FindEventsNeedingDecisionNotification() ([]model.Event, error) {
	rows, err := r.db.Query(
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at, status, link_only, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at
		FROM events WHERE status = 'active' AND schedule_mode = 'ambiguous'
		AND finalized_at IS NULL AND deadline IS NOT NULL AND deadline <= NOW() AND decision_notified_at IS NULL`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var e model.Event
		var nt []int64
		if err := rows.Scan(&e.ID, &e.CreatorID, &e.Title, &e.Description, &e.Location,
			&e.Notes, &e.EventDate, &e.Deadline, pq.Array(&nt), &e.NotifiedAt,
			&e.Status, &e.LinkOnly, &e.ScheduleMode, &e.CandidateDates, &e.FinalizedAt,
			&e.DecisionNotifiedAt, &e.FinalizeNotifiedAt, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.NotificationTiming = make([]int, 0, len(nt))
		for _, n := range nt {
			e.NotificationTiming = append(e.NotificationTiming, int(n))
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (r *EventRepo) FindEventsNeedingFinalizeNotification() ([]model.Event, error) {
	rows, err := r.db.Query(
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at, status, link_only, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at
		FROM events WHERE schedule_mode = 'ambiguous' AND status = 'active' AND finalized_at IS NOT NULL AND finalize_notified_at IS NULL`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var e model.Event
		var nt []int64
		if err := rows.Scan(&e.ID, &e.CreatorID, &e.Title, &e.Description, &e.Location,
			&e.Notes, &e.EventDate, &e.Deadline, pq.Array(&nt), &e.NotifiedAt,
			&e.Status, &e.LinkOnly, &e.ScheduleMode, &e.CandidateDates, &e.FinalizedAt,
			&e.DecisionNotifiedAt, &e.FinalizeNotifiedAt, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.NotificationTiming = make([]int, 0, len(nt))
		for _, n := range nt {
			e.NotificationTiming = append(e.NotificationTiming, int(n))
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (r *EventRepo) FinalizeTx(eventID uuid.UUID, date string, eventDate time.Time, creatorID uuid.UUID) (bool, error) {
	tx, err := r.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var candidateDates pq.StringArray
	var finalizedAt *time.Time
	if err := tx.QueryRow(
		`SELECT candidate_dates, finalized_at FROM events WHERE id = $1 FOR UPDATE`, eventID,
	).Scan(&candidateDates, &finalizedAt); err != nil {
		return false, err
	}
	if finalizedAt != nil {
		return false, nil
	}

	idx := -1
	for i, d := range candidateDates {
		if d == date {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false, ErrCandidateNotFound
	}

	if _, err := tx.Exec(
		`UPDATE event_participants SET status = 'declined', updated_at = NOW()
		WHERE event_id = $1 AND user_id <> $2`,
		eventID, creatorID,
	); err != nil {
		return false, err
	}

	if _, err := tx.Exec(
		`UPDATE event_participants ep
		SET status = 'attending', updated_at = NOW()
		FROM event_availability av
		WHERE av.event_id = ep.event_id AND av.user_id = ep.user_id
		AND ep.event_id = $1 AND ep.user_id <> $2 AND av.marks[$3] = 'o'`,
		eventID, creatorID, idx+1,
	); err != nil {
		return false, err
	}

	res, err := tx.Exec(
		`UPDATE events SET event_date = $1, finalized_at = NOW(), updated_at = NOW() WHERE id = $2 AND finalized_at IS NULL`,
		eventDate, eventID,
	)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}

	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (r *EventRepo) SetDecisionNotifiedAt(eventID uuid.UUID, t time.Time) error {
	_, err := r.db.Exec(`UPDATE events SET decision_notified_at = $1 WHERE id = $2`, t, eventID)
	return err
}

func (r *EventRepo) SetFinalizeNotifiedAt(eventID uuid.UUID, t time.Time) error {
	_, err := r.db.Exec(`UPDATE events SET finalize_notified_at = $1 WHERE id = $2`, t, eventID)
	return err
}

func (r *EventRepo) ListEventDayNotificationTargets(dayStart, dayEnd time.Time, dateKey string) ([]model.EventDayNotificationTarget, error) {
	rows, err := r.db.Query(
		`SELECT e.id, e.title, e.event_date, ep.user_id
		FROM events e
		JOIN event_participants ep ON ep.event_id = e.id AND ep.status = 'attending'
		JOIN users u ON u.id = ep.user_id AND u.is_active AND u.notify_on_event_day
		WHERE e.status <> 'cancelled'
		AND e.event_date IS NOT NULL
		AND e.event_date >= $1
		AND e.event_date < $2
		AND (
			e.schedule_mode <> 'ambiguous'
			OR (
				e.finalized_at IS NOT NULL
				AND (
					ep.updated_at > e.finalized_at
					OR EXISTS (
						SELECT 1 FROM event_availability av
						WHERE av.event_id = e.id
						AND av.user_id = ep.user_id
						AND av.marks[array_position(e.candidate_dates, $3::date)] = 'o'
					)
				)
			)
		)
		ORDER BY e.id, ep.user_id`,
		dayStart, dayEnd, dateKey,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targets := []model.EventDayNotificationTarget{}
	for rows.Next() {
		var target model.EventDayNotificationTarget
		if err := rows.Scan(&target.EventID, &target.Title, &target.EventDate, &target.UserID); err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return targets, nil
}

func (r *EventRepo) ClaimEventDayNotification(eventID, userID uuid.UUID, dateKey string, dayStart, dayEnd time.Time) (bool, error) {
	res, err := r.db.Exec(
		`INSERT INTO event_day_notification_deliveries (event_id, user_id, event_date)
		SELECT e.id, ep.user_id, $3::date
		FROM events e
		JOIN event_participants ep ON ep.event_id = e.id AND ep.user_id = $2 AND ep.status = 'attending'
		JOIN users u ON u.id = ep.user_id AND u.is_active AND u.notify_on_event_day
		WHERE e.id = $1
		AND e.status <> 'cancelled'
		AND e.event_date IS NOT NULL
		AND e.event_date >= $4
		AND e.event_date < $5
		AND (
			e.schedule_mode <> 'ambiguous'
			OR (
				e.finalized_at IS NOT NULL
				AND (
					ep.updated_at > e.finalized_at
					OR EXISTS (
						SELECT 1 FROM event_availability av
						WHERE av.event_id = e.id
						AND av.user_id = ep.user_id
						AND av.marks[array_position(e.candidate_dates, $3::date)] = 'o'
					)
				)
			)
		)
		ON CONFLICT (event_id, user_id, event_date) DO NOTHING`,
		eventID, userID, dateKey, dayStart, dayEnd,
	)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected == 1, nil
}

func scanParticipants(rows *sql.Rows) ([]model.Participant, error) {
	participants := make([]model.Participant, 0)
	for rows.Next() {
		var p model.Participant
		if err := rows.Scan(&p.ID, &p.EventID, &p.UserID, &p.Status, &p.Comment,
			&p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		participants = append(participants, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return participants, nil
}
