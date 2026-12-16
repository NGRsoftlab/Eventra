package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"epsgen/internal/domain"
	domainaudit "epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
)

type Repository struct {
	db *sql.DB
}

func New(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) Record(ctx context.Context, event domainaudit.Event) {
	r.record(ctx, event)
}

func (r *Repository) RecordFailure(ctx context.Context, event domainaudit.Event, err error) {
	if err == nil {
		return
	}
	details := map[string]any{"error": err.Error()}
	for key, value := range event.Details {
		details[key] = value
	}
	event.Action += ".failed"
	event.Details = details
	r.record(ctx, event)
}

func (r *Repository) List(ctx context.Context, filter domainaudit.Filter) ([]domainaudit.Record, error) {
	if r == nil || r.db == nil {
		return nil, domain.ErrUnavailable
	}
	filter = filter.Normalized()
	conditions, args := filterConditions(filter, true)
	query := `
SELECT id, actor_user_id, actor_username, action, entity_type, entity_id, entity_name, remote_addr, user_agent, details, created_at
FROM audit_events`
	if len(conditions) > 0 {
		query += "\nWHERE " + strings.Join(conditions, " AND ")
	}
	args = append(args, filter.Limit)
	query += fmt.Sprintf("\nORDER BY id DESC\nLIMIT $%d", len(args))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainaudit.Record{}
	for rows.Next() {
		item, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) Summary(ctx context.Context, filter domainaudit.Filter) (domainaudit.Summary, error) {
	if r == nil || r.db == nil {
		return domainaudit.Summary{}, domain.ErrUnavailable
	}
	conditions, args := filterConditions(filter, false)
	query := `
SELECT count(*),
       count(*) FILTER (WHERE created_at >= now() - interval '24 hours'),
       count(*) FILTER (WHERE action LIKE '%.failed'),
       count(DISTINCT actor_username) FILTER (WHERE actor_username <> '')
FROM audit_events`
	if len(conditions) > 0 {
		query += "\nWHERE " + strings.Join(conditions, " AND ")
	}
	var summary domainaudit.Summary
	if err := r.db.QueryRowContext(ctx, query, args...).Scan(
		&summary.Total, &summary.Last24h, &summary.Failed, &summary.Actors,
	); err != nil {
		return domainaudit.Summary{}, domain.Internal(err)
	}
	return summary, nil
}

const searchDocument = "actor_username || ' ' || action || ' ' || entity_type || ' ' || entity_id || ' ' || entity_name || ' ' || remote_addr || ' ' || user_agent || ' ' || details::text"

func filterConditions(filter domainaudit.Filter, withCursor bool) ([]string, []any) {
	var (
		conditions []string
		args       []any
	)
	addCondition := func(clause string, value any) {
		args = append(args, value)
		conditions = append(conditions, fmt.Sprintf(clause, len(args)))
	}
	if withCursor && filter.BeforeID > 0 {
		addCondition("id < $%d", filter.BeforeID)
	}
	if filter.ActorUserID > 0 {
		addCondition("actor_user_id = $%d", filter.ActorUserID)
	}
	if strings.TrimSpace(filter.Action) != "" {
		addCondition("action = $%d", filter.Action)
	}
	if strings.TrimSpace(filter.EntityType) != "" {
		addCondition("entity_type = $%d", filter.EntityType)
	}
	if strings.TrimSpace(filter.EntityID) != "" {
		addCondition("entity_id = $%d", filter.EntityID)
	}
	if term := strings.TrimSpace(filter.Search); term != "" {
		addCondition("("+searchDocument+") ILIKE '%%' || $%d || '%%' ESCAPE '\\'", escapeLikePattern(term))
	}
	if filter.Since != nil && !filter.Since.IsZero() {
		addCondition("created_at >= $%d", *filter.Since)
	}
	if filter.Until != nil && !filter.Until.IsZero() {
		addCondition("created_at < $%d", *filter.Until)
	}
	return conditions, args
}

func escapeLikePattern(term string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(term)
}

func (r *Repository) DeleteOlderThan(ctx context.Context, before time.Time) (int64, error) {
	if r == nil || r.db == nil {
		return 0, domain.ErrUnavailable
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM audit_events WHERE created_at < $1`, before.UTC())
	if err != nil {
		return 0, domain.Internal(err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, nil
	}
	return deleted, nil
}

func (r *Repository) record(ctx context.Context, event domainaudit.Event) {
	var raw json.RawMessage
	if len(event.Details) > 0 {
		if encoded, err := json.Marshal(event.Details); err == nil {
			raw = encoded
		}
	}
	actor, _ := identity.ActorFrom(ctx)
	logEvent(event, actor, raw)
	if r == nil || r.db == nil {
		return
	}
	details := string(raw)
	if details == "" {
		details = `{}`
	}
	_, err := r.db.ExecContext(ctx, `
INSERT INTO audit_events (actor_user_id, actor_username, action, entity_type, entity_id, entity_name, remote_addr, user_agent, details)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)
`, nullInt64(actor.User.ID), actor.User.Username, event.Action, event.EntityType, event.EntityID,
		event.EntityName, actor.RemoteAddr, actor.UserAgent, details)
	if err != nil {
		log.Printf("api: record audit %q: %v", event.Action, err)
	}
}

func logEvent(event domainaudit.Event, actor identity.Actor, details json.RawMessage) {
	if len(details) == 0 {
		details = json.RawMessage("{}")
	}
	log.Printf("api: audit action=%s entity_type=%s entity_id=%s entity=%q actor=%q remote=%q details=%s",
		event.Action, event.EntityType, event.EntityID, event.EntityName,
		actor.User.Username, actor.RemoteAddr, details)
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRecord(source scanner) (domainaudit.Record, error) {
	var item domainaudit.Record
	var actorID sql.NullInt64
	var raw []byte
	if err := source.Scan(
		&item.ID,
		&actorID,
		&item.ActorUsername,
		&item.Action,
		&item.EntityType,
		&item.EntityID,
		&item.EntityName,
		&item.RemoteAddr,
		&item.UserAgent,
		&raw,
		&item.CreatedAt,
	); err != nil {
		return domainaudit.Record{}, domain.Internal(err)
	}
	if actorID.Valid {
		item.ActorUserID = actorID.Int64
	}
	item.Details = append(item.Details[:0], raw...)
	return item, nil
}

func nullInt64(value int64) sql.NullInt64 {
	if value == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: value, Valid: true}
}
