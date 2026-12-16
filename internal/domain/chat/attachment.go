package chat

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/domain"
)

const (
	KindFile  = "file"
	KindImage = "image"

	DefaultMaxFileBytes   = 25 << 20
	DefaultMaxPerMessage  = 5
	DefaultUserQuotaBytes = 512 << 20
	DefaultPendingTTL     = time.Hour

	MinPendingTTL = 5 * time.Minute
	MaxPendingTTL = 24 * time.Hour

	MaxAttachmentNameLen = 180

	PreviewMaxDimension   = 2048
	PreviewThumbSize      = 320
	PreviewRecompressOver = 512 << 10

	AttachmentGracePeriod = time.Hour
)

type Limits struct {
	MaxFileBytes   int64
	MaxPerMessage  int
	UserQuotaBytes int64
	PendingTTL     time.Duration
}

func DefaultLimits() Limits {
	return Limits{
		MaxFileBytes:   DefaultMaxFileBytes,
		MaxPerMessage:  DefaultMaxPerMessage,
		UserQuotaBytes: DefaultUserQuotaBytes,
		PendingTTL:     DefaultPendingTTL,
	}
}

type Attachment struct {
	ID            int64
	SenderID      int64
	RecipientID   int64
	MessageID     int64
	Kind          string
	MIME          string
	Name          string
	Size          int64
	Digest        string
	Width         int
	Height        int
	PreviewMIME   string
	PreviewSize   int64
	PreviewDigest string
	PreviewWidth  int
	PreviewHeight int
	CreatedAt     time.Time
}

func (a Attachment) Image() bool {
	return a.Kind == KindImage
}

func (a Attachment) Pending() bool {
	return a.MessageID == 0
}

func (a Attachment) Bytes() int64 {
	return a.Size + a.PreviewSize
}

func (a Attachment) VisibleTo(userID int64) bool {
	if userID <= 0 {
		return false
	}
	if a.SenderID == userID {
		return true
	}
	return a.MessageID != 0 && a.RecipientID == userID
}

func IsImageMIME(mime string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(mime)), "image/")
}

func CleanName(name string) string {
	name = strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	if index := strings.LastIndex(name, "/"); index >= 0 {
		name = name[index+1:]
	}
	name = strings.Map(func(symbol rune) rune {
		switch {
		case symbol < 32 || symbol == 127:
			return -1
		case symbol == '/' || symbol == '\\':
			return '_'
		default:
			return symbol
		}
	}, name)
	name = strings.TrimSpace(name)
	if name == "." || name == ".." {
		return ""
	}
	runes := []rune(name)
	if len(runes) > MaxAttachmentNameLen {
		name = string(runes[:MaxAttachmentNameLen])
	}
	return name
}

var (
	ErrAttachmentNotFound = domain.New(domain.KindNotFound, "chat_attachment_not_found", "attachment not found")
	ErrAttachmentDenied   = domain.New(domain.KindForbidden, "chat_attachment_forbidden",
		"attachment belongs to another conversation")
	ErrAttachmentUsed = domain.New(domain.KindConflict, "chat_attachment_used",
		"attachment is already attached to a message")
	ErrAttachmentEmpty = domain.Invalid("attachment is empty")
	ErrQuotaExceeded   = domain.New(domain.KindForbidden, "chat_attachment_quota",
		"attachment storage quota is exceeded")
	ErrStorageUnavailable = domain.New(domain.KindUnavailable, "chat_attachment_storage_unavailable",
		"attachment storage is not configured")
	ErrImageUnsupported = domain.New(domain.KindInvalid, "chat_attachment_not_an_image",
		"image could not be processed")
)

func AttachmentTooLarge(limit int64) *domain.Error {
	return domain.New(domain.KindInvalid, "chat_attachment_too_large",
		"attachment exceeds the "+FormatBytes(limit)+" limit")
}

func AttachmentLimitReached(limit int) *domain.Error {
	return domain.New(domain.KindInvalid, "chat_attachment_limit",
		fmt.Sprintf("a message accepts up to %d attachments", limit))
}

func FormatBytes(value int64) string {
	switch {
	case value >= 1<<30:
		return trimZero(float64(value)/float64(1<<30)) + " GiB"
	case value >= 1<<20:
		return trimZero(float64(value)/float64(1<<20)) + " MiB"
	case value >= 1<<10:
		return trimZero(float64(value)/float64(1<<10)) + " KiB"
	default:
		return strconv.FormatInt(value, 10) + " B"
	}
}

func trimZero(value float64) string {
	text := strconv.FormatFloat(value, 'f', 2, 64)
	text = strings.TrimRight(text, "0")
	text = strings.TrimRight(text, ".")
	if text == "" {
		return "0"
	}
	return text
}
