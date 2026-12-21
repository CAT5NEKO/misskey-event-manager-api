package repository

import (
	"database/sql"
	"encoding/json"
	"time"

	"miSchedule/internal/model"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

type AuditLogRepo struct {
	db *sqlx.DB
}

func NewAuditLogRepo(db *sql.DB) *AuditLogRepo {
	return &AuditLogRepo{db: newSQLX(db)}
}

type auditLogRow struct {
	ID         uuid.UUID  `db:"id"`
	ActorID    *uuid.UUID `db:"actor_id"`
	Action     string     `db:"action"`
	TargetType *string    `db:"target_type"`
	TargetID   *uuid.UUID `db:"target_id"`
	Details    []byte     `db:"details"`
	IPAddress  *string    `db:"ip_address"`
	UserAgent  *string    `db:"user_agent"`
	CreatedAt  time.Time  `db:"created_at"`
}

func (r auditLogRow) toModel() model.AuditLog {
	log := model.AuditLog{
		ID:         r.ID,
		ActorID:    r.ActorID,
		Action:     r.Action,
		TargetType: r.TargetType,
		TargetID:   r.TargetID,
		IPAddress:  r.IPAddress,
		UserAgent:  r.UserAgent,
		CreatedAt:  r.CreatedAt,
	}
	if len(r.Details) > 0 {
		log.Details = append(json.RawMessage(nil), r.Details...)
	}
	return log
}

func (r *AuditLogRepo) Create(log *model.AuditLog) error {
	var detailsParam interface{} = nil
	if log.Details != nil && len(log.Details) > 0 {
		detailsParam = log.Details
	}

	return namedQueryRow(r.db,
		`INSERT INTO audit_logs (actor_id, action, target_type, target_id, details, ip_address, user_agent)
		VALUES (:actor_id, :action, :target_type, :target_id, :details, :ip_address, :user_agent)
		RETURNING id, created_at`,
		map[string]interface{}{
			"actor_id":    log.ActorID,
			"action":      log.Action,
			"target_type": log.TargetType,
			"target_id":   log.TargetID,
			"details":     detailsParam,
			"ip_address":  log.IPAddress,
			"user_agent":  log.UserAgent,
		},
		&log.ID, &log.CreatedAt,
	)
}

func (r *AuditLogRepo) List(params model.AuditLogListParams) (*model.PaginatedAuditLogs, error) {
	baseWhere := ` WHERE 1=1`
	args := map[string]interface{}{}

	if params.ActorID != nil {
		baseWhere += ` AND actor_id = :actor_id`
		args["actor_id"] = *params.ActorID
	}
	if params.Action != nil {
		baseWhere += ` AND action = :action`
		args["action"] = *params.Action
	}
	if params.TargetType != nil {
		baseWhere += ` AND target_type = :target_type`
		args["target_type"] = *params.TargetType
	}
	if params.From != nil {
		baseWhere += ` AND created_at >= :from`
		args["from"] = *params.From
	}
	if params.To != nil {
		baseWhere += ` AND created_at <= :to`
		args["to"] = *params.To
	}

	var total int
	countQuery := `SELECT COUNT(*) FROM audit_logs` + baseWhere
	if err := namedQueryRow(r.db, countQuery, args, &total); err != nil {
		return nil, err
	}

	if params.Limit <= 0 {
		params.Limit = 50
	}
	if params.Page <= 0 {
		params.Page = 1
	}
	offset := (params.Page - 1) * params.Limit
	args["limit"] = params.Limit
	args["offset"] = offset

	selectQuery := `SELECT id, actor_id, action, target_type, target_id, details, ip_address, user_agent, created_at
		FROM audit_logs` + baseWhere + ` ORDER BY created_at DESC LIMIT :limit OFFSET :offset`
	rows, err := namedQueryx(r.db, selectQuery, args)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]model.AuditLog, 0)
	for rows.Next() {
		var row auditLogRow
		if err := rows.StructScan(&row); err != nil {
			return nil, err
		}
		logs = append(logs, row.toModel())
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	return &model.PaginatedAuditLogs{
		Logs:       logs,
		TotalCount: total,
		Page:       params.Page,
		Limit:      params.Limit,
	}, nil
}

func (r *AuditLogRepo) DeleteOlderThan(before time.Time) error {
	_, err := namedExec(r.db, `DELETE FROM audit_logs WHERE created_at < :before`, map[string]interface{}{"before": before})
	return err
}
