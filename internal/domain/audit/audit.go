package audit

import (
	"context"
	"encoding/json"
	"time"
)

const (
	Retention       = 7 * 24 * time.Hour
	CleanupInterval = time.Hour
	DefaultLimit    = 100
	MaxLimit        = 2000
	DefaultPageSize = 200
)

type Event struct {
	Action     string
	EntityType string
	EntityID   string
	EntityName string
	Details    map[string]any
}

type Record struct {
	ID            int64
	ActorUserID   int64
	ActorUsername string
	Action        string
	EntityType    string
	EntityID      string
	EntityName    string
	RemoteAddr    string
	UserAgent     string
	Details       json.RawMessage
	CreatedAt     time.Time
}

type Filter struct {
	Limit       int
	BeforeID    int64
	ActorUserID int64
	Action      string
	EntityType  string
	EntityID    string
	Search      string
	Since       *time.Time
	Until       *time.Time
}

func (f Filter) Normalized() Filter {
	if f.Limit <= 0 {
		f.Limit = DefaultLimit
	}
	if f.Limit > MaxLimit {
		f.Limit = MaxLimit
	}
	return f
}

type Page struct {
	Items   []Record
	HasMore bool
	NextID  int64
}

type Summary struct {
	Total   int64
	Last24h int64
	Failed  int64
	Actors  int64
}

type Recorder interface {
	Record(ctx context.Context, event Event)
	RecordFailure(ctx context.Context, event Event, err error)
}

type Repository interface {
	List(ctx context.Context, filter Filter) ([]Record, error)
	Summary(ctx context.Context, filter Filter) (Summary, error)
	DeleteOlderThan(ctx context.Context, before time.Time) (int64, error)
}

type NoopRecorder struct{}

func (NoopRecorder) Record(context.Context, Event) {}

func (NoopRecorder) RecordFailure(context.Context, Event, error) {}
