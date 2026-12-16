package httpclient

import (
	"encoding/json"
	"time"

	"epsgen/internal/domain"
)

const (
	HistoryLimit       = 50
	HistoryRetention   = 30 * 24 * time.Hour
	HistoryCleanup     = 6 * time.Hour
	MaxVariables       = 500
	MaxDraftSlots      = 100
	MaxShareRequests   = 200
	MaxProfileBytes    = 8 << 20
	MaxDraftsBytes     = 16 << 20
	MaxHistoryBytes    = 32 << 20
	MaxExchangeBytes   = 32 << 20
	ShareDefaultName   = "Без названия"
	BodyEncodingText   = "text"
	BodyEncodingBase64 = "base64"
)

var (
	ErrEncryptionUnavailable = domain.New(domain.KindUnavailable, "encryption_not_configured",
		"encryption keyring is not configured, profile storage is disabled")
	ErrProfileUnavailable = domain.New(domain.KindUnavailable, "profile_unavailable",
		"per-user profile storage requires authentication and a configured database")
	ErrClientIDRequired = domain.Invalid("client_id is required")
	ErrSlotKeyRequired  = domain.Invalid("slot_key is required")
	ErrSummaryRequired  = domain.Invalid("summary is required")
	ErrRequestRequired  = domain.Invalid("request is required")
	ErrTooManyVariables = domain.Invalid("too many variables")
	ErrTooManySlots     = domain.Invalid("too many draft slots")
	ErrShareSelf        = domain.Invalid("cannot share with yourself")
	ErrShareEmpty       = domain.Invalid("pick at least one request to share")
	ErrShareTooMany     = domain.Invalid("too many requests in one share")
	ErrShareRecipient   = domain.Invalid("recipient cannot use the HTTP client")
	ErrShareNothing     = domain.Invalid("none of the requested ids are in your collection")
	ErrRecipientMissing = domain.New(domain.KindNotFound, "not_found", "recipient not found")
)

type SavedRequest struct {
	ClientID  string
	Name      string
	SortOrder int
	Payload   json.RawMessage
}

type Variable struct {
	Name      string
	Value     string
	Enabled   bool
	SortOrder int
}

type Profile struct {
	Requests      []SavedRequest
	Variables     []Variable
	Undecryptable int
}

type HistoryEntry struct {
	ClientID    string
	Summary     json.RawMessage
	Request     json.RawMessage
	Response    json.RawMessage
	HasResponse bool
	BodyDropped bool
	SentAt      time.Time
}

type HistoryPage struct {
	Items         []HistoryEntry
	Undecryptable int
}

type DraftSlot struct {
	SlotKey string
	Payload json.RawMessage
}

type Drafts struct {
	Workspace     json.RawMessage
	Slots         []DraftSlot
	Undecryptable int
}

type ShareTarget struct {
	ID       int64
	Username string
}
