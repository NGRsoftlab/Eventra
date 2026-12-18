package notification

import "context"

type Repository interface {
	CreateForAdmins(ctx context.Context, item Notification) ([]Notification, error)
	List(ctx context.Context, recipientID int64, limit int) ([]Notification, error)
	Unread(ctx context.Context, recipientID int64) (int, error)
	MarkRead(ctx context.Context, recipientID, id int64) (Notification, error)
}

type Broadcaster interface {
	Send(userID int64, payload []byte) int
}
