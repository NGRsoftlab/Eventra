package chat

import (
	"context"
	"database/sql"
	"strconv"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainchat "epsgen/internal/domain/chat"
)

type Cipher interface {
	Seal(plaintext []byte) ([]byte, error)
	Open(sealed []byte) ([]byte, error)
}

type messageRow struct {
	ID          int64
	SenderID    int64
	RecipientID int64
	Body        []byte
	ReadAt      sql.NullTime
	CreatedAt   sql.NullTime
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
		return domainchat.ErrEncryptionUnavailable
	}
	if r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}

func (r *Repository) Insert(ctx context.Context, message domainchat.Message, attachmentIDs []int64) (domainchat.Message, []domainchat.Attachment, error) {
	if err := r.ready(); err != nil {
		return domainchat.Message{}, nil, err
	}
	sealed, err := r.seal(message.Body)
	if err != nil {
		return domainchat.Message{}, nil, domain.Internal(err)
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domainchat.Message{}, nil, domain.Internal(err)
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
INSERT INTO chat_messages (sender_id, recipient_id, body)
VALUES ($1, $2, $3)
RETURNING id, sender_id, recipient_id, body, read_at, created_at
`, message.SenderID, message.RecipientID, sealed)
	stored, err := r.scanMessage(row)
	if err != nil {
		return domainchat.Message{}, nil, err
	}
	attachments := []domainchat.Attachment{}
	if len(attachmentIDs) > 0 {
		rows, err := tx.QueryContext(ctx, `
UPDATE chat_attachments
SET message_id = $1, recipient_id = $2
WHERE id = ANY($3) AND sender_id = $4 AND message_id IS NULL
RETURNING `+attachmentColumns+`
`, stored.ID, stored.RecipientID, pq.Array(attachmentIDs), stored.SenderID)
		if err != nil {
			return domainchat.Message{}, nil, domain.Internal(err)
		}
		for rows.Next() {
			item, err := r.scanAttachment(rows)
			if err != nil {
				_ = rows.Close()
				return domainchat.Message{}, nil, err
			}
			attachments = append(attachments, item)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return domainchat.Message{}, nil, domain.Internal(err)
		}
		_ = rows.Close()
		if len(attachments) != len(attachmentIDs) {
			return domainchat.Message{}, nil, domainchat.ErrAttachmentUsed
		}
	}
	if err := tx.Commit(); err != nil {
		return domainchat.Message{}, nil, domain.Internal(err)
	}
	stored.Attachments = attachments
	return stored, attachments, nil
}

func (r *Repository) History(ctx context.Context, userID int64, partnerID int64, beforeID int64, limit int) ([]domainchat.Message, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 200 {
		limit = domainchat.DefaultHistoryLimit
	}
	low, high := pair(userID, partnerID)
	args := []any{low, high}
	condition := ""
	if beforeID > 0 {
		args = append(args, beforeID)
		condition = "AND id < $3"
	}
	args = append(args, limit)
	query := `
SELECT id, sender_id, recipient_id, body, read_at, created_at
FROM chat_messages
WHERE LEAST(sender_id, recipient_id) = $1 AND GREATEST(sender_id, recipient_id) = $2
` + condition + `
ORDER BY id DESC
LIMIT $` + strconv.Itoa(len(args))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainchat.Message{}
	for rows.Next() {
		item, err := r.scanMessage(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	if err := r.loadAttachments(ctx, result); err != nil {
		return nil, err
	}
	return result, nil
}

func (r *Repository) Conversations(ctx context.Context, userID int64) ([]domainchat.Conversation, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
WITH partners AS (
    SELECT DISTINCT recipient_id AS partner_id FROM chat_messages WHERE sender_id = $1
    UNION
    SELECT DISTINCT sender_id AS partner_id FROM chat_messages WHERE recipient_id = $1
)
SELECT partners.partner_id, last.id, last.sender_id, last.body, last.created_at, COALESCE(u.unread, 0),
       COALESCE(last.attachment_kind, '')
FROM partners
JOIN LATERAL (
    SELECT id, sender_id, body, created_at,
           (SELECT a.kind FROM chat_attachments a WHERE a.message_id = chat_messages.id ORDER BY a.id LIMIT 1) AS attachment_kind
    FROM chat_messages
    WHERE LEAST(sender_id, recipient_id) = LEAST($1, partners.partner_id)
      AND GREATEST(sender_id, recipient_id) = GREATEST($1, partners.partner_id)
    ORDER BY id DESC
    LIMIT 1
) last ON true
LEFT JOIN LATERAL (
    SELECT count(*) AS unread
    FROM chat_messages
    WHERE recipient_id = $1 AND sender_id = partners.partner_id AND read_at IS NULL
) u ON true
ORDER BY last.id DESC
`, userID)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	result := []domainchat.Conversation{}
	for rows.Next() {
		var item domainchat.Conversation
		var body []byte
		if err := rows.Scan(&item.PartnerID, &item.LastMessageID, &item.LastSenderID, &body, &item.LastCreatedAt,
			&item.Unread, &item.LastAttachment); err != nil {
			return nil, domain.Internal(err)
		}
		item.LastBody = r.reveal(body)
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return result, nil
}

func (r *Repository) MarkRead(ctx context.Context, readerID int64, partnerID int64) (int64, time.Time, error) {
	if err := r.ready(); err != nil {
		return 0, time.Time{}, err
	}
	rows, err := r.db.QueryContext(ctx, `
UPDATE chat_messages
SET read_at = now()
WHERE recipient_id = $1 AND sender_id = $2 AND read_at IS NULL
RETURNING read_at
`, readerID, partnerID)
	if err != nil {
		return 0, time.Time{}, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()

	var affected int64
	var readAt time.Time
	for rows.Next() {
		var value sql.NullTime
		if err := rows.Scan(&value); err != nil {
			return 0, time.Time{}, domain.Internal(err)
		}
		if value.Valid && readAt.IsZero() {
			readAt = value.Time
		}
		affected++
	}
	if err := rows.Err(); err != nil {
		return 0, time.Time{}, domain.Internal(err)
	}
	return affected, readAt, nil
}

func (r *Repository) DeleteConversation(ctx context.Context, userID int64, partnerID int64) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	low, high := pair(userID, partnerID)
	result, err := r.db.ExecContext(ctx, `
DELETE FROM chat_messages
WHERE LEAST(sender_id, recipient_id) = $1 AND GREATEST(sender_id, recipient_id) = $2
`, low, high)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func pair(userID int64, partnerID int64) (int64, int64) {
	if userID <= partnerID {
		return userID, partnerID
	}
	return partnerID, userID
}

type scanner interface {
	Scan(dest ...any) error
}

func (r *Repository) scanMessage(source scanner) (domainchat.Message, error) {
	var row messageRow
	if err := source.Scan(&row.ID, &row.SenderID, &row.RecipientID, &row.Body, &row.ReadAt, &row.CreatedAt); err != nil {
		return domainchat.Message{}, domain.Internal(err)
	}
	message := domainchat.Message{
		ID:          row.ID,
		SenderID:    row.SenderID,
		RecipientID: row.RecipientID,
		Body:        r.reveal(row.Body),
	}
	if row.ReadAt.Valid {
		value := row.ReadAt.Time
		message.ReadAt = &value
	}
	if row.CreatedAt.Valid {
		message.CreatedAt = row.CreatedAt.Time
	}
	return message, nil
}

func (r *Repository) seal(body string) ([]byte, error) {
	if r.cipher == nil {
		return nil, domainchat.ErrEncryptionUnavailable
	}
	return r.cipher.Seal([]byte(body))
}

func (r *Repository) reveal(sealed []byte) string {
	if len(sealed) == 0 {
		return ""
	}
	if r.cipher == nil {
		return string(sealed)
	}
	plaintext, err := r.cipher.Open(sealed)
	if err != nil {
		return string(sealed)
	}
	return string(plaintext)
}

func (r *Repository) ready() error {
	if r == nil || r.db == nil {
		return domain.ErrUnavailable
	}
	return nil
}
