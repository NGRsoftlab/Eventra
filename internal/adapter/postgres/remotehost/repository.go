package remotehost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/sshclient"
)

const hostColumns = `id, name, host, ssh_port, username, secret_encrypted,
    state, binary_sha256, cert_serial, last_error, last_seen_at,
    script_runner_state, script_runner_binary_sha256, script_runner_cert_serial,
    script_runner_last_error, script_runner_last_seen_at, wire_interfaces,
    sort_order, COALESCE(created_by_user_id, 0), created_by_username, created_at, updated_at`

const runColumns = `id, COALESCE(host_id, 0), host_name, action, component, status, error, log_tail, steps,
    COALESCE(started_by_user_id, 0), started_by_username, started_at, finished_at, created_at, updated_at`

type Cipher interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

type Repository struct {
	db     *sql.DB
	cipher Cipher
}

func NewRepository(db *sql.DB, cipher Cipher) *Repository {
	return &Repository{db: db, cipher: cipher}
}

func (r *Repository) Ready() error {
	if r == nil || r.cipher == nil {
		return domainremotehost.ErrEncryptionUnavailable
	}
	if r.db == nil {
		return domainremotehost.ErrStorageUnavailable
	}
	return nil
}

func (r *Repository) List(ctx context.Context) ([]domainremotehost.Host, error) {
	if err := r.Ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+hostColumns+`
FROM executor_hosts
ORDER BY sort_order, id
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainremotehost.Host{}
	for rows.Next() {
		host, _, err := scanHost(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, host)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) ByID(ctx context.Context, id int64) (domainremotehost.Host, error) {
	host, _, err := r.host(ctx, id)
	return host, err
}

func (r *Repository) host(ctx context.Context, id int64) (domainremotehost.Host, []byte, error) {
	if err := r.Ready(); err != nil {
		return domainremotehost.Host{}, nil, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+hostColumns+`
FROM executor_hosts
WHERE id = $1
`, id)
	return scanHost(row)
}

func (r *Repository) Insert(ctx context.Context, host domainremotehost.Host) (domainremotehost.Host, error) {
	if err := r.Ready(); err != nil {
		return domainremotehost.Host{}, err
	}
	secret, err := r.sealPassword(host.Password)
	if err != nil {
		return domainremotehost.Host{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO executor_hosts (name, host, ssh_port, username, secret_encrypted, state, script_runner_state,
    wire_interfaces, sort_order, created_by_user_id, created_by_username)
VALUES ($1, $2, $3, $4, $5, COALESCE(NULLIF($6, ''), 'new'), COALESCE(NULLIF($7, ''), 'new'), $8,
    COALESCE((SELECT MAX(sort_order) + 1 FROM executor_hosts), 0), $9, $10)
RETURNING `+hostColumns+`
`, host.Name, host.Host, host.SSHPort, host.Username, secret, host.State, host.ScriptRunnerState,
		pq.Array(wireInterfaces(host.WireInterfaces)), nullInt64(host.CreatedByUserID), host.CreatedByUsername)
	record, _, err := scanHost(row)
	if err != nil {
		return domainremotehost.Host{}, translate(err, host)
	}
	return record, nil
}

func (r *Repository) Update(ctx context.Context, id int64, host domainremotehost.Host) (domainremotehost.Host, error) {
	if err := r.Ready(); err != nil {
		return domainremotehost.Host{}, err
	}
	secret, err := r.sealPassword(host.Password)
	if err != nil {
		return domainremotehost.Host{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE executor_hosts
SET name = $2,
    host = $3,
    ssh_port = $4,
    username = $5,
    secret_encrypted = COALESCE($6, secret_encrypted),
    wire_interfaces = $7
WHERE id = $1
RETURNING `+hostColumns+`
`, id, host.Name, host.Host, host.SSHPort, host.Username, secret, pq.Array(wireInterfaces(host.WireInterfaces)))
	record, _, err := scanHost(row)
	if err != nil {
		return domainremotehost.Host{}, translate(err, host)
	}
	return record, nil
}

func (r *Repository) Delete(ctx context.Context, id int64) error {
	if err := r.Ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM executor_hosts WHERE id = $1`, id)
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

func (r *Repository) Target(ctx context.Context, id int64) (sshclient.Target, domainremotehost.Host, error) {
	host, secret, err := r.host(ctx, id)
	if err != nil {
		return sshclient.Target{}, domainremotehost.Host{}, err
	}
	if len(secret) == 0 {
		return sshclient.Target{}, domainremotehost.Host{}, domainremotehost.ErrPasswordMissing
	}
	plaintext, err := r.cipher.Open(secret)
	if err != nil {
		return sshclient.Target{}, domainremotehost.Host{}, domainremotehost.ErrPasswordUndecryptable
	}
	return sshclient.Target{
		Host:     host.Host,
		Port:     host.SSHPort,
		Username: host.Username,
		Password: string(plaintext),
	}, host, nil
}

func (r *Repository) SetCertSerial(ctx context.Context, id int64, component string, serial string) error {
	if err := r.Ready(); err != nil {
		return err
	}
	query := `UPDATE executor_hosts SET cert_serial = $2 WHERE id = $1`
	if component == domainremotehost.ComponentScriptRunner {
		query = `UPDATE executor_hosts SET script_runner_cert_serial = $2 WHERE id = $1`
	}
	result, err := r.db.ExecContext(ctx, query, id, serial)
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

func (r *Repository) SetState(ctx context.Context, id int64, state string, binarySHA256 string,
	lastError string, seenAt *time.Time) error {
	if err := r.Ready(); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE executor_hosts
SET state = $2,
    binary_sha256 = CASE WHEN $3 = '' THEN binary_sha256 ELSE $3 END,
    last_error = $4,
    last_seen_at = COALESCE($5, last_seen_at)
WHERE id = $1
`, id, state, binarySHA256, lastError, nullTime(seenAt))
	if err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) SetScriptRunnerState(ctx context.Context, id int64, state string, binarySHA256 string,
	lastError string, seenAt *time.Time) error {
	if err := r.Ready(); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `
UPDATE executor_hosts
SET script_runner_state = $2,
    script_runner_binary_sha256 = CASE WHEN $3 = '' THEN script_runner_binary_sha256 ELSE $3 END,
    script_runner_last_error = $4,
    script_runner_last_seen_at = COALESCE($5, script_runner_last_seen_at)
WHERE id = $1
`, id, state, binarySHA256, lastError, nullTime(seenAt))
	if err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) ListRuns(ctx context.Context, limit int) ([]domainremotehost.Run, error) {
	if err := r.Ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+runColumns+`
FROM executor_deploy_runs
ORDER BY created_at DESC, id DESC
LIMIT $1
`, domainremotehost.NormalizeRunsLimit(limit))
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainremotehost.Run{}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, run)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) Run(ctx context.Context, id string) (domainremotehost.Run, error) {
	if err := r.Ready(); err != nil {
		return domainremotehost.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+runColumns+` FROM executor_deploy_runs WHERE id = $1`, id)
	return scanRun(row)
}

func (r *Repository) ActiveRunForHost(ctx context.Context, hostID int64, component string) (domainremotehost.Run, error) {
	if err := r.Ready(); err != nil {
		return domainremotehost.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+runColumns+`
FROM executor_deploy_runs
WHERE host_id = $1 AND status IN ('queued', 'running') AND ($2 = '' OR component = $2)
ORDER BY created_at DESC
LIMIT 1
`, hostID, component)
	return scanRun(row)
}

func (r *Repository) InsertRun(ctx context.Context, run domainremotehost.Run) (domainremotehost.Run, error) {
	if err := r.Ready(); err != nil {
		return domainremotehost.Run{}, err
	}
	steps, err := marshalSteps(run.Steps)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO executor_deploy_runs (id, host_id, host_name, action, component, status, error, log_tail, steps,
    started_by_user_id, started_by_username, started_at, finished_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING `+runColumns+`
`, run.ID, nullInt64(run.HostID), run.HostName, run.Action, run.Component, run.Status, run.Error, run.LogTail, steps,
		nullInt64(run.StartedByUserID), run.StartedByUsername, nullTime(run.StartedAt), nullTime(run.FinishedAt))
	record, err := scanRun(row)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	return record, nil
}

func (r *Repository) UpdateRun(ctx context.Context, run domainremotehost.Run) (domainremotehost.Run, error) {
	if err := r.Ready(); err != nil {
		return domainremotehost.Run{}, err
	}
	steps, err := marshalSteps(run.Steps)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE executor_deploy_runs
SET status = $2,
    error = $3,
    log_tail = $4,
    steps = $5,
    started_at = $6,
    finished_at = $7
WHERE id = $1
RETURNING `+runColumns+`
`, run.ID, run.Status, run.Error, run.LogTail, steps, nullTime(run.StartedAt), nullTime(run.FinishedAt))
	record, err := scanRun(row)
	if err != nil {
		return domainremotehost.Run{}, err
	}
	return record, nil
}

func (r *Repository) MarkActiveRunsFailed(ctx context.Context, message string, finishedAt time.Time) (int64, error) {
	if err := r.Ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `
UPDATE executor_deploy_runs
SET status = 'failed',
    error = CASE WHEN error = '' THEN $1 ELSE error END,
    finished_at = COALESCE(finished_at, $2)
WHERE status IN ('queued', 'running')
`, message, finishedAt)
	if err != nil {
		return 0, domain.Internal(err)
	}
	return result.RowsAffected()
}

func (r *Repository) DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	if err := r.Ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM executor_deploy_runs WHERE created_at < $1`, before)
	if err != nil {
		return 0, domain.Internal(err)
	}
	return result.RowsAffected()
}

func (r *Repository) sealPassword(password *string) ([]byte, error) {
	if password == nil {
		return nil, nil
	}
	sealed, err := r.cipher.Seal([]byte(*password))
	if err != nil {
		return nil, domain.Internal(err)
	}
	return sealed, nil
}

type scanner interface {
	Scan(dest ...any) error
}

func wireInterfaces(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func scanHost(row scanner) (domainremotehost.Host, []byte, error) {
	var (
		host                 domainremotehost.Host
		secret               []byte
		lastSeen             sql.NullTime
		scriptRunnerLastSeen sql.NullTime
	)
	err := row.Scan(&host.ID, &host.Name, &host.Host, &host.SSHPort, &host.Username, &secret,
		&host.State, &host.BinarySHA256, &host.CertSerial, &host.LastError, &lastSeen,
		&host.ScriptRunnerState, &host.ScriptRunnerBinarySHA256, &host.ScriptRunnerCertSerial,
		&host.ScriptRunnerLastError, &scriptRunnerLastSeen, pq.Array(&host.WireInterfaces),
		&host.SortOrder, &host.CreatedByUserID, &host.CreatedByUsername,
		&host.CreatedAt, &host.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domainremotehost.Host{}, nil, domain.ErrNotFound
	}
	if err != nil {
		return domainremotehost.Host{}, nil, domain.Internal(err)
	}
	host.HasSecret = len(secret) > 0
	if lastSeen.Valid {
		seen := lastSeen.Time.UTC()
		host.LastSeenAt = &seen
	}
	if scriptRunnerLastSeen.Valid {
		seen := scriptRunnerLastSeen.Time.UTC()
		host.ScriptRunnerLastSeenAt = &seen
	}
	return host, secret, nil
}

func scanRun(row scanner) (domainremotehost.Run, error) {
	var (
		run        domainremotehost.Run
		steps      []byte
		startedAt  sql.NullTime
		finishedAt sql.NullTime
	)
	err := row.Scan(&run.ID, &run.HostID, &run.HostName, &run.Action, &run.Component, &run.Status, &run.Error,
		&run.LogTail, &steps, &run.StartedByUserID, &run.StartedByUsername,
		&startedAt, &finishedAt, &run.CreatedAt, &run.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domainremotehost.Run{}, domain.ErrNotFound
	}
	if err != nil {
		return domainremotehost.Run{}, domain.Internal(err)
	}
	if len(steps) > 0 {
		if err := json.Unmarshal(steps, &run.Steps); err != nil {
			return domainremotehost.Run{}, domain.Internal(err)
		}
	}
	if run.Steps == nil {
		run.Steps = []domainremotehost.Step{}
	}
	if startedAt.Valid {
		value := startedAt.Time.UTC()
		run.StartedAt = &value
	}
	if finishedAt.Valid {
		value := finishedAt.Time.UTC()
		run.FinishedAt = &value
	}
	return run, nil
}

func marshalSteps(steps []domainremotehost.Step) ([]byte, error) {
	if len(steps) == 0 {
		return []byte("[]"), nil
	}
	payload, err := json.Marshal(steps)
	if err != nil {
		return nil, domain.Internal(err)
	}
	return payload, nil
}

func translate(err error, host domainremotehost.Host) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch {
		case pqErr.Code == "23505" && pqErr.Constraint == "executor_hosts_name_idx":
			return domainremotehost.NameConflict(host.Name)
		case pqErr.Code == "23505":
			return domain.ErrAlreadyExists
		case pqErr.Code == "23503":
			return domain.ErrNotFound
		}
	}
	return err
}

func nullInt64(value int64) any {
	if value <= 0 {
		return nil
	}
	return value
}

func nullTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return *value
}
