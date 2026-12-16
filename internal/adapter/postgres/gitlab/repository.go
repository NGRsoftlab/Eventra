package gitlab

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domaingitlab "epsgen/internal/domain/gitlab"
)

const gitlabSettingsColumns = `base_url, source_branch,
    COALESCE(updated_by_user_id, 0), updated_by_username, created_at, updated_at`

func nullTime(value *time.Time) sql.NullTime {
	if value == nil || value.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *value, Valid: true}
}

func nullInt64(value int64) sql.NullInt64 {
	if value == 0 {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: value, Valid: true}
}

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

func (r *Repository) Settings(ctx context.Context) (domaingitlab.Settings, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Settings{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+gitlabSettingsColumns+`
FROM gitlab_settings
WHERE id = 1
`)
	record, err := scanGitLabSettings(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domaingitlab.Settings{}, domain.ErrNotFound
	}
	if err != nil {
		return domaingitlab.Settings{}, domain.Internal(err)
	}
	return record, nil
}

func (r *Repository) SaveSettings(ctx context.Context, settings domaingitlab.Settings) (domaingitlab.Settings, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Settings{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO gitlab_settings (id, base_url, source_branch, updated_by_user_id, updated_by_username)
VALUES (1, $1, $2, $3, $4)
ON CONFLICT (id) DO UPDATE SET
    base_url = EXCLUDED.base_url,
    source_branch = EXCLUDED.source_branch,
    updated_by_user_id = EXCLUDED.updated_by_user_id,
    updated_by_username = EXCLUDED.updated_by_username
RETURNING `+gitlabSettingsColumns+`
`, settings.BaseURL, settings.SourceBranch,
		nullInt64(settings.UpdatedByUserID), settings.UpdatedByUsername)
	record, err := scanGitLabSettings(row)
	if err != nil {
		return domaingitlab.Settings{}, domain.Internal(err)
	}
	return record, nil
}

func scanGitLabSettings(row *sql.Row) (domaingitlab.Settings, error) {
	var record domaingitlab.Settings
	err := row.Scan(&record.BaseURL, &record.SourceBranch,
		&record.UpdatedByUserID, &record.UpdatedByUsername, &record.CreatedAt, &record.UpdatedAt)
	return record, err
}

func (r *Repository) UserToken(ctx context.Context, userID int64) (domaingitlab.UserToken, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.UserToken{}, err
	}
	var updatedAt time.Time
	err := r.db.QueryRowContext(ctx, `
SELECT updated_at FROM gitlab_user_tokens WHERE user_id = $1
`, userID).Scan(&updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domaingitlab.UserToken{}, nil
	}
	if err != nil {
		return domaingitlab.UserToken{}, domain.Internal(err)
	}
	return domaingitlab.UserToken{HasToken: true, UpdatedAt: updatedAt}, nil
}

func (r *Repository) UserTokenSecret(ctx context.Context, userID int64) (string, error) {
	if err := r.ready(); err != nil {
		return "", err
	}
	var secret []byte
	err := r.db.QueryRowContext(ctx, `
SELECT token_encrypted FROM gitlab_user_tokens WHERE user_id = $1
`, userID).Scan(&secret)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(secret) == 0) {
		return "", domaingitlab.ErrTokenNotSet
	}
	if err != nil {
		return "", domain.Internal(err)
	}
	if r.cipher == nil {
		return "", domaingitlab.ErrTokenUnreadable
	}
	token, err := r.cipher.Open(secret)
	if err != nil {
		return "", domain.Internal(err)
	}
	return string(token), nil
}

func (r *Repository) SaveUserToken(ctx context.Context, userID int64, token string) (domaingitlab.UserToken, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.UserToken{}, err
	}
	if r.cipher == nil {
		return domaingitlab.UserToken{}, domaingitlab.ErrEncryptionUnavailable
	}
	sealed, err := r.cipher.Seal([]byte(token))
	if err != nil {
		return domaingitlab.UserToken{}, domain.Internal(err)
	}
	var updatedAt time.Time
	err = r.db.QueryRowContext(ctx, `
INSERT INTO gitlab_user_tokens (user_id, token_encrypted)
VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET
    token_encrypted = EXCLUDED.token_encrypted,
    updated_at = now()
RETURNING updated_at
`, userID, sealed).Scan(&updatedAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23503" {
			return domaingitlab.UserToken{}, domain.ErrNotFound
		}
		return domaingitlab.UserToken{}, domain.Internal(err)
	}
	return domaingitlab.UserToken{HasToken: true, UpdatedAt: updatedAt}, nil
}

func (r *Repository) DeleteUserToken(ctx context.Context, userID int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM gitlab_user_tokens WHERE user_id = $1`, userID); err != nil {
		return domain.Internal(err)
	}
	return nil
}

const gitlabProjectColumns = `id, name, project_id, source_branch, steps, artifact, sort_order, created_at, updated_at`

type gitlabScanner interface {
	Scan(dest ...any) error
}

func scanGitLabProject(scanner gitlabScanner) (domaingitlab.Project, error) {
	var item domaingitlab.Project
	var steps []byte
	if err := scanner.Scan(&item.ID, &item.Name, &item.ProjectID, &item.SourceBranch, &steps,
		&item.Artifact, &item.SortOrder, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return domaingitlab.Project{}, err
	}
	item.Steps = decodeSteps(steps)
	return item, nil
}

func decodeSteps(raw []byte) []string {
	steps := []string{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &steps)
	}
	if steps == nil {
		steps = []string{}
	}
	return steps
}

func encodeSteps(steps []string) []byte {
	if steps == nil {
		steps = []string{}
	}
	encoded, err := json.Marshal(steps)
	if err != nil {
		return []byte("[]")
	}
	return encoded
}

func decodeDependencies(raw []byte) []int64 {
	dependencies := []int64{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &dependencies)
	}
	if dependencies == nil {
		dependencies = []int64{}
	}
	return dependencies
}

func encodeDependencies(dependencies []int64) []byte {
	if dependencies == nil {
		dependencies = []int64{}
	}
	encoded, err := json.Marshal(dependencies)
	if err != nil {
		return []byte("[]")
	}
	return encoded
}

func (r *Repository) ListProjects(ctx context.Context) ([]domaingitlab.Project, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+gitlabProjectColumns+`
FROM gitlab_projects
ORDER BY sort_order, id
`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := []domaingitlab.Project{}
	for rows.Next() {
		item, err := scanGitLabProject(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *Repository) Project(ctx context.Context, id int64) (domaingitlab.Project, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Project{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+gitlabProjectColumns+`
FROM gitlab_projects
WHERE id = $1
`, id)
	record, err := scanGitLabProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domaingitlab.Project{}, domain.ErrNotFound
	}
	if err != nil {
		return domaingitlab.Project{}, err
	}
	return record, nil
}

func (r *Repository) InsertProject(ctx context.Context, project domaingitlab.Project) (domaingitlab.Project, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Project{}, err
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO gitlab_projects (name, project_id, source_branch, steps, artifact, sort_order)
VALUES ($1, $2, $3, $4, $5, COALESCE((SELECT MAX(sort_order) + 1 FROM gitlab_projects), 0))
RETURNING `+gitlabProjectColumns+`
`, project.Name, project.ProjectID, project.SourceBranch, encodeSteps(project.Steps), project.Artifact)
	record, err := scanGitLabProject(row)
	if err != nil {
		return domaingitlab.Project{}, translateGitLabError(err)
	}
	return record, nil
}

func (r *Repository) UpdateProject(ctx context.Context, id int64, project domaingitlab.Project) (domaingitlab.Project, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Project{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE gitlab_projects
SET name = $2,
    project_id = $3,
    source_branch = $4,
    steps = $5,
    artifact = $6
WHERE id = $1
RETURNING `+gitlabProjectColumns+`
`, id, project.Name, project.ProjectID, project.SourceBranch, encodeSteps(project.Steps), project.Artifact)
	record, err := scanGitLabProject(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domaingitlab.Project{}, domain.ErrNotFound
	}
	if err != nil {
		return domaingitlab.Project{}, translateGitLabError(err)
	}
	return record, nil
}

func (r *Repository) DeleteProject(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM gitlab_projects WHERE id = $1`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

func (r *Repository) ListGroups(ctx context.Context) ([]domaingitlab.Group, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, name, description, sequential, sort_order, created_at, updated_at
FROM gitlab_groups
ORDER BY sort_order, id
`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	groups := []domaingitlab.Group{}
	index := map[int64]int{}
	for rows.Next() {
		var group domaingitlab.Group
		if err := rows.Scan(&group.ID, &group.Name, &group.Description, &group.Sequential, &group.SortOrder,
			&group.CreatedAt, &group.UpdatedAt); err != nil {
			return nil, err
		}
		group.Items = []domaingitlab.GroupItem{}
		index[group.ID] = len(groups)
		groups = append(groups, group)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return groups, nil
	}

	itemRows, err := r.db.QueryContext(ctx, `
SELECT i.group_id, i.project_id, p.name, i.sort_order, i.branch_override, i.steps_override, i.artifact_override, i.depends_on
FROM gitlab_group_items i
JOIN gitlab_projects p ON p.id = i.project_id
ORDER BY i.group_id, i.sort_order, i.id
`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = itemRows.Close() }()

	for itemRows.Next() {
		var groupID int64
		item, err := scanGitLabGroupItem(itemRows, &groupID)
		if err != nil {
			return nil, err
		}
		position, ok := index[groupID]
		if !ok {
			continue
		}
		groups[position].Items = append(groups[position].Items, item)
	}
	return groups, itemRows.Err()
}

func scanGitLabGroupItem(scanner gitlabScanner, groupID *int64) (domaingitlab.GroupItem, error) {
	var item domaingitlab.GroupItem
	var steps, dependencies []byte
	var artifact sql.NullBool
	if err := scanner.Scan(groupID, &item.ProjectID, &item.ProjectName, &item.SortOrder, &item.BranchOverride,
		&steps, &artifact, &dependencies); err != nil {
		return domaingitlab.GroupItem{}, err
	}
	if len(steps) > 0 {
		item.StepsOverride = decodeSteps(steps)
	}
	if artifact.Valid {
		value := artifact.Bool
		item.ArtifactOverride = &value
	}
	item.DependsOn = decodeDependencies(dependencies)
	return item, nil
}

func (r *Repository) Group(ctx context.Context, id int64) (domaingitlab.Group, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Group{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT id, name, description, sequential, sort_order, created_at, updated_at
FROM gitlab_groups
WHERE id = $1
`, id)
	var group domaingitlab.Group
	err := row.Scan(&group.ID, &group.Name, &group.Description, &group.Sequential, &group.SortOrder,
		&group.CreatedAt, &group.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domaingitlab.Group{}, domain.ErrNotFound
	}
	if err != nil {
		return domaingitlab.Group{}, err
	}
	group.Items, err = r.listGroupItems(ctx, id)
	if err != nil {
		return domaingitlab.Group{}, err
	}
	return group, nil
}

func (r *Repository) listGroupItems(ctx context.Context, groupID int64) ([]domaingitlab.GroupItem, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT i.group_id, i.project_id, p.name, i.sort_order, i.branch_override, i.steps_override, i.artifact_override, i.depends_on
FROM gitlab_group_items i
JOIN gitlab_projects p ON p.id = i.project_id
WHERE i.group_id = $1
ORDER BY i.sort_order, i.id
`, groupID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	items := []domaingitlab.GroupItem{}
	for rows.Next() {
		var scanned int64
		item, err := scanGitLabGroupItem(rows, &scanned)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Repository) InsertGroup(ctx context.Context, group domaingitlab.Group) (domaingitlab.Group, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Group{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domaingitlab.Group{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var id int64
	if err := tx.QueryRowContext(ctx, `
INSERT INTO gitlab_groups (name, description, sequential, sort_order)
VALUES ($1, $2, $3, COALESCE((SELECT MAX(sort_order) + 1 FROM gitlab_groups), 0))
RETURNING id
`, group.Name, group.Description, group.Sequential).Scan(&id); err != nil {
		return domaingitlab.Group{}, translateGitLabError(err)
	}
	if err := replaceGitLabGroupItems(ctx, tx, id, group.Items); err != nil {
		return domaingitlab.Group{}, translateGitLabError(err)
	}
	if err := tx.Commit(); err != nil {
		return domaingitlab.Group{}, err
	}
	return r.Group(ctx, id)
}

func (r *Repository) UpdateGroup(ctx context.Context, id int64, group domaingitlab.Group) (domaingitlab.Group, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Group{}, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domaingitlab.Group{}, err
	}
	defer func() { _ = tx.Rollback() }()

	result, err := tx.ExecContext(ctx, `
UPDATE gitlab_groups SET name = $2, description = $3, sequential = $4 WHERE id = $1
`, id, group.Name, group.Description, group.Sequential)
	if err != nil {
		return domaingitlab.Group{}, translateGitLabError(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domaingitlab.Group{}, err
	}
	if affected == 0 {
		return domaingitlab.Group{}, domain.ErrNotFound
	}
	if err := replaceGitLabGroupItems(ctx, tx, id, group.Items); err != nil {
		return domaingitlab.Group{}, translateGitLabError(err)
	}
	if err := tx.Commit(); err != nil {
		return domaingitlab.Group{}, err
	}
	return r.Group(ctx, id)
}

func replaceGitLabGroupItems(ctx context.Context, tx *sql.Tx, groupID int64, items []domaingitlab.GroupItem) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM gitlab_group_items WHERE group_id = $1`, groupID); err != nil {
		return err
	}
	for index, item := range items {
		var steps any
		if item.StepsOverride != nil {
			steps = encodeSteps(item.StepsOverride)
		}
		var artifact any
		if item.ArtifactOverride != nil {
			artifact = *item.ArtifactOverride
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO gitlab_group_items (group_id, project_id, sort_order, branch_override, steps_override, artifact_override, depends_on)
VALUES ($1, $2, $3, $4, $5, $6, $7)
`, groupID, item.ProjectID, index, item.BranchOverride, steps, artifact, encodeDependencies(item.DependsOn)); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) DeleteGroup(ctx context.Context, id int64) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM gitlab_groups WHERE id = $1`, id)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

const gitlabRunColumns = `id, kind, COALESCE(target_id, 0), target_name, status, error, log_tail, targets, events,
    started_by_username, started_at, finished_at, created_at, updated_at`

func scanGitLabRun(scanner gitlabScanner) (domaingitlab.Run, error) {
	var item domaingitlab.Run
	var targets, events []byte
	var startedAt, finishedAt sql.NullTime
	if err := scanner.Scan(&item.ID, &item.Kind, &item.TargetID, &item.TargetName, &item.Status,
		&item.Error, &item.LogTail, &targets, &events, &item.StartedByUsername,
		&startedAt, &finishedAt, &item.CreatedAt, &item.UpdatedAt); err != nil {
		return domaingitlab.Run{}, err
	}
	if len(targets) == 0 {
		targets = []byte("[]")
	}
	item.Targets = targets
	if len(events) == 0 {
		events = []byte("[]")
	}
	item.Events = events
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

func (r *Repository) ListRuns(ctx context.Context, limit int) ([]domaingitlab.Run, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+gitlabRunColumns+`
FROM gitlab_runs
ORDER BY created_at DESC, id DESC
LIMIT $1
`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	result := []domaingitlab.Run{}
	for rows.Next() {
		item, err := scanGitLabRun(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *Repository) Run(ctx context.Context, id string) (domaingitlab.Run, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Run{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT `+gitlabRunColumns+`
FROM gitlab_runs
WHERE id = $1
`, id)
	record, err := scanGitLabRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domaingitlab.Run{}, domain.ErrNotFound
	}
	if err != nil {
		return domaingitlab.Run{}, err
	}
	return record, nil
}

func (r *Repository) InsertRun(ctx context.Context, run domaingitlab.Run) (domaingitlab.Run, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Run{}, err
	}
	targets := run.Targets
	if len(targets) == 0 {
		targets = json.RawMessage("[]")
	}
	events := run.Events
	if len(events) == 0 {
		events = json.RawMessage("[]")
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO gitlab_runs (id, kind, target_id, target_name, status, error, log_tail, targets, events,
    started_by_username, started_at, finished_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING `+gitlabRunColumns+`
`, run.ID, run.Kind, nullInt64(run.TargetID), run.TargetName, run.Status, run.Error, run.LogTail,
		[]byte(targets), []byte(events), run.StartedByUsername, nullTime(run.StartedAt), nullTime(run.FinishedAt))
	record, err := scanGitLabRun(row)
	if err != nil {
		return domaingitlab.Run{}, translateGitLabError(err)
	}
	return record, nil
}

func (r *Repository) UpdateRun(ctx context.Context, run domaingitlab.Run) (domaingitlab.Run, error) {
	if err := r.ready(); err != nil {
		return domaingitlab.Run{}, err
	}
	targets := run.Targets
	if len(targets) == 0 {
		targets = json.RawMessage("[]")
	}
	events := run.Events
	if len(events) == 0 {
		events = json.RawMessage("[]")
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE gitlab_runs
SET status = $2,
    error = $3,
    log_tail = $4,
    targets = $5,
    events = $6,
    started_at = $7,
    finished_at = $8
WHERE id = $1
RETURNING `+gitlabRunColumns+`
`, run.ID, run.Status, run.Error, run.LogTail, []byte(targets), []byte(events),
		nullTime(run.StartedAt), nullTime(run.FinishedAt))
	record, err := scanGitLabRun(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domaingitlab.Run{}, domain.ErrNotFound
	}
	if err != nil {
		return domaingitlab.Run{}, err
	}
	return record, nil
}

func (r *Repository) MarkActiveRunsFailed(ctx context.Context, errorMessage string, finishedAt time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `
UPDATE gitlab_runs
SET status = 'failed',
    error = CASE WHEN error = '' THEN $1 ELSE error END,
    finished_at = COALESCE(finished_at, $2)
WHERE status NOT IN ('succeeded', 'failed', 'cancelled', 'skipped')
`, errorMessage, finishedAt)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (r *Repository) DeleteRunsOlderThan(ctx context.Context, before time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `DELETE FROM gitlab_runs WHERE created_at < $1`, before)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func translateGitLabError(err error) error {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch pqErr.Code {
		case "23505":
			return domain.ErrAlreadyExists
		case "23503":
			return domain.ErrNotFound
		}
	}
	return err
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}
