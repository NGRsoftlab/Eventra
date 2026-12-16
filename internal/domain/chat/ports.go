package chat

import (
	"context"
	"io"
	"time"

	"epsgen/internal/attachmentstore"
	"epsgen/internal/domain/identity"
)

type Repository interface {
	Ready() error
	Insert(ctx context.Context, message Message, attachments []int64) (Message, []Attachment, error)
	History(ctx context.Context, userID int64, partnerID int64, beforeID int64, limit int) ([]Message, error)
	Conversations(ctx context.Context, userID int64) ([]Conversation, error)
	MarkRead(ctx context.Context, readerID int64, partnerID int64) (int64, time.Time, error)
	DeleteConversation(ctx context.Context, userID int64, partnerID int64) (int64, error)

	InsertAttachment(ctx context.Context, item Attachment) (Attachment, error)
	Attachment(ctx context.Context, id int64) (Attachment, error)
	PendingAttachments(ctx context.Context, senderID int64, ids []int64) ([]Attachment, error)
	DeletePending(ctx context.Context, id int64, senderID int64) (int64, error)
	UsedBytes(ctx context.Context, senderID int64) (int64, error)
	DeletePendingBefore(ctx context.Context, before time.Time) (int64, error)
	Digests(ctx context.Context) ([]string, error)
}

type BlobStore interface {
	Ready() error
	Put(reader io.Reader) (attachmentstore.Blob, error)
	Open(digest string) (io.ReadCloser, error)
	Remove(digest string) error
	List() ([]attachmentstore.BlobInfo, error)
	RemoveTempBefore(before time.Time) (int, error)
}

type Directory interface {
	List(ctx context.Context) ([]identity.User, error)
	ByID(ctx context.Context, id int64) (identity.User, error)
}

type Presence interface {
	Online(userID int64) bool
}

type Notifier interface {
	Message(userID int64, event MessageEvent) int
	Read(userID int64, event ReadEvent)
	Cleared(userID int64, event ClearedEvent)
}
