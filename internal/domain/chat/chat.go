package chat

import (
	"time"

	"epsgen/internal/domain"
)

const MaxMessageLen = 4000

const DefaultHistoryLimit = 50

type Message struct {
	ID          int64
	SenderID    int64
	RecipientID int64
	Body        string
	Attachments []Attachment
	ReadAt      *time.Time
	CreatedAt   time.Time
}

func (m Message) Read() bool {
	return m.ReadAt != nil
}

type Conversation struct {
	PartnerID       int64
	PartnerName     string
	PartnerOnline   bool
	PartnerAvatarAt time.Time
	LastMessageID   int64
	LastSenderID    int64
	LastBody        string
	LastAttachment  string
	LastCreatedAt   time.Time
	Unread          int
}

type Participant struct {
	ID       int64
	Username string
	Online   bool
	AvatarAt time.Time
}

type MessageEvent struct {
	Message    Message
	SenderName string
}

type ReadEvent struct {
	ReaderID int64
	ReadAt   time.Time
}

type ClearedEvent struct {
	PartnerID int64
	Deleted   int64
}

var (
	ErrEncryptionUnavailable = domain.New(domain.KindUnavailable, "encryption_not_configured",
		"encryption keyring is not configured, chat is disabled")
	ErrPartnerRequired = domain.Invalid("query parameter 'with' is required")
	ErrSelfMessage     = domain.Invalid("cannot send a message to yourself")
	ErrEmptyBody       = domain.Invalid("message body is required")
)

func TrimBody(body string) string {
	runes := []rune(body)
	if len(runes) > MaxMessageLen {
		return string(runes[:MaxMessageLen])
	}
	return body
}
