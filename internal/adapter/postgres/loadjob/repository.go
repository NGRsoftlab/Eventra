package loadjob

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
)

const (
	jobColumns = `id, name, config, enabled, state, runtime_job_id, executor_host_id, executor_mode, executor_host_ids, folder_id, created_at, updated_at, started_at, stopped_at`
	runColumns = `id, load_job_id, runtime_job_id, planned_rate, generated, sent, dropped, errors, last_error, verdict, executor_hosts, started_at, stopped_at, created_at`
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) List(ctx context.Context) ([]domainloadjob.Job, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+jobColumns+`
FROM load_jobs
ORDER BY updated_at DESC, name
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainloadjob.Job{}
	for rows.Next() {
		item, err := scanJob(rows)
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

func (r *Repository) ByID(ctx context.Context, id int64) (domainloadjob.Job, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Job{}, err
	}
	return scanJob(r.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM load_jobs WHERE id = $1`, id))
}

func (r *Repository) Insert(ctx context.Context, job domainloadjob.Job) (domainloadjob.Job, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Job{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO load_jobs (name, config, enabled, state, runtime_job_id, executor_host_id, executor_mode, executor_host_ids, folder_id)
VALUES ($1, $2::jsonb, $3, $4, $5, $6, $7, $8, $9)
RETURNING `+jobColumns, job.Name, config(job), job.Enabled, state(job), nullString(job.RuntimeJobID),
		nullInt64(job.ExecutorHostID), executorMode(job), executorHostIDs(job), nullInt64(job.FolderID))
	return scanJob(row)
}

func (r *Repository) Update(ctx context.Context, id int64, job domainloadjob.Job) (domainloadjob.Job, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Job{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE load_jobs
SET name = $2,
    config = $3::jsonb,
    enabled = $4,
    state = $5,
    runtime_job_id = $6,
    executor_host_id = $7,
    executor_mode = $8,
    executor_host_ids = $9
WHERE id = $1
RETURNING `+jobColumns, id, job.Name, config(job), job.Enabled, state(job), nullString(job.RuntimeJobID),
		nullInt64(job.ExecutorHostID), executorMode(job), executorHostIDs(job))
	return scanJob(row)
}

func (r *Repository) SetState(ctx context.Context, id int64, jobState string, runtimeJobID string, at time.Time) (domainloadjob.Job, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Job{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE load_jobs
SET state = $2,
    runtime_job_id = $3,
    started_at = CASE WHEN $2 = 'running' THEN $4 ELSE started_at END,
    stopped_at = CASE WHEN $2 = 'stopped' THEN $4 ELSE stopped_at END
WHERE id = $1
RETURNING `+jobColumns, id, jobState, nullString(runtimeJobID), at)
	return scanJob(row)
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM load_jobs WHERE id = $1`, id)
	if err != nil {
		return domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Internal(err)
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) Folders(ctx context.Context) ([]domainloadjob.Folder, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, created_at, updated_at
FROM load_job_folders
ORDER BY lower(name), id
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := []domainloadjob.Folder{}
	for rows.Next() {
		item, err := scanFolder(rows)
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

func (r *Repository) InsertFolder(ctx context.Context, folder domainloadjob.Folder) (domainloadjob.Folder, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Folder{}, err
	}
	return scanFolder(r.db.QueryRowContext(ctx, `
INSERT INTO load_job_folders (name)
VALUES ($1)
RETURNING id, name, created_at, updated_at
`, folder.Name))
}

func (r *Repository) RenameFolder(ctx context.Context, id int64, name string) (domainloadjob.Folder, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Folder{}, err
	}
	return scanFolder(r.db.QueryRowContext(ctx, `
UPDATE load_job_folders
SET name = $2
WHERE id = $1
RETURNING id, name, created_at, updated_at
`, id, name))
}

func (r *Repository) DeleteFolder(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM load_job_folders WHERE id = $1`, id)
	if err != nil {
		return domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.Internal(err)
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) MoveJobs(ctx context.Context, folderID int64, jobIDs []int64) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `
UPDATE load_jobs
SET folder_id = $1
WHERE id = ANY($2) AND folder_id IS DISTINCT FROM $1
`, nullInt64(folderID), pq.Int64Array(jobIDs))
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23503" {
			return 0, domain.ErrNotFound
		}
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func (r *Repository) InsertRun(ctx context.Context, run domainloadjob.Run) (domainloadjob.Run, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Run{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainloadjob.Run{}, domain.Internal(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	row := tx.QueryRowContext(ctx, `
INSERT INTO load_job_runs
    (load_job_id, runtime_job_id, planned_rate, generated, sent, dropped, errors, last_error, verdict, executor_hosts, started_at, stopped_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb, $10, $11, $12)
RETURNING `+runColumns,
		run.LoadJobID, run.RuntimeJobID, run.PlannedRate, run.Generated, run.Sent, run.Dropped,
		run.Errors, run.LastError, nullableJSON(run.Verdict), pq.StringArray(append([]string{}, run.Hosts...)),
		run.StartedAt, run.StoppedAt)
	stored, err := scanRun(row)
	if err != nil {
		return domainloadjob.Run{}, err
	}

	for _, item := range run.ErrorBreakdown {
		if item.Count == 0 {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO load_job_run_errors
    (run_id, source_name, source_type, error_type, count, first_seen, last_seen, max_payload_bytes)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
`, stored.ID, item.SourceName, item.SourceType, item.ErrorType, item.Count,
			nullableTime(item.FirstSeen), nullableTime(item.LastSeen), item.MaxPayloadBytes); err != nil {
			return domainloadjob.Run{}, domain.Internal(err)
		}
	}

	if err := tx.Commit(); err != nil {
		return domainloadjob.Run{}, domain.Internal(err)
	}
	committed = true
	return stored, nil
}

func (r *Repository) ListRuns(ctx context.Context, jobID int64, limit int) ([]domainloadjob.Run, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = domainloadjob.DefaultRunLimit
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+runColumns+`
FROM load_job_runs
WHERE load_job_id = $1
ORDER BY started_at DESC, id DESC
LIMIT $2
`, jobID, limit)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := []domainloadjob.Run{}
	for rows.Next() {
		item, err := scanRun(rows)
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

func (r *Repository) LatestRun(ctx context.Context, jobID int64) (domainloadjob.Run, error) {
	if err := r.ready(); err != nil {
		return domainloadjob.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+runColumns+`
FROM load_job_runs
WHERE load_job_id = $1
ORDER BY started_at DESC, id DESC
LIMIT 1
`, jobID)
	return scanRun(row)
}

func (r *Repository) ListRunErrors(ctx context.Context, runID int64) ([]domainloadjob.RunError, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, run_id, source_name, source_type, error_type, count, first_seen, last_seen, max_payload_bytes, created_at
FROM load_job_run_errors
WHERE run_id = $1
ORDER BY count DESC, source_name, error_type
`, runID)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := []domainloadjob.RunError{}
	for rows.Next() {
		var item domainloadjob.RunError
		var firstSeen, lastSeen sql.NullTime
		if err := rows.Scan(&item.ID, &item.RunID, &item.SourceName, &item.SourceType, &item.ErrorType,
			&item.Count, &firstSeen, &lastSeen, &item.MaxPayloadBytes, &item.CreatedAt); err != nil {
			return nil, domain.Internal(err)
		}
		if firstSeen.Valid {
			item.FirstSeen = firstSeen.Time
		}
		if lastSeen.Valid {
			item.LastSeen = lastSeen.Time
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) AggregateErrors(ctx context.Context, jobID int64, since time.Time) ([]domainloadjob.ErrorStat, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT e.source_name, e.source_type, e.error_type,
       SUM(e.count) AS total,
       COUNT(DISTINCT e.run_id) AS runs,
       MIN(e.first_seen) AS first_seen,
       MAX(e.last_seen) AS last_seen
FROM load_job_run_errors e
JOIN load_job_runs r ON r.id = e.run_id
WHERE r.load_job_id = $1 AND ($2::timestamptz IS NULL OR r.started_at >= $2)
GROUP BY e.source_name, e.source_type, e.error_type
ORDER BY total DESC, e.source_name, e.error_type
`, jobID, nullableTime(since))
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := []domainloadjob.ErrorStat{}
	for rows.Next() {
		var item domainloadjob.ErrorStat
		var firstSeen, lastSeen sql.NullTime
		if err := rows.Scan(&item.SourceName, &item.SourceType, &item.ErrorType, &item.Count,
			&item.Runs, &firstSeen, &lastSeen); err != nil {
			return nil, domain.Internal(err)
		}
		if firstSeen.Valid {
			item.FirstSeen = firstSeen.Time
		}
		if lastSeen.Valid {
			item.LastSeen = lastSeen.Time
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	return r.deleteOlderThan(ctx, `DELETE FROM load_job_runs WHERE created_at < $1`, before)
}

func (r *Repository) DeleteRunErrorsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	return r.deleteOlderThan(ctx, `DELETE FROM load_job_run_errors WHERE created_at < $1`, before.UTC())
}

func (r *Repository) deleteOlderThan(ctx context.Context, query string, before time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, query, before)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}

type scanner interface {
	Scan(dest ...any) error
}

func scanJob(source scanner) (domainloadjob.Job, error) {
	var item domainloadjob.Job
	var raw []byte
	var runtimeJobID sql.NullString
	var executorHostID sql.NullInt64
	var startedAt, stoppedAt sql.NullTime
	var hostIDs pq.Int64Array
	var folderID sql.NullInt64
	err := source.Scan(&item.ID, &item.Name, &raw, &item.Enabled, &item.State, &runtimeJobID,
		&executorHostID, &item.ExecutorMode, &hostIDs, &folderID, &item.CreatedAt, &item.UpdatedAt, &startedAt, &stoppedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainloadjob.Job{}, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domainloadjob.Job{}, domain.ErrAlreadyExists
		}
		return domainloadjob.Job{}, domain.Internal(err)
	}
	item.Config = append(item.Config[:0], raw...)
	item.RuntimeJobID = runtimeJobID.String
	item.ExecutorHostID = executorHostID.Int64
	item.FolderID = folderID.Int64
	if len(hostIDs) > 0 {
		item.ExecutorHostIDs = []int64(hostIDs)
	}
	if startedAt.Valid {
		value := startedAt.Time
		item.StartedAt = &value
	}
	if stoppedAt.Valid {
		value := stoppedAt.Time
		item.StoppedAt = &value
	}
	return item, nil
}

func scanFolder(source scanner) (domainloadjob.Folder, error) {
	var item domainloadjob.Folder
	err := source.Scan(&item.ID, &item.Name, &item.CreatedAt, &item.UpdatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainloadjob.Folder{}, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domainloadjob.Folder{}, domain.ErrAlreadyExists
		}
		return domainloadjob.Folder{}, domain.Internal(err)
	}
	return item, nil
}

func scanRun(source scanner) (domainloadjob.Run, error) {
	var item domainloadjob.Run
	var lastError sql.NullString
	var verdict []byte
	var hosts pq.StringArray
	err := source.Scan(&item.ID, &item.LoadJobID, &item.RuntimeJobID, &item.PlannedRate, &item.Generated,
		&item.Sent, &item.Dropped, &item.Errors, &lastError, &verdict, &hosts, &item.StartedAt, &item.StoppedAt, &item.CreatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainloadjob.Run{}, domain.ErrNotFound
	case err != nil:
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return domainloadjob.Run{}, domain.ErrAlreadyExists
		}
		return domainloadjob.Run{}, domain.Internal(err)
	}
	if lastError.Valid {
		item.LastError = lastError.String
	}
	if len(verdict) > 0 {
		item.Verdict = json.RawMessage(verdict)
	}
	if len(hosts) > 0 {
		item.Hosts = []string(hosts)
	}
	return item, nil
}

func config(job domainloadjob.Job) string {
	if len(job.Config) == 0 {
		return `{}`
	}
	return string(job.Config)
}

func state(job domainloadjob.Job) string {
	if job.State == "" {
		return domainloadjob.StateStopped
	}
	return job.State
}

func executorMode(job domainloadjob.Job) string {
	if mode, err := domainloadjob.NormalizeExecutorMode(job.ExecutorMode); err == nil {
		return mode
	}
	return domainloadjob.ExecutorModeSingle
}

func executorHostIDs(job domainloadjob.Job) pq.Int64Array {
	if job.ExecutorMode != domainloadjob.ExecutorModeSet {
		return pq.Int64Array{}
	}
	return pq.Int64Array(append([]int64{}, job.ExecutorHostIDs...))
}

func nullInt64(value int64) any {
	if value <= 0 {
		return nil
	}
	return value
}

func nullString(value string) sql.NullString {
	if value == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: value, Valid: true}
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value
}

func nullableJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return string(raw)
}

func (r *Repository) AllSlices(ctx context.Context) ([]domainloadjob.Slice, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT load_job_id, slot, runtime_id, executor_host_id, planned_rate, epoch, state, max_events, updated_at
FROM load_job_slices
ORDER BY load_job_id, slot
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := []domainloadjob.Slice{}
	for rows.Next() {
		var item domainloadjob.Slice
		if err := rows.Scan(&item.JobID, &item.Slot, &item.RuntimeID, &item.HostID, &item.Rate,
			&item.Epoch, &item.State, &item.MaxEvents, &item.UpdatedAt); err != nil {
			return nil, domain.Internal(err)
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) SaveSlices(ctx context.Context, jobID int64, slices []domainloadjob.Slice,
	events []domainloadjob.PlacementEvent, segments []domainloadjob.Segment) error {
	if err := r.ready(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Internal(err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	if _, err := tx.ExecContext(ctx, `DELETE FROM load_job_slices WHERE load_job_id = $1`, jobID); err != nil {
		return domain.Internal(err)
	}
	for _, slice := range slices {
		updatedAt := slice.UpdatedAt
		if updatedAt.IsZero() {
			updatedAt = time.Now().UTC()
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO load_job_slices (load_job_id, slot, runtime_id, executor_host_id, planned_rate, epoch, state, max_events, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
`, jobID, slice.Slot, slice.RuntimeID, slice.HostID, slice.Rate, slice.Epoch, slice.State, int64(slice.MaxEvents), updatedAt); err != nil {
			return mapWriteError(err)
		}
	}
	for _, event := range events {
		at := event.At
		if at.IsZero() {
			at = time.Now().UTC()
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO load_job_placement_events (load_job_id, runtime_job_id, at, kind, slot, from_host_id, to_host_id, rate, reason)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
`, jobID, event.RuntimeJobID, at, event.Kind, nullableInt(event.Slot), nullableHost(event.FromHostID),
			nullableHost(event.ToHostID), event.Rate, event.Reason); err != nil {
			return mapWriteError(err)
		}
	}
	for _, segment := range segments {
		if _, err := tx.ExecContext(ctx, `
INSERT INTO load_job_slice_segments (load_job_id, runtime_job_id, slot, epoch, executor_host_id, executor_host_name,
    planned_rate, generated, sent, dropped, errors, stop_reason, started_at, stopped_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
`, jobID, segment.RuntimeJobID, segment.Slot, segment.Epoch, segment.HostID, segment.HostName, segment.PlannedRate,
			segment.Generated, segment.Sent, segment.Dropped, segment.Errors, segment.StopReason,
			segment.StartedAt, segment.StoppedAt); err != nil {
			return mapWriteError(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.Internal(err)
	}
	committed = true
	return nil
}

func (r *Repository) SegmentTotals(ctx context.Context, runtimeJobIDs []string) (map[string]domainloadjob.SegmentTotals, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	result := map[string]domainloadjob.SegmentTotals{}
	if len(runtimeJobIDs) == 0 {
		return result, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT runtime_job_id, SUM(generated), SUM(sent), SUM(dropped), SUM(errors),
       ARRAY_REMOVE(ARRAY_AGG(DISTINCT executor_host_name), '')
FROM load_job_slice_segments
WHERE runtime_job_id = ANY($1)
GROUP BY runtime_job_id
`, pq.StringArray(runtimeJobIDs))
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var totals domainloadjob.SegmentTotals
		var hosts pq.StringArray
		if err := rows.Scan(&id, &totals.Generated, &totals.Sent, &totals.Dropped, &totals.Errors, &hosts); err != nil {
			return nil, domain.Internal(err)
		}
		totals.Hosts = []string(hosts)
		result[id] = totals
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) DeleteSegmentsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	return r.deleteOlderThan(ctx, `DELETE FROM load_job_slice_segments WHERE created_at < $1`, before.UTC())
}

func (r *Repository) PlacementEvents(ctx context.Context, jobID int64, limit int) ([]domainloadjob.PlacementEvent, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = domainloadjob.DefaultRunLimit
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, load_job_id, runtime_job_id, at, kind, slot, from_host_id, to_host_id, rate, reason
FROM load_job_placement_events
WHERE $1 = 0 OR load_job_id = $1
ORDER BY at DESC, id DESC
LIMIT $2
`, jobID, limit)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := []domainloadjob.PlacementEvent{}
	for rows.Next() {
		var item domainloadjob.PlacementEvent
		var slot sql.NullInt32
		var from, to sql.NullInt64
		if err := rows.Scan(&item.ID, &item.JobID, &item.RuntimeJobID, &item.At, &item.Kind, &slot, &from, &to,
			&item.Rate, &item.Reason); err != nil {
			return nil, domain.Internal(err)
		}
		if slot.Valid {
			value := int(slot.Int32)
			item.Slot = &value
		}
		if from.Valid {
			value := from.Int64
			item.FromHostID = &value
		}
		if to.Valid {
			value := to.Int64
			item.ToHostID = &value
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) DeletePlacementEventsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	return r.deleteOlderThan(ctx, `DELETE FROM load_job_placement_events WHERE at < $1`, before.UTC())
}

func mapWriteError(err error) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch pqErr.Code {
		case "23503":
			return domain.ErrNotFound
		case "23505":
			return domain.ErrAlreadyExists
		}
	}
	return domain.Internal(err)
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func nullableHost(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func (r *Repository) DrainedNodes(ctx context.Context) (map[int64]time.Time, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT host_id, drained_at FROM load_node_drains`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	result := map[int64]time.Time{}
	for rows.Next() {
		var hostID int64
		var at time.Time
		if err := rows.Scan(&hostID, &at); err != nil {
			return nil, domain.Internal(err)
		}
		result[hostID] = at
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) SetNodeDrained(ctx context.Context, hostID int64, drained bool, by string) error {
	if err := r.ready(); err != nil {
		return err
	}
	var err error
	if drained {
		_, err = r.db.ExecContext(ctx, `
INSERT INTO load_node_drains (host_id, drained_by) VALUES ($1, $2)
ON CONFLICT (host_id) DO NOTHING`, hostID, by)
	} else {
		_, err = r.db.ExecContext(ctx, `DELETE FROM load_node_drains WHERE host_id = $1`, hostID)
	}
	if err != nil {
		return domain.Internal(err)
	}
	return nil
}
