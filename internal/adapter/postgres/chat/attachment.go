package chat

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/lib/pq"

	"epsgen/internal/domain"
	domainchat "epsgen/internal/domain/chat"
)

const attachmentColumns = `id, sender_id, COALESCE(recipient_id, 0), COALESCE(message_id, 0), kind, mime, name, size,
digest, width, height, preview_mime, preview_size, preview_digest, preview_width, preview_height, created_at`

func (r *Repository) InsertAttachment(ctx context.Context, item domainchat.Attachment) (domainchat.Attachment, error) {
	if err := r.ready(); err != nil {
		return domainchat.Attachment{}, err
	}
	sealed, err := r.seal(item.Name)
	if err != nil {
		return domainchat.Attachment{}, domain.Internal(err)
	}
	row := r.db.QueryRowContext(ctx, `
INSERT INTO chat_attachments (sender_id, kind, mime, name, size, digest, width, height,
                             preview_mime, preview_size, preview_digest, preview_width, preview_height)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING `+attachmentColumns+`
`, item.SenderID, item.Kind, item.MIME, sealed, item.Size, item.Digest, item.Width, item.Height,
		item.PreviewMIME, item.PreviewSize, item.PreviewDigest, item.PreviewWidth, item.PreviewHeight)
	return r.scanAttachment(row)
}

func (r *Repository) Attachment(ctx context.Context, id int64) (domainchat.Attachment, error) {
	if err := r.ready(); err != nil {
		return domainchat.Attachment{}, err
	}
	row := r.db.QueryRowContext(ctx, `SELECT `+attachmentColumns+` FROM chat_attachments WHERE id = $1`, id)
	return r.scanAttachment(row)
}

func (r *Repository) PendingAttachments(ctx context.Context, senderID int64, ids []int64) ([]domainchat.Attachment, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []domainchat.Attachment{}, nil
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+attachmentColumns+`
FROM chat_attachments
WHERE sender_id = $1 AND id = ANY($2) AND message_id IS NULL
ORDER BY id
`, senderID, pq.Array(ids))
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	return r.scanAttachments(rows)
}

func (r *Repository) UsedBytes(ctx context.Context, senderID int64) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	var used int64
	err := r.db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(size + preview_size), 0)
FROM chat_attachments
WHERE sender_id = $1
`, senderID).Scan(&used)
	if err != nil {
		return 0, domain.Internal(err)
	}
	return used, nil
}

func (r *Repository) DeletePendingBefore(ctx context.Context, before time.Time) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `
DELETE FROM chat_attachments
WHERE message_id IS NULL AND created_at < $1
`, before)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func (r *Repository) DeletePending(ctx context.Context, id int64, senderID int64) (int64, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	result, err := r.db.ExecContext(ctx, `
DELETE FROM chat_attachments
WHERE id = $1 AND sender_id = $2 AND message_id IS NULL
`, id, senderID)
	if err != nil {
		return 0, domain.Internal(err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, domain.Internal(err)
	}
	return affected, nil
}

func (r *Repository) Digests(ctx context.Context) ([]string, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT digest FROM chat_attachments
UNION
SELECT preview_digest FROM chat_attachments WHERE preview_digest <> ''
`)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	digests := []string{}
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			return nil, domain.Internal(err)
		}
		digests = append(digests, digest)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return digests, nil
}

func (r *Repository) loadAttachments(ctx context.Context, messages []domainchat.Message) error {
	if len(messages) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(messages))
	positions := make(map[int64]int, len(messages))
	for index, message := range messages {
		ids = append(ids, message.ID)
		positions[message.ID] = index
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+attachmentColumns+`
FROM chat_attachments
WHERE message_id = ANY($1)
ORDER BY id
`, pq.Array(ids))
	if err != nil {
		return domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		item, err := r.scanAttachment(rows)
		if err != nil {
			return err
		}
		if index, ok := positions[item.MessageID]; ok {
			messages[index].Attachments = append(messages[index].Attachments, item)
		}
	}
	if err := rows.Err(); err != nil {
		return domain.Internal(err)
	}
	return nil
}

func (r *Repository) scanAttachments(rows *sql.Rows) ([]domainchat.Attachment, error) {
	items := []domainchat.Attachment{}
	for rows.Next() {
		item, err := r.scanAttachment(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, domain.Internal(err)
	}
	return items, nil
}

func (r *Repository) scanAttachment(source scanner) (domainchat.Attachment, error) {
	var (
		item domainchat.Attachment
		name []byte
	)
	err := source.Scan(&item.ID, &item.SenderID, &item.RecipientID, &item.MessageID, &item.Kind, &item.MIME, &name,
		&item.Size, &item.Digest, &item.Width, &item.Height, &item.PreviewMIME, &item.PreviewSize,
		&item.PreviewDigest, &item.PreviewWidth, &item.PreviewHeight, &item.CreatedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domainchat.Attachment{}, domainchat.ErrAttachmentNotFound
	case err != nil:
		return domainchat.Attachment{}, domain.Internal(err)
	}
	item.Name = r.reveal(name)
	return item, nil
}
