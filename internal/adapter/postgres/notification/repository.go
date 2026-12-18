package notification

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"epsgen/internal/domain"
	domainnotification "epsgen/internal/domain/notification"
)

const notificationColumns = `id, recipient_user_id, type, title, message, data, created_at, read_at`

type Repository struct {
	db *sql.DB
}

func NewRepository(db *sql.DB) *Repository {
	return &Repository{db: db}
}

func (r *Repository) CreateForAdmins(ctx context.Context, item domainnotification.Notification) ([]domainnotification.Notification, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(item.Data)
	if err != nil {
		return nil, domain.Internal(err)
	}
	rows, err := r.db.QueryContext(ctx, `
INSERT INTO user_notifications (recipient_user_id, type, title, message, data)
SELECT id, $1, $2, $3, $4
FROM app_users
WHERE active AND 'admin' = ANY(roles)
ON CONFLICT DO NOTHING
RETURNING `+notificationColumns,
		item.Type, item.Title, item.Message, data)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	items := []domainnotification.Notification{}
	for rows.Next() {
		item, err := scanNotification(rows)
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

func (r *Repository) List(ctx context.Context, recipientID int64, limit int) ([]domainnotification.Notification, error) {
	if err := r.ready(); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `
SELECT `+notificationColumns+`
FROM user_notifications
WHERE recipient_user_id = $1
ORDER BY id DESC
LIMIT $2
`, recipientID, limit)
	if err != nil {
		return nil, domain.Internal(err)
	}
	defer func() { _ = rows.Close() }()
	items := []domainnotification.Notification{}
	for rows.Next() {
		item, err := scanNotification(rows)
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

func (r *Repository) Unread(ctx context.Context, recipientID int64) (int, error) {
	if err := r.ready(); err != nil {
		return 0, err
	}
	var count int
	if err := r.db.QueryRowContext(ctx, `
SELECT count(*) FROM user_notifications WHERE recipient_user_id = $1 AND read_at IS NULL
`, recipientID).Scan(&count); err != nil {
		return 0, domain.Internal(err)
	}
	return count, nil
}

func (r *Repository) MarkRead(ctx context.Context, recipientID, id int64) (domainnotification.Notification, error) {
	if err := r.ready(); err != nil {
		return domainnotification.Notification{}, err
	}
	row := r.db.QueryRowContext(ctx, `
UPDATE user_notifications
SET read_at = COALESCE(read_at, now())
WHERE id = $1 AND recipient_user_id = $2
RETURNING `+notificationColumns, id, recipientID)
	return scanNotification(row)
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

func scanNotification(source scanner) (domainnotification.Notification, error) {
	var item domainnotification.Notification
	var data []byte
	err := source.Scan(&item.ID, &item.RecipientID, &item.Type, &item.Title, &item.Message, &data, &item.CreatedAt, &item.ReadAt)
	if errors.Is(err, sql.ErrNoRows) {
		return item, domain.ErrNotFound
	}
	if err != nil {
		return item, domain.Internal(err)
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &item.Data); err != nil {
			return item, domain.Internal(err)
		}
	}
	return item, nil
}
