package httpclient

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainhttp "epsgen/internal/domain/httpclient"
)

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
		return domainhttp.ErrEncryptionUnavailable
	}
	if r.db == nil {
		return domainhttp.ErrProfileUnavailable
	}
	return nil
}

func (r *Repository) Profile(ctx context.Context, owner int64) (domainhttp.Profile, error) {
	if err := r.ready(); err != nil {
		return domainhttp.Profile{}, err
	}
	profile := domainhttp.Profile{Requests: []domainhttp.SavedRequest{}, Variables: []domainhttp.Variable{}}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, client_id, name, sort_order, payload
FROM http_saved_requests
WHERE owner_user_id = $1
ORDER BY sort_order, id
`, owner)
	if err != nil {
		return domainhttp.Profile{}, domain.Internal(err)
	}
	for rows.Next() {
		var id int64
		var item domainhttp.SavedRequest
		var payload []byte
		if err := rows.Scan(&id, &item.ClientID, &item.Name, &item.SortOrder, &payload); err != nil {
			_ = rows.Close()
			return domainhttp.Profile{}, domain.Internal(err)
		}
		plaintext, err := r.cipher.Open(payload)
		if err != nil {
			log.Printf("api: http profile request id=%d owner=%d is undecryptable: %v", id, owner, err)
			profile.Undecryptable++
			continue
		}
		item.Payload = json.RawMessage(plaintext)
		profile.Requests = append(profile.Requests, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return domainhttp.Profile{}, domain.Internal(err)
	}
	_ = rows.Close()

	variables, err := r.db.QueryContext(ctx, `
SELECT id, name, value_encrypted, enabled, sort_order
FROM http_variables
WHERE owner_user_id = $1
ORDER BY sort_order, id
`, owner)
	if err != nil {
		return domainhttp.Profile{}, domain.Internal(err)
	}
	defer func() { _ = variables.Close() }()
	for variables.Next() {
		var id int64
		var item domainhttp.Variable
		var value []byte
		if err := variables.Scan(&id, &item.Name, &value, &item.Enabled, &item.SortOrder); err != nil {
			return domainhttp.Profile{}, domain.Internal(err)
		}
		plaintext, err := r.cipher.Open(value)
		if err != nil {
			log.Printf("api: http profile variable id=%d owner=%d is undecryptable: %v", id, owner, err)
			profile.Undecryptable++
			continue
		}
		item.Value = string(plaintext)
		profile.Variables = append(profile.Variables, item)
	}
	if err := variables.Err(); err != nil {
		return domainhttp.Profile{}, domain.Internal(err)
	}
	return profile, nil
}

func (r *Repository) ListRequests(ctx context.Context, owner int64) ([]domainhttp.SavedRequest, error) {
	profile, err := r.Profile(ctx, owner)
	if err != nil {
		return nil, err
	}
	return profile.Requests, nil
}

func (r *Repository) ReplaceRequests(ctx context.Context, owner int64, items []domainhttp.SavedRequest) error {
	if err := r.ready(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	keep := make([]string, 0, len(items))
	for index, item := range items {
		sealed, err := r.cipher.Seal(item.Payload)
		if err != nil {
			return domain.Internal(err)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO http_saved_requests (owner_user_id, client_id, name, sort_order, payload)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (owner_user_id, client_id) DO UPDATE SET
    name = EXCLUDED.name,
    sort_order = EXCLUDED.sort_order,
    payload = EXCLUDED.payload
`, owner, item.ClientID, item.Name, index, sealed); err != nil {
			return domain.Internal(err)
		}
		keep = append(keep, item.ClientID)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM http_saved_requests
WHERE owner_user_id = $1 AND NOT (client_id = ANY($2))
`, owner, pq.Array(keep)); err != nil {
		return domain.Internal(err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) AppendRequests(ctx context.Context, owner int64, items []domainhttp.SavedRequest) (int, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	var next int
	if err := tx.QueryRowContext(ctx, `
SELECT COALESCE(MAX(sort_order) + 1, 0) FROM http_saved_requests WHERE owner_user_id = $1
`, owner).Scan(&next); err != nil {
		return 0, domain.Internal(err)
	}

	added := 0
	for _, item := range items {
		sealed, err := r.cipher.Seal(item.Payload)
		if err != nil {
			return 0, domain.Internal(err)
		}
		result, err := tx.ExecContext(ctx, `
INSERT INTO http_saved_requests (owner_user_id, client_id, name, sort_order, payload)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (owner_user_id, client_id) DO NOTHING
`, owner, item.ClientID, item.Name, next, sealed)
		if err != nil {
			return 0, domain.Internal(err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return 0, domain.Internal(err)
		}
		if affected > 0 {
			added++
			next++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, domain.Internal(err)
	}
	return added, nil
}

func (r *Repository) ReplaceVariables(ctx context.Context, owner int64, items []domainhttp.Variable) error {
	if err := r.ready(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM http_variables WHERE owner_user_id = $1`, owner); err != nil {
		return domain.Internal(err)
	}
	for index, item := range items {
		sealed, err := r.cipher.Seal([]byte(item.Value))
		if err != nil {
			return domain.Internal(err)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO http_variables (owner_user_id, name, value_encrypted, enabled, sort_order)
VALUES ($1, $2, $3, $4, $5)
`, owner, item.Name, sealed, item.Enabled, index); err != nil {
			return domain.Internal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) History(ctx context.Context, owner int64, limit int) (domainhttp.HistoryPage, error) {
	if err := r.ready(); err != nil {
		return domainhttp.HistoryPage{}, err
	}
	if limit <= 0 {
		limit = domainhttp.HistoryLimit
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT id, client_id, summary, response IS NOT NULL, body_dropped, sent_at
FROM http_history
WHERE owner_user_id = $1
ORDER BY sent_at DESC, id DESC
LIMIT $2
`, owner, limit)
	if err != nil {
		return domainhttp.HistoryPage{}, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	page := domainhttp.HistoryPage{Items: []domainhttp.HistoryEntry{}}
	for rows.Next() {
		var id int64
		var item domainhttp.HistoryEntry
		var summary []byte
		if err := rows.Scan(&id, &item.ClientID, &summary, &item.HasResponse, &item.BodyDropped, &item.SentAt); err != nil {
			return domainhttp.HistoryPage{}, domain.Internal(err)
		}
		plaintext, err := r.cipher.Open(summary)
		if err != nil {
			log.Printf("api: http history id=%d owner=%d is undecryptable: %v", id, owner, err)
			page.Undecryptable++
			continue
		}
		item.Summary = json.RawMessage(plaintext)
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return domainhttp.HistoryPage{}, domain.Internal(err)
	}
	return page, nil
}

func (r *Repository) HistoryEntry(ctx context.Context, owner int64, clientID string) (domainhttp.HistoryEntry, error) {
	if err := r.ready(); err != nil {
		return domainhttp.HistoryEntry{}, err
	}
	row := r.db.QueryRowContext(ctx, `
SELECT client_id, summary, request, response, body_dropped, sent_at
FROM http_history
WHERE owner_user_id = $1 AND client_id = $2
`, owner, clientID)

	var item domainhttp.HistoryEntry
	var summary, request, response []byte
	err := row.Scan(&item.ClientID, &summary, &request, &response, &item.BodyDropped, &item.SentAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainhttp.HistoryEntry{}, domain.ErrNotFound
	case err != nil:
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	plainSummary, err := r.cipher.Open(summary)
	if err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	plainRequest, err := r.cipher.Open(request)
	if err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	item.Summary = json.RawMessage(plainSummary)
	item.Request = json.RawMessage(plainRequest)
	item.HasResponse = len(response) > 0
	if item.HasResponse {
		plainResponse, err := r.cipher.Open(response)
		if err != nil {
			return domainhttp.HistoryEntry{}, domain.Internal(err)
		}
		item.Response = json.RawMessage(plainResponse)
	}
	return item, nil
}

func (r *Repository) AppendHistory(ctx context.Context, owner int64, entry domainhttp.HistoryEntry, keep int) (domainhttp.HistoryEntry, error) {
	if err := r.ready(); err != nil {
		return domainhttp.HistoryEntry{}, err
	}
	if keep <= 0 {
		keep = domainhttp.HistoryLimit
	}
	summary, err := r.cipher.Seal(entry.Summary)
	if err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	request, err := r.cipher.Seal(entry.Request)
	if err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	var response []byte
	if len(entry.Response) > 0 {
		response, err = r.cipher.Seal(entry.Response)
		if err != nil {
			return domainhttp.HistoryEntry{}, domain.Internal(err)
		}
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
INSERT INTO http_history (owner_user_id, client_id, summary, request, response, body_dropped, sent_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (owner_user_id, client_id) DO UPDATE SET
    summary = EXCLUDED.summary,
    request = EXCLUDED.request,
    response = EXCLUDED.response,
    body_dropped = EXCLUDED.body_dropped,
    sent_at = EXCLUDED.sent_at
RETURNING client_id, response IS NOT NULL, body_dropped, sent_at
`, owner, entry.ClientID, summary, request, nullableBlob(response), entry.BodyDropped, entry.SentAt)

	saved := domainhttp.HistoryEntry{Summary: entry.Summary}
	if err := row.Scan(&saved.ClientID, &saved.HasResponse, &saved.BodyDropped, &saved.SentAt); err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM http_history
WHERE owner_user_id = $1
  AND id NOT IN (
      SELECT id FROM http_history
      WHERE owner_user_id = $1
      ORDER BY sent_at DESC, id DESC
      LIMIT $2
  )
`, owner, keep); err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	if err := tx.Commit(); err != nil {
		return domainhttp.HistoryEntry{}, domain.Internal(err)
	}
	return saved, nil
}

func (r *Repository) DeleteHistoryEntry(ctx context.Context, owner int64, clientID string) error {
	if err := r.ready(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `
DELETE FROM http_history WHERE owner_user_id = $1 AND client_id = $2
`, owner, clientID)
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

func (r *Repository) ClearHistory(ctx context.Context, owner int64) (int64, error) {
	return r.affected(ctx, `DELETE FROM http_history WHERE owner_user_id = $1`, owner)
}

func (r *Repository) StripResponses(ctx context.Context, owner int64) (int64, error) {
	return r.affected(ctx, `
UPDATE http_history SET response = NULL, body_dropped = false
WHERE owner_user_id = $1 AND response IS NOT NULL
`, owner)
}

func (r *Repository) DeleteHistoryOlderThan(ctx context.Context, before time.Time) (int64, error) {
	if err := r.Ready(); err != nil {
		return 0, err
	}
	return r.affected(ctx, `DELETE FROM http_history WHERE sent_at < $1`, before)
}

func (r *Repository) Drafts(ctx context.Context, owner int64) (domainhttp.Drafts, error) {
	if err := r.ready(); err != nil {
		return domainhttp.Drafts{}, err
	}
	drafts := domainhttp.Drafts{Slots: []domainhttp.DraftSlot{}}
	var workspace []byte
	err := r.db.QueryRowContext(ctx, `
SELECT payload FROM http_draft_workspace WHERE owner_user_id = $1
`, owner).Scan(&workspace)
	switch {
	case err == nil:
		if plaintext, openErr := r.cipher.Open(workspace); openErr != nil {
			log.Printf("api: http draft workspace owner=%d is undecryptable: %v", owner, openErr)
			drafts.Undecryptable++
		} else {
			drafts.Workspace = json.RawMessage(plaintext)
		}
	case errors.Is(err, sql.ErrNoRows):
	default:
		return domainhttp.Drafts{}, domain.Internal(err)
	}

	rows, err := r.db.QueryContext(ctx, `
SELECT id, slot_key, payload
FROM http_drafts
WHERE owner_user_id = $1
ORDER BY slot_key
`, owner)
	if err != nil {
		return domainhttp.Drafts{}, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var slot domainhttp.DraftSlot
		var payload []byte
		if err := rows.Scan(&id, &slot.SlotKey, &payload); err != nil {
			return domainhttp.Drafts{}, domain.Internal(err)
		}
		plaintext, err := r.cipher.Open(payload)
		if err != nil {
			log.Printf("api: http draft slot id=%d owner=%d is undecryptable: %v", id, owner, err)
			drafts.Undecryptable++
			continue
		}
		slot.Payload = json.RawMessage(plaintext)
		drafts.Slots = append(drafts.Slots, slot)
	}
	if err := rows.Err(); err != nil {
		return domainhttp.Drafts{}, domain.Internal(err)
	}
	return drafts, nil
}

func (r *Repository) SaveDrafts(ctx context.Context, owner int64, drafts domainhttp.Drafts) error {
	if err := r.ready(); err != nil {
		return err
	}
	if len(drafts.Workspace) > 0 {
		sealed, err := r.cipher.Seal(drafts.Workspace)
		if err != nil {
			return domain.Internal(err)
		}
		if _, err := r.db.ExecContext(ctx, `
INSERT INTO http_draft_workspace (owner_user_id, payload)
VALUES ($1, $2)
ON CONFLICT (owner_user_id) DO UPDATE SET payload = EXCLUDED.payload
`, owner, sealed); err != nil {
			return domain.Internal(err)
		}
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	keep := make([]string, 0, len(drafts.Slots))
	for _, slot := range drafts.Slots {
		sealed, err := r.cipher.Seal(slot.Payload)
		if err != nil {
			return domain.Internal(err)
		}
		if _, err := tx.ExecContext(ctx, `
INSERT INTO http_drafts (owner_user_id, slot_key, payload)
VALUES ($1, $2, $3)
ON CONFLICT (owner_user_id, slot_key) DO UPDATE SET payload = EXCLUDED.payload
`, owner, slot.SlotKey, sealed); err != nil {
			return domain.Internal(err)
		}
		keep = append(keep, slot.SlotKey)
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM http_drafts
WHERE owner_user_id = $1 AND NOT (slot_key = ANY($2))
`, owner, pq.Array(keep)); err != nil {
		return domain.Internal(err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) DeleteDraftSlot(ctx context.Context, owner int64, slotKey string) error {
	if err := r.ready(); err != nil {
		return err
	}
	if _, err := r.db.ExecContext(ctx, `
DELETE FROM http_drafts WHERE owner_user_id = $1 AND slot_key = $2
`, owner, slotKey); err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) affected(ctx context.Context, query string, args ...any) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func nullableBlob(value []byte) any {
	if len(value) == 0 {
		return nil
	}
	return value
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domainhttp.ErrProfileUnavailable
	}
	return nil
}
