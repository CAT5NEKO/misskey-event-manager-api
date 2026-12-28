package repository

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

var (
	ErrEventFinalized        = errors.New("event finalized")
	ErrCandidateNotFound     = errors.New("candidate date not found")
	ErrCandidateDatesChanged = errors.New("candidate dates changed")
	ErrDeadlineConflict      = errors.New("deadline conflicts with candidate dates")
)

type EventRepo struct {
	db *sqlx.DB
}

type eventRow struct {
	ID                  uuid.UUID       `db:"id"`
	CreatorID           uuid.UUID       `db:"creator_id"`
	Title               string          `db:"title"`
	Description         *string         `db:"description"`
	Location            *string         `db:"location"`
	Notes               *string         `db:"notes"`
	ContactURL          *string         `db:"contact_url"`
	EventDate           *time.Time      `db:"event_date"`
	Deadline            *time.Time      `db:"deadline"`
	NotificationTiming  pq.Int64Array   `db:"notification_timing"`
	NotifiedAt          model.TimeArray `db:"notified_at"`
	Status              string          `db:"status"`
	LinkOnly            bool            `db:"link_only"`
	LoginRequired       bool            `db:"login_required"`
	ScheduleMode        string          `db:"schedule_mode"`
	CandidateDates      pq.StringArray  `db:"candidate_dates"`
	FinalizedAt         *time.Time      `db:"finalized_at"`
	DecisionNotifiedAt  *time.Time      `db:"decision_notified_at"`
	FinalizeNotifiedAt  *time.Time      `db:"finalize_notified_at"`
	PostponedNotifiedAt *time.Time      `db:"postponed_notified_at"`
	PostponedBy         *uuid.UUID      `db:"postponed_by"`
	CreatedAt           time.Time       `db:"created_at"`
	UpdatedAt           time.Time       `db:"updated_at"`
	HasOGPImage         bool            `db:"has_ogp_image"`
}

func (r eventRow) toModel() model.Event {
	e := model.Event{
		ID:                  r.ID,
		CreatorID:           r.CreatorID,
		Title:               r.Title,
		Description:         r.Description,
		Location:            r.Location,
		Notes:               r.Notes,
		ContactURL:          r.ContactURL,
		EventDate:           r.EventDate,
		Deadline:            r.Deadline,
		NotifiedAt:          r.NotifiedAt,
		Status:              r.Status,
		LinkOnly:            r.LinkOnly,
		LoginRequired:       r.LoginRequired,
		ScheduleMode:        r.ScheduleMode,
		CandidateDates:      r.CandidateDates,
		FinalizedAt:         r.FinalizedAt,
		DecisionNotifiedAt:  r.DecisionNotifiedAt,
		FinalizeNotifiedAt:  r.FinalizeNotifiedAt,
		PostponedNotifiedAt: r.PostponedNotifiedAt,
		PostponedBy:         r.PostponedBy,
		CreatedAt:           r.CreatedAt,
		UpdatedAt:           r.UpdatedAt,
		HasOGPImage:         r.HasOGPImage,
	}
	e.NotificationTiming = make([]int, 0, len(r.NotificationTiming))
	for _, n := range r.NotificationTiming {
		e.NotificationTiming = append(e.NotificationTiming, int(n))
	}
	return e
}

func NewEventRepo(db *sql.DB) *EventRepo {
	return &EventRepo{db: newSQLX(db)}
}

func (r *EventRepo) Create(event *model.Event) error {
	notifTiming := make(pq.Int64Array, 0, len(event.NotificationTiming))
	for _, n := range event.NotificationTiming {
		notifTiming = append(notifTiming, int64(n))
	}

	if event.CandidateDates == nil {
		event.CandidateDates = pq.StringArray{}
	}

	return namedQueryRow(r.db,
		`INSERT INTO events (creator_id, title, description, location, notes, contact_url, event_date, deadline, notification_timing, status, link_only, login_required, schedule_mode, candidate_dates)
		VALUES (:creator_id, :title, :description, :location, :notes, :contact_url, :event_date, :deadline, :notification_timing, :status, :link_only, :login_required, :schedule_mode, :candidate_dates)
		RETURNING id, created_at, updated_at`,
		map[string]interface{}{
			"creator_id":          event.CreatorID,
			"title":               event.Title,
			"description":         event.Description,
			"location":            event.Location,
			"notes":               event.Notes,
			"contact_url":         event.ContactURL,
			"event_date":          event.EventDate,
			"deadline":            event.Deadline,
			"notification_timing": notifTiming,
			"status":              event.Status,
			"link_only":           event.LinkOnly,
			"login_required":      event.LoginRequired,
			"schedule_mode":       event.ScheduleMode,
			"candidate_dates":     event.CandidateDates,
		},
		&event.ID, &event.CreatedAt, &event.UpdatedAt,
	)
}

func (r *EventRepo) FindByID(id uuid.UUID) (*model.Event, error) {
	var row eventRow
	err := namedGet(r.db, &row,
		`SELECT id, creator_id, title, description, location, notes, contact_url, event_date, deadline,
		 notification_timing, notified_at, status, link_only, login_required, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at,
		 ogp_image IS NOT NULL AS has_ogp_image
		FROM events WHERE id = :id`,
		map[string]interface{}{"id": id},
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	event := row.toModel()
	return &event, nil
}

func (r *EventRepo) SetOGPImage(eventID uuid.UUID, img []byte, width, height int) error {
	_, err := namedExec(r.db,
		`UPDATE events SET ogp_image = :img, ogp_image_width = :width, ogp_image_height = :height, updated_at = NOW() WHERE id = :id`,
		map[string]interface{}{"img": img, "width": width, "height": height, "id": eventID},
	)
	return err
}

func (r *EventRepo) GetOGPImage(eventID uuid.UUID) ([]byte, error) {
	var img []byte
	err := namedQueryRow(r.db, `SELECT ogp_image FROM events WHERE id = :id`, map[string]interface{}{"id": eventID}, &img)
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
	err := namedQueryRow(r.db, `SELECT ogp_image FROM events WHERE id = :id AND login_required = FALSE`, map[string]interface{}{"id": eventID}, &img)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return img, nil
}

func (r *EventRepo) ClearOGPImage(eventID uuid.UUID) error {
	_, err := namedExec(r.db,
		`UPDATE events SET ogp_image = NULL, ogp_image_width = NULL, ogp_image_height = NULL, updated_at = NOW() WHERE id = :id`,
		map[string]interface{}{"id": eventID},
	)
	return err
}

func (r *EventRepo) FindOGPMeta(id uuid.UUID) (string, bool, time.Time, int, int, error) {
	var meta struct {
		Title     string    `db:"title"`
		HasImage  bool      `db:"has_image"`
		UpdatedAt time.Time `db:"updated_at"`
		Width     int       `db:"width"`
		Height    int       `db:"height"`
	}
	err := namedGet(r.db, &meta,
		`SELECT title, ogp_image IS NOT NULL AS has_image, updated_at, COALESCE(ogp_image_width, 0) AS width, COALESCE(ogp_image_height, 0) AS height FROM events WHERE id = :id AND login_required = FALSE`,
		map[string]interface{}{"id": id},
	)
	if err == sql.ErrNoRows {
		return "", false, time.Time{}, 0, 0, nil
	}
	if err != nil {
		return "", false, time.Time{}, 0, 0, err
	}
	return meta.Title, meta.HasImage, meta.UpdatedAt, meta.Width, meta.Height, nil
}

type eventListQuery struct {
	countSQL string
	querySQL string
	args     map[string]interface{}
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

func eventListFilterSQL(filter string) string {
	switch filter {
	case "active", "upcoming":
		return " AND e.status = 'active' AND (" + eventEffectiveExpiryAliased + " IS NULL OR " + eventEffectiveExpiryAliased + " > NOW())"
	case "recruiting":
		return " AND " + eventRecruitingCondition
	case "confirmed":
		return " AND " + eventConfirmedCondition
	case "needs_finalize":
		return " AND " + eventNeedsFinalizeCondition + " AND e.creator_id = :creator_id"
	case "past":
		return " AND (e.status IN ('completed', 'cancelled', 'postponed') OR (e.status = 'active' AND " + eventEffectiveExpiryAliased + " IS NOT NULL AND " + eventEffectiveExpiryAliased + " <= NOW()))"
	}
	return ""
}

func buildEventListQuery(filterStatus, filter string, userID uuid.UUID, participating bool, limit, offset int) eventListQuery {
	args := map[string]interface{}{
		"user_id":    userID,
		"creator_id": userID,
		"limit":      limit,
		"offset":     offset,
	}
	if participating {
		where := " WHERE ep.user_id = :user_id AND ep.status IN ('attending', 'pending')"
		if filter == "" && filterStatus != "" {
			args["status"] = filterStatus
			where += " AND e.status = :status"
		}
		where += eventListFilterSQL(filter)

		return eventListQuery{
			countSQL: `SELECT COUNT(DISTINCT e.id) FROM events e
			INNER JOIN event_participants ep ON e.id = ep.event_id` + where,
			querySQL: `SELECT DISTINCT e.id, e.creator_id, e.title, e.description, e.location, e.notes,
			 e.event_date, e.deadline, e.notification_timing, e.notified_at,
			 e.status, e.link_only, e.login_required, e.schedule_mode, e.candidate_dates,
			 e.finalized_at, e.decision_notified_at, e.finalize_notified_at, e.created_at, e.updated_at
			FROM events e
			INNER JOIN event_participants ep ON e.id = ep.event_id` + where + `
			ORDER BY e.deadline ASC NULLS LAST, e.created_at DESC
			LIMIT :limit OFFSET :offset`,
			args: args,
		}
	}

	where := " WHERE 1=1"
	if filter == "" && filterStatus != "" {
		args["status"] = filterStatus
		where += " AND e.status = :status"
	}
	where += " AND (e.link_only = FALSE OR e.creator_id = :user_id)"
	where += eventListFilterSQL(filter)
	return eventListQuery{
		countSQL: `SELECT COUNT(*) FROM events e` + where,
		querySQL: `SELECT e.id, e.creator_id, e.title, e.description, e.location, e.notes,
			 e.event_date, e.deadline, e.notification_timing, e.notified_at,
			 e.status, e.link_only, e.login_required, e.schedule_mode, e.candidate_dates,
			 e.finalized_at, e.decision_notified_at, e.finalize_notified_at, e.created_at, e.updated_at
			FROM events e` + where + `
			ORDER BY e.created_at DESC
			LIMIT :limit OFFSET :offset`,
		args: args,
	}
}

func (r *EventRepo) CountNeedsFinalizeByUser(userID uuid.UUID) (int, error) {
	var count int
	err := namedQueryRow(r.db,
		`SELECT COUNT(*) FROM events e
		WHERE e.creator_id = :creator_id AND `+eventNeedsFinalizeCondition,
		map[string]interface{}{"creator_id": userID},
		&count,
	)
	return count, err
}

func (r *EventRepo) List(filterStatus, filter string, userID uuid.UUID, participating bool, page, limit int) ([]model.Event, int, error) {
	offset := (page - 1) * limit
	q := buildEventListQuery(filterStatus, filter, userID, participating, limit, offset)

	var total int
	if err := namedQueryRow(r.db, q.countSQL, q.args, &total); err != nil {
		return nil, 0, err
	}

	rows, err := namedQueryx(r.db, q.querySQL, q.args)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var row eventRow
		if err := rows.StructScan(&row); err != nil {
			return nil, 0, err
		}
		events = append(events, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

type profileEventRow struct {
	ID           uuid.UUID  `db:"id"`
	Title        string     `db:"title"`
	EventDate    *time.Time `db:"event_date"`
	Deadline     *time.Time `db:"deadline"`
	Status       string     `db:"status"`
	ScheduleMode string     `db:"schedule_mode"`
	FinalizedAt  *time.Time `db:"finalized_at"`
}

func (r profileEventRow) toModel() model.ProfileEvent {
	return model.ProfileEvent{
		ID:           r.ID,
		Title:        r.Title,
		EventDate:    r.EventDate,
		Deadline:     r.Deadline,
		Status:       r.Status,
		ScheduleMode: r.ScheduleMode,
		FinalizedAt:  r.FinalizedAt,
	}
}

func (r *EventRepo) profileEventFilter(userID uuid.UUID, past bool) (string, map[string]interface{}) {
	membership := `(e.creator_id = :user_id OR EXISTS (
		SELECT 1 FROM event_participants ep
		WHERE ep.event_id = e.id AND ep.user_id = :user_id AND ep.status = 'attending'
	))`
	condition := "e.status = 'active' AND (" + eventEffectiveExpiryAliased + " IS NULL OR " + eventEffectiveExpiryAliased + " > NOW())"
	if past {
		condition = "(e.status IN ('completed', 'cancelled', 'postponed') OR (e.status = 'active' AND " + eventEffectiveExpiryAliased + " IS NOT NULL AND " + eventEffectiveExpiryAliased + " <= NOW()))"
	}
	return "e.link_only = FALSE AND " + membership + " AND " + condition, map[string]interface{}{"user_id": userID}
}

func (r *EventRepo) CountProfileEvents(userID uuid.UUID, past bool) (int, error) {
	filter, args := r.profileEventFilter(userID, past)
	var count int
	if err := namedQueryRow(r.db, `SELECT COUNT(*) FROM events e WHERE `+filter, args, &count); err != nil {
		return 0, err
	}
	return count, nil
}

func (r *EventRepo) ListProfileEvents(userID uuid.UUID, past bool, limit, offset int) ([]model.ProfileEvent, error) {
	filter, args := r.profileEventFilter(userID, past)
	args["limit"] = limit
	args["offset"] = offset
	order := "COALESCE(" + eventEffectiveExpiryAliased + ", e.deadline, e.created_at) ASC NULLS LAST, e.id ASC"
	if past {
		order = "COALESCE(" + eventEffectiveExpiryAliased + ", e.updated_at, e.created_at) DESC NULLS LAST, e.id DESC"
	}
	rows, err := namedQueryx(r.db,
		`SELECT e.id, e.title, e.event_date, e.deadline, e.status, e.schedule_mode, e.finalized_at
		FROM events e
		WHERE `+filter+`
		ORDER BY `+order+`
		LIMIT :limit OFFSET :offset`,
		args,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := make([]model.ProfileEvent, 0)
	for rows.Next() {
		var row profileEventRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		events = append(events, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (r *EventRepo) ListAll(page, limit int) ([]model.Event, int, error) {
	var total int
	err := namedQueryRow(r.db, `SELECT COUNT(*) FROM events`, map[string]interface{}{}, &total)
	if err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	rows, err := namedQueryx(r.db,
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at,
		 status, link_only, login_required, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at
		FROM events ORDER BY created_at DESC LIMIT :limit OFFSET :offset`,
		map[string]interface{}{"limit": limit, "offset": offset},
	)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var row eventRow
		if err := rows.StructScan(&row); err != nil {
			return nil, 0, err
		}
		events = append(events, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return events, total, nil
}

func (r *EventRepo) Update(event *model.Event, candidateDatesChanged bool, creatorMarks []string, marksProvided bool, actorID uuid.UUID) error {
	notifTiming := make(pq.Int64Array, 0, len(event.NotificationTiming))
	for _, n := range event.NotificationTiming {
		notifTiming = append(notifTiming, int64(n))
	}
	if event.CandidateDates == nil {
		event.CandidateDates = pq.StringArray{}
	}

	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var currentDates pq.StringArray
	var finalizedAt *time.Time
	var currentStatus string
	if err := namedQueryRow(tx,
		`SELECT candidate_dates, finalized_at, status FROM events WHERE id = :id FOR UPDATE`,
		map[string]interface{}{"id": event.ID},
		&currentDates, &finalizedAt, &currentStatus,
	); err != nil {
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

	err = namedQueryRow(tx,
		`UPDATE events SET title=:title, description=:description, location=:location, notes=:notes,
		 contact_url=:contact_url,
		 event_date=:event_date, deadline=:deadline, notification_timing=:notification_timing, status=:status, link_only=:link_only,
		 login_required=:login_required,
		 candidate_dates=COALESCE(CAST(:candidate_dates AS date[]), candidate_dates), updated_at=NOW()
		WHERE id=:id
		RETURNING updated_at`,
		map[string]interface{}{
			"title":               event.Title,
			"description":         event.Description,
			"location":            event.Location,
			"notes":               event.Notes,
			"contact_url":         event.ContactURL,
			"event_date":          event.EventDate,
			"deadline":            event.Deadline,
			"notification_timing": notifTiming,
			"status":              event.Status,
			"link_only":           event.LinkOnly,
			"login_required":      event.LoginRequired,
			"candidate_dates":     candidateParam,
			"id":                  event.ID,
		},
		&event.UpdatedAt,
	)
	if err != nil {
		return err
	}
	if !candidateDatesChanged {
		event.CandidateDates = currentDates
	}

	postponedTransition := event.Status == model.EventStatusPostponed && currentStatus != model.EventStatusPostponed
	leftPostponed := event.Status != model.EventStatusPostponed && currentStatus == model.EventStatusPostponed
	if postponedTransition || leftPostponed {
		var postponedBy interface{}
		if postponedTransition {
			postponedBy = actorID
		}
		if _, err := namedExec(tx,
			`UPDATE events SET postponed_by = :postponed_by, postponed_notified_at = NULL WHERE id = :id`,
			map[string]interface{}{"postponed_by": postponedBy, "id": event.ID},
		); err != nil {
			return err
		}
		if _, err := namedExec(tx,
			`DELETE FROM event_notification_deliveries
			WHERE event_id = :event_id AND notification_type = 'postponed'`,
			map[string]interface{}{"event_id": event.ID},
		); err != nil {
			return err
		}
	}

	if candidateDatesChanged {
		type availabilityRow struct {
			ID    uuid.UUID      `db:"id"`
			Marks pq.StringArray `db:"marks"`
		}
		rows, err := namedQueryx(tx,
			`SELECT id, marks FROM event_availability WHERE event_id = :event_id FOR UPDATE`,
			map[string]interface{}{"event_id": event.ID},
		)
		if err != nil {
			return err
		}
		availabilities := make([]availabilityRow, 0)
		for rows.Next() {
			var a availabilityRow
			if err := rows.StructScan(&a); err != nil {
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
			newMarks := model.RemapMarks(currentDates, a.Marks, event.CandidateDates)
			if _, err := namedExec(tx,
				`UPDATE event_availability SET marks = :marks, updated_at = NOW() WHERE id = :id`,
				map[string]interface{}{"marks": pq.Array(newMarks), "id": a.ID},
			); err != nil {
				return err
			}
		}
	}

	if marksProvided {
		if _, err := namedExec(tx,
			`INSERT INTO event_availability (event_id, user_id, marks)
			VALUES (:event_id, :user_id, :marks)
			ON CONFLICT (event_id, user_id) DO UPDATE SET marks = EXCLUDED.marks, updated_at = NOW()`,
			map[string]interface{}{
				"event_id": event.ID,
				"user_id":  event.CreatorID,
				"marks":    pq.Array(creatorMarks),
			},
		); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func (r *EventRepo) Delete(id uuid.UUID) error {
	_, err := namedExec(r.db, `DELETE FROM events WHERE id = :id`, map[string]interface{}{"id": id})
	return err
}

func (r *EventRepo) ResetNotifiedAt(eventID uuid.UUID) error {
	_, err := namedExec(r.db, `UPDATE events SET notified_at = '{}' WHERE id = :id`, map[string]interface{}{"id": eventID})
	return err
}

func (r *EventRepo) ResetDeadlineNotificationState(eventID uuid.UUID) error {
	tx, err := r.db.Beginx()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := namedExec(tx,
		`UPDATE events SET notified_at = '{}', decision_notified_at = NULL WHERE id = :id`,
		map[string]interface{}{"id": eventID},
	); err != nil {
		return err
	}
	if _, err := namedExec(tx,
		`DELETE FROM event_notification_deliveries
		WHERE event_id = :event_id AND notification_type IN ('reminder', 'decision')`,
		map[string]interface{}{"event_id": eventID},
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (r *EventRepo) ClaimEventNotification(eventID, userID uuid.UUID, notificationType string, timingMinutes int) (bool, error) {
	res, err := namedExec(r.db,
		`INSERT INTO event_notification_deliveries (event_id, user_id, notification_type, timing_minutes)
		VALUES (:event_id, :user_id, :notification_type, :timing_minutes)
		ON CONFLICT (event_id, user_id, notification_type, timing_minutes) DO NOTHING`,
		map[string]interface{}{
			"event_id":          eventID,
			"user_id":           userID,
			"notification_type": notificationType,
			"timing_minutes":    timingMinutes,
		},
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

func (r *EventRepo) ReleaseEventNotificationClaim(eventID, userID uuid.UUID, notificationType string, timingMinutes int) error {
	_, err := namedExec(r.db,
		`DELETE FROM event_notification_deliveries
		WHERE event_id = :event_id AND user_id = :user_id
		AND notification_type = :notification_type AND timing_minutes = :timing_minutes`,
		map[string]interface{}{
			"event_id":          eventID,
			"user_id":           userID,
			"notification_type": notificationType,
			"timing_minutes":    timingMinutes,
		},
	)
	return err
}

func (r *EventRepo) SetNotifiedAt(eventID uuid.UUID, notifiedAt model.TimeArray) error {
	_, err := namedExec(r.db, `UPDATE events SET notified_at = :notified_at WHERE id = :id`, map[string]interface{}{
		"notified_at": notifiedAt,
		"id":          eventID,
	})
	return err
}

func (r *EventRepo) UpdateNotifiedAt(eventID uuid.UUID, timingIndex int, notifiedAt time.Time) error {
	var nt pq.Int64Array
	var na model.TimeArray

	err := namedQueryRow(r.db,
		`SELECT notification_timing, notified_at FROM events WHERE id = :id`,
		map[string]interface{}{"id": eventID},
		&nt, &na,
	)
	if err != nil {
		return err
	}

	for len(na) <= timingIndex {
		na = append(na, time.Time{})
	}
	na[timingIndex] = notifiedAt

	_, err = namedExec(r.db,
		`UPDATE events SET notified_at = :notified_at WHERE id = :id`,
		map[string]interface{}{"notified_at": na, "id": eventID},
	)
	return err
}

func (r *EventRepo) FindEventsNeedingNotification() ([]model.Event, error) {
	rows, err := namedQueryx(r.db,
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at, status, link_only, created_at, updated_at
		FROM events WHERE status = 'active' AND deadline IS NOT NULL AND notification_timing IS NOT NULL
		AND cardinality(notification_timing) > 0 AND (schedule_mode <> 'ambiguous' OR finalized_at IS NULL)`,
		map[string]interface{}{},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var row eventRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		events = append(events, row.toModel())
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
	err := namedQueryRow(r.db,
		`SELECT COUNT(*) FROM events WHERE creator_id = :creator_id AND status = 'active'
		AND (schedule_mode <> 'ambiguous' OR finalized_at IS NOT NULL)
		AND (`+eventEffectiveExpiry+` IS NULL OR `+eventEffectiveExpiry+` > NOW())`,
		map[string]interface{}{"creator_id": userID},
		&count,
	)
	return count, err
}

func (r *EventRepo) FindEventsNeedingDecisionNotification() ([]model.Event, error) {
	rows, err := namedQueryx(r.db,
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at, status, link_only, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at
		FROM events WHERE status = 'active' AND schedule_mode = 'ambiguous'
		AND finalized_at IS NULL AND deadline IS NOT NULL AND deadline <= NOW() AND decision_notified_at IS NULL`,
		map[string]interface{}{},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var row eventRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		events = append(events, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (r *EventRepo) FindEventsNeedingFinalizeNotification() ([]model.Event, error) {
	rows, err := namedQueryx(r.db,
		`SELECT id, creator_id, title, description, location, notes,
		 event_date, deadline, notification_timing, notified_at, status, link_only, schedule_mode, candidate_dates,
		 finalized_at, decision_notified_at, finalize_notified_at, created_at, updated_at
		FROM events WHERE schedule_mode = 'ambiguous' AND status = 'active' AND finalized_at IS NOT NULL AND finalize_notified_at IS NULL`,
		map[string]interface{}{},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var row eventRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		events = append(events, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (r *EventRepo) FindEventsNeedingPostponedNotification() ([]model.Event, error) {
	rows, err := namedQueryx(r.db,
		`SELECT id, creator_id, title, event_date, deadline, status, schedule_mode,
		 postponed_notified_at, postponed_by, created_at, updated_at
		FROM events WHERE status = 'postponed' AND postponed_notified_at IS NULL`,
		map[string]interface{}{},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	events := []model.Event{}
	for rows.Next() {
		var row eventRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		events = append(events, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

func (r *EventRepo) SetPostponedNotifiedAt(eventID uuid.UUID, notifiedAt time.Time) error {
	_, err := namedExec(r.db,
		`UPDATE events SET postponed_notified_at = :notified_at WHERE id = :id`,
		map[string]interface{}{"notified_at": notifiedAt, "id": eventID},
	)
	return err
}

func (r *EventRepo) FinalizeTx(eventID uuid.UUID, date string, eventDate time.Time, creatorID uuid.UUID) (bool, error) {
	tx, err := r.db.Beginx()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var candidateDates pq.StringArray
	var finalizedAt *time.Time
	if err := namedQueryRow(tx,
		`SELECT candidate_dates, finalized_at FROM events WHERE id = :id FOR UPDATE`,
		map[string]interface{}{"id": eventID},
		&candidateDates, &finalizedAt,
	); err != nil {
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

	if _, err := namedExec(tx,
		`UPDATE event_participants SET status = 'declined', updated_at = NOW()
		WHERE event_id = :event_id AND user_id <> :user_id`,
		map[string]interface{}{"event_id": eventID, "user_id": creatorID},
	); err != nil {
		return false, err
	}

	if _, err := namedExec(tx,
		`UPDATE event_participants ep
		SET status = 'attending', updated_at = NOW()
		FROM event_availability av
		WHERE av.event_id = ep.event_id AND av.user_id = ep.user_id
		AND ep.event_id = :event_id AND ep.user_id <> :user_id AND av.marks[:mark_index] = 'o'`,
		map[string]interface{}{"event_id": eventID, "user_id": creatorID, "mark_index": idx + 1},
	); err != nil {
		return false, err
	}

	res, err := namedExec(tx,
		`UPDATE events SET event_date = :event_date, finalized_at = NOW(), updated_at = NOW() WHERE id = :id AND finalized_at IS NULL`,
		map[string]interface{}{"event_date": eventDate, "id": eventID},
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
	_, err := namedExec(r.db,
		`UPDATE events SET decision_notified_at = :notified_at WHERE id = :id`,
		map[string]interface{}{"notified_at": t, "id": eventID},
	)
	return err
}

func (r *EventRepo) SetFinalizeNotifiedAt(eventID uuid.UUID, t time.Time) error {
	_, err := namedExec(r.db,
		`UPDATE events SET finalize_notified_at = :notified_at WHERE id = :id`,
		map[string]interface{}{"notified_at": t, "id": eventID},
	)
	return err
}

func (r *EventRepo) ListEventDayNotificationTargets(dayStart, dayEnd time.Time, dateKey string) ([]model.EventDayNotificationTarget, error) {
	rows, err := namedQueryx(r.db,
		`SELECT e.id, e.title, e.event_date, ep.user_id
		FROM events e
		JOIN event_participants ep ON ep.event_id = e.id AND ep.status = 'attending'
		JOIN users u ON u.id = ep.user_id AND u.is_active AND u.notify_on_event_day
		WHERE e.status NOT IN ('cancelled', 'postponed')
		AND e.event_date IS NOT NULL
		AND e.event_date >= :day_start
		AND e.event_date < :day_end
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
						AND av.marks[array_position(e.candidate_dates, CAST(:date_key AS date))] = 'o'
					)
				)
			)
		)
		ORDER BY e.id, ep.user_id`,
		map[string]interface{}{"day_start": dayStart, "day_end": dayEnd, "date_key": dateKey},
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targets := []model.EventDayNotificationTarget{}
	for rows.Next() {
		var target struct {
			EventID   uuid.UUID `db:"id"`
			Title     string    `db:"title"`
			EventDate time.Time `db:"event_date"`
			UserID    uuid.UUID `db:"user_id"`
		}
		if err := rows.StructScan(&target); err != nil {
			return nil, err
		}
		targets = append(targets, model.EventDayNotificationTarget{
			EventID: target.EventID, Title: target.Title,
			EventDate: target.EventDate, UserID: target.UserID,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return targets, nil
}

func (r *EventRepo) ClaimEventDayNotification(eventID, userID uuid.UUID, dateKey string, dayStart, dayEnd time.Time) (bool, error) {
	res, err := namedExec(r.db,
		`INSERT INTO event_day_notification_deliveries (event_id, user_id, event_date)
		SELECT e.id, ep.user_id, CAST(:date_key AS date)
		FROM events e
		JOIN event_participants ep ON ep.event_id = e.id AND ep.user_id = :user_id AND ep.status = 'attending'
		JOIN users u ON u.id = ep.user_id AND u.is_active AND u.notify_on_event_day
		WHERE e.id = :event_id
		AND e.status NOT IN ('cancelled', 'postponed')
		AND e.event_date IS NOT NULL
		AND e.event_date >= :day_start
		AND e.event_date < :day_end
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
						AND av.marks[array_position(e.candidate_dates, CAST(:date_key AS date))] = 'o'
					)
				)
			)
		)
		ON CONFLICT (event_id, user_id, event_date) DO NOTHING`,
		map[string]interface{}{
			"event_id":  eventID,
			"user_id":   userID,
			"date_key":  dateKey,
			"day_start": dayStart,
			"day_end":   dayEnd,
		},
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
