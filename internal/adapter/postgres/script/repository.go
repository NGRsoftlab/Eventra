package script

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainscript "epsgen/internal/domain/script"
)

const (
	scriptColumns = `id, name, description, python_version, cpu_cores, mem_mb,
	       timeout_minutes, entrypoint, requirements, environment, arguments, COALESCE(runner_host_id, 0), created_at, updated_at`
	runColumns = `id, script_id, script_name, COALESCE(runner_host_id, 0), runner_host_name, status, exit_code, error, log_tail,
       started_at, finished_at, created_at, updated_at`
)

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) List(ctx context.Context) ([]domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+scriptColumns+` FROM scripts ORDER BY name`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainscript.Script{}
	for rows.Next() {
		item, err := scanScript(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	listings, err := r.listFileInfos(ctx)
	if err != nil {
		return nil, err
	}
	for index := range result {
		result[index].Listing = listings[result[index].ID]
		if result[index].Listing == nil {
			result[index].Listing = []domainscript.FileInfo{}
		}
	}
	return result, nil
}

func (r *Repository) listFileInfos(ctx context.Context) (map[int64][]domainscript.FileInfo, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT script_id, name, octet_length(content),
       CASE WHEN octet_length(content) <= $1 THEN content END
FROM script_files
ORDER BY script_id, name
`, domainscript.MaxEditBytes)
	if err != nil {
		return nil, mapError(err)
	}
	defer func() { _ = rows.Close() }()
	result := map[int64][]domainscript.FileInfo{}
	for rows.Next() {
		var scriptID, size int64
		var file domainscript.File
		if err := rows.Scan(&scriptID, &file.Name, &size, &file.Content); err != nil {
			return nil, mapError(err)
		}
		info := file.Info()
		info.Size = size
		info.Editable = info.Editable && size <= domainscript.MaxEditBytes
		result[scriptID] = append(result[scriptID], info)
	}
	if err := rows.Err(); err != nil {
		return nil, mapError(err)
	}
	return result, nil
}

func (r *Repository) ByID(ctx context.Context, id int64) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	return r.byID(ctx, r.db, id)
}

func (r *Repository) Insert(ctx context.Context, item domainscript.Script) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	environment, err := json.Marshal(item.Environment)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	row := tx.QueryRowContext(ctx, `
INSERT INTO scripts (name, description, python_version, cpu_cores, mem_mb,
	                 timeout_minutes, entrypoint, requirements, environment, arguments, runner_host_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING `+scriptColumns,
		item.Name, item.Description, item.PythonVersion, item.CPUCores, item.MemMB,
		item.TimeoutMinutes, item.Entrypoint, item.Requirements, environment, item.Arguments, nullHostID(item.RunnerHostID))
	created, err := scanScript(row)
	if err != nil {
		return domainscript.Script{}, err
	}
	if err := putFiles(ctx, tx, created.ID, item.Files); err != nil {
		return domainscript.Script{}, err
	}
	if err := tx.Commit(); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	created.Files = cloneFiles(item.Files)
	return created, nil
}

func (r *Repository) Update(ctx context.Context, id int64, item domainscript.Script) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	environment, err := json.Marshal(item.Environment)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE scripts
SET name = $2,
    description = $3,
    python_version = $4,
    cpu_cores = $5,
    mem_mb = $6,
    timeout_minutes = $7,
    entrypoint = $8,
    requirements = $9,
    environment = $10,
    arguments = $11,
    runner_host_id = $12
WHERE id = $1
RETURNING `+scriptColumns,
		id, item.Name, item.Description, item.PythonVersion, item.CPUCores, item.MemMB,
		item.TimeoutMinutes, item.Entrypoint, item.Requirements, environment, item.Arguments, nullHostID(item.RunnerHostID))
	updated, err := scanScript(row)
	if err != nil {
		return domainscript.Script{}, err
	}
	updated.Files, err = r.listFiles(ctx, r.db, id)
	return updated, err
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM scripts WHERE id = $1`, id)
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

func (r *Repository) File(ctx context.Context, scriptID int64, name string) (domainscript.File, error) {
	if err := r.ready(); err != nil {
		return domainscript.File{}, err
	}
	var file domainscript.File
	err := r.db.QueryRowContext(ctx, `
SELECT name, content
FROM script_files
WHERE script_id = $1 AND name = $2
`, scriptID, name).Scan(&file.Name, &file.Content)
	if err != nil {
		return domainscript.File{}, mapError(err)
	}
	return file, nil
}

func (r *Repository) PutFiles(ctx context.Context, scriptID int64, files []domainscript.File, entrypoint string) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := putFiles(ctx, tx, scriptID, files); err != nil {
		return domainscript.Script{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE scripts SET entrypoint = $2, updated_at = now() WHERE id = $1`, scriptID, entrypoint); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	item, err := r.byID(ctx, tx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	if err := tx.Commit(); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	return item, nil
}

func (r *Repository) DeleteFile(ctx context.Context, scriptID int64, name string) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `DELETE FROM script_files WHERE script_id = $1 AND name = $2`, scriptID, name)
	if err != nil {
		return domainscript.Script{}, mapError(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	if affected == 0 {
		return domainscript.Script{}, domain.ErrNotFound
	}
	if err := touchAfterDelete(ctx, tx, scriptID); err != nil {
		return domainscript.Script{}, err
	}
	item, err := r.byID(ctx, tx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	if err := tx.Commit(); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	return item, nil
}

func (r *Repository) RenameFile(ctx context.Context, scriptID int64, oldName, newName string, updateEntrypoint bool) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
UPDATE script_files SET name = $3 WHERE script_id = $1 AND name = $2
`, scriptID, oldName, newName)
	if err != nil {
		return domainscript.Script{}, mapError(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	if affected == 0 {
		return domainscript.Script{}, domain.ErrNotFound
	}
	if updateEntrypoint {
		if _, err := tx.ExecContext(ctx, `UPDATE scripts SET entrypoint = $2 WHERE id = $1`, scriptID, newName); err != nil {
			return domainscript.Script{}, mapError(err)
		}
	} else if _, err := tx.ExecContext(ctx, `UPDATE scripts SET updated_at = now() WHERE id = $1`, scriptID); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	item, err := r.byID(ctx, tx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	if err := tx.Commit(); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	return item, nil
}

func (r *Repository) DeleteDirectory(ctx context.Context, scriptID int64, directory string) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
DELETE FROM script_files
WHERE script_id = $1 AND left(name, length($2) + 1) = $2 || '/'
`, scriptID, directory)
	if err != nil {
		return domainscript.Script{}, mapError(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	if affected == 0 {
		return domainscript.Script{}, domain.ErrNotFound
	}
	if err := touchAfterDelete(ctx, tx, scriptID); err != nil {
		return domainscript.Script{}, err
	}
	item, err := r.byID(ctx, tx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	if err := tx.Commit(); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	return item, nil
}

func (r *Repository) RenameDirectory(ctx context.Context, scriptID int64, oldPath, newPath string) (domainscript.Script, error) {
	if err := r.ready(); err != nil {
		return domainscript.Script{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()
	temporary := fmt.Sprintf(".epsgen-move-%d-%d/", scriptID, time.Now().UnixNano())
	rows, err := tx.QueryContext(ctx, `
SELECT name FROM script_files
WHERE script_id = $1 AND left(name, length($2) + 1) = $2 || '/'
ORDER BY name
`, scriptID, oldPath)
	if err != nil {
		return domainscript.Script{}, mapError(err)
	}
	names := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return domainscript.Script{}, mapError(err)
		}
		names = append(names, name)
	}
	if err := rows.Close(); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	if len(names) == 0 {
		return domainscript.Script{}, domain.ErrNotFound
	}
	for index, name := range names {
		if _, err := tx.ExecContext(ctx, `UPDATE script_files SET name = $3 WHERE script_id = $1 AND name = $2`, scriptID, name, temporary+strconv.Itoa(index)); err != nil {
			return domainscript.Script{}, mapError(err)
		}
	}
	for index, name := range names {
		next := newPath + strings.TrimPrefix(name, oldPath)
		if _, err := tx.ExecContext(ctx, `UPDATE script_files SET name = $3 WHERE script_id = $1 AND name = $2`, scriptID, temporary+strconv.Itoa(index), next); err != nil {
			return domainscript.Script{}, mapError(err)
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE scripts
SET entrypoint = CASE
        WHEN left(entrypoint, length($2) + 1) = $2 || '/'
        THEN $3 || substring(entrypoint FROM length($2) + 1)
        ELSE entrypoint
    END,
    updated_at = now()
WHERE id = $1
`, scriptID, oldPath, newPath); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	item, err := r.byID(ctx, tx, scriptID)
	if err != nil {
		return domainscript.Script{}, err
	}
	if err := tx.Commit(); err != nil {
		return domainscript.Script{}, mapError(err)
	}
	return item, nil
}

func (r *Repository) ListRuns(ctx context.Context, scriptID int64, limit int) ([]domainscript.Run, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = domainscript.DefaultRunLimit
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+runColumns+`
FROM script_runs
WHERE script_id = $1
ORDER BY created_at DESC
LIMIT $2
`, scriptID, limit)
	if err != nil {
		return nil, domain.Internal(err)
	}
	return collectRuns(rows)
}

func (r *Repository) ListActiveRuns(ctx context.Context, scriptID int64) ([]domainscript.Run, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+runColumns+`
FROM script_runs
WHERE script_id = $1 AND status IN ('queued', 'preparing', 'running')
ORDER BY created_at DESC
`, scriptID)
	if err != nil {
		return nil, domain.Internal(err)
	}
	return collectRuns(rows)
}

func (r *Repository) ListAllActiveRuns(ctx context.Context) ([]domainscript.Run, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+runColumns+`
FROM script_runs
WHERE status IN ('queued', 'preparing', 'running')
ORDER BY created_at DESC
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	return collectRuns(rows)
}

func (r *Repository) GetRun(ctx context.Context, id string) (domainscript.Run, error) {
	if err := r.ready(); err != nil {
		return domainscript.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+runColumns+` FROM script_runs WHERE id = $1`, id)
	return scanRun(row)
}

func (r *Repository) InsertRun(ctx context.Context, run domainscript.Run) (domainscript.Run, error) {
	if err := r.ready(); err != nil {
		return domainscript.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO script_runs (id, script_id, script_name, runner_host_id, runner_host_name, status, exit_code,
                          error, log_tail, started_at, finished_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING `+runColumns,
		run.ID, run.ScriptID, run.ScriptName, nullHostID(run.RunnerHostID), run.RunnerHostName, run.Status, nullExitCode(run.ExitCode),
		run.Error, run.LogTail, nullTime(run.StartedAt), nullTime(run.FinishedAt))
	return scanRun(row)
}

func (r *Repository) UpdateRun(ctx context.Context, run domainscript.Run) (domainscript.Run, error) {
	if err := r.ready(); err != nil {
		return domainscript.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE script_runs
SET status = $2,
    exit_code = $3,
    error = $4,
    log_tail = $5,
    started_at = $6,
    finished_at = $7
WHERE id = $1
RETURNING `+runColumns,
		run.ID, run.Status, nullExitCode(run.ExitCode), run.Error, run.LogTail,
		nullTime(run.StartedAt), nullTime(run.FinishedAt))
	return scanRun(row)
}

func (r *Repository) MarkActiveRunsFailed(ctx context.Context, message string, finishedAt time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `
UPDATE script_runs
SET status = 'failed',
    error = CASE WHEN error = '' THEN $1 ELSE error END,
    finished_at = COALESCE(finished_at, $2)
WHERE status IN ('queued', 'preparing', 'running')
`, message, finishedAt)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func (r *Repository) DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM script_runs WHERE created_at < $1`, before)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func touchAfterDelete(ctx context.Context, tx *sql.Tx, scriptID int64) error {
	_, err := tx.ExecContext(ctx, `
UPDATE scripts
SET updated_at = now(),
    entrypoint = CASE WHEN EXISTS (SELECT 1 FROM script_files WHERE script_id = $1) THEN entrypoint ELSE '' END
WHERE id = $1
`, scriptID)
	if err != nil {
		return mapError(err)
	}
	return nil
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

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type fileWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (r *Repository) byID(ctx context.Context, source queryer, id int64) (domainscript.Script, error) {
	item, err := scanScript(source.QueryRowContext(ctx, `SELECT `+scriptColumns+` FROM scripts WHERE id = $1`, id))
	if err != nil {
		return domainscript.Script{}, err
	}
	item.Files, err = r.listFiles(ctx, source, id)
	return item, err
}

func (r *Repository) listFiles(ctx context.Context, source queryer, scriptID int64) ([]domainscript.File, error) {
	rows, err := source.QueryContext(ctx, `
SELECT name, content
FROM script_files
WHERE script_id = $1
ORDER BY name
`, scriptID)
	if err != nil {
		return nil, mapError(err)
	}
	defer func() { _ = rows.Close() }()
	files := []domainscript.File{}
	for rows.Next() {
		var file domainscript.File
		if err := rows.Scan(&file.Name, &file.Content); err != nil {
			return nil, mapError(err)
		}
		files = append(files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, mapError(err)
	}
	return files, nil
}

func putFiles(ctx context.Context, target fileWriter, scriptID int64, files []domainscript.File) error {
	for _, file := range files {
		if _, err := target.ExecContext(ctx, `
INSERT INTO script_files (script_id, name, content)
VALUES ($1, $2, $3)
ON CONFLICT (script_id, name) DO UPDATE SET content = EXCLUDED.content
`, scriptID, file.Name, file.Content); err != nil {
			return mapError(err)
		}
	}
	return nil
}

func cloneFiles(files []domainscript.File) []domainscript.File {
	result := make([]domainscript.File, 0, len(files))
	for _, file := range files {
		result = append(result, domainscript.File{Name: file.Name, Content: append([]byte{}, file.Content...)})
	}
	return result
}

func collectRuns(rows *sql.Rows) ([]domainscript.Run, error) {
	defer func() { _ = rows.Close() }()
	result := []domainscript.Run{}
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

func scanScript(source scanner) (domainscript.Script, error) {
	var item domainscript.Script
	var environment []byte
	err := source.Scan(&item.ID, &item.Name, &item.Description, &item.PythonVersion, &item.CPUCores,
		&item.MemMB, &item.TimeoutMinutes, &item.Entrypoint, &item.Requirements, &environment, &item.Arguments, &item.RunnerHostID,
		&item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return domainscript.Script{}, mapError(err)
	}
	if err := json.Unmarshal(environment, &item.Environment); err != nil {
		return domainscript.Script{}, domain.Internal(err)
	}
	item.Files = []domainscript.File{}
	return item, nil
}

func scanRun(source scanner) (domainscript.Run, error) {
	var item domainscript.Run
	var exitCode sql.NullInt64
	var startedAt, finishedAt sql.NullTime
	err := source.Scan(&item.ID, &item.ScriptID, &item.ScriptName, &item.RunnerHostID, &item.RunnerHostName, &item.Status, &exitCode,
		&item.Error, &item.LogTail, &startedAt, &finishedAt, &item.CreatedAt, &item.UpdatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainscript.Run{}, domain.ErrNotFound
	case err != nil:
		return domainscript.Run{}, domain.Internal(err)
	}
	if exitCode.Valid {
		value := int(exitCode.Int64)
		item.ExitCode = &value
	}
	if startedAt.Valid {
		value := startedAt.Time
		item.StartedAt = &value
	}
	if finishedAt.Valid {
		value := finishedAt.Time
		item.FinishedAt = &value
	}
	return item, nil
}

func mapError(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrNotFound
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch pqErr.Code {
		case "23505":
			return domain.ErrAlreadyExists
		case "23503":
			return domain.ErrNotFound
		}
	}
	return domain.Internal(err)
}

func nullExitCode(value *int) sql.NullInt64 {
	if value == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(*value), Valid: true}
}

func nullTime(value *time.Time) sql.NullTime {
	if value == nil || value.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *value, Valid: true}
}

func nullHostID(value int64) any {
	if value <= 0 {
		return nil
	}
	return value
}
