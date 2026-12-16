package httpclient

import (
	"context"
	"time"

	"epsgen/internal/domain/identity"
	"epsgen/internal/httpclient"
)

type Repository interface {
	Ready() error
	Profile(ctx context.Context, owner int64) (Profile, error)
	ListRequests(ctx context.Context, owner int64) ([]SavedRequest, error)
	ReplaceRequests(ctx context.Context, owner int64, items []SavedRequest) error
	AppendRequests(ctx context.Context, owner int64, items []SavedRequest) (int, error)
	ReplaceVariables(ctx context.Context, owner int64, items []Variable) error
	History(ctx context.Context, owner int64, limit int) (HistoryPage, error)
	HistoryEntry(ctx context.Context, owner int64, clientID string) (HistoryEntry, error)
	AppendHistory(ctx context.Context, owner int64, entry HistoryEntry, keep int) (HistoryEntry, error)
	DeleteHistoryEntry(ctx context.Context, owner int64, clientID string) error
	ClearHistory(ctx context.Context, owner int64) (int64, error)
	StripResponses(ctx context.Context, owner int64) (int64, error)
	DeleteHistoryOlderThan(ctx context.Context, before time.Time) (int64, error)
	Drafts(ctx context.Context, owner int64) (Drafts, error)
	SaveDrafts(ctx context.Context, owner int64, drafts Drafts) error
	DeleteDraftSlot(ctx context.Context, owner int64, slotKey string) error
}

type Directory interface {
	List(ctx context.Context) ([]identity.User, error)
	ByID(ctx context.Context, id int64) (identity.User, error)
}

type Exchange interface {
	Normalize(request httpclient.Request) (httpclient.Request, error)
	Do(ctx context.Context, request httpclient.Request) (*httpclient.Response, error)
}
