package audit

import (
	"context"
	"testing"
	"time"

	domainaudit "epsgen/internal/domain/audit"
)

type memoryRepo struct {
	records []domainaudit.Record
	filter  domainaudit.Filter
}

func (m *memoryRepo) List(_ context.Context, filter domainaudit.Filter) ([]domainaudit.Record, error) {
	m.filter = filter
	result := []domainaudit.Record{}
	for _, record := range m.records {
		if filter.BeforeID > 0 && record.ID >= filter.BeforeID {
			continue
		}
		if filter.Action != "" && record.Action != filter.Action {
			continue
		}
		result = append(result, record)
		if len(result) == filter.Limit {
			break
		}
	}
	return result, nil
}

func (m *memoryRepo) Summary(_ context.Context, _ domainaudit.Filter) (domainaudit.Summary, error) {
	return domainaudit.Summary{Total: int64(len(m.records))}, nil
}

func (m *memoryRepo) DeleteOlderThan(_ context.Context, before time.Time) (int64, error) {
	kept := make([]domainaudit.Record, 0, len(m.records))
	deleted := int64(0)
	for _, record := range m.records {
		if record.CreatedAt.Before(before) {
			deleted++
			continue
		}
		kept = append(kept, record)
	}
	m.records = kept
	return deleted, nil
}

func newRepo() *memoryRepo {
	return &memoryRepo{records: []domainaudit.Record{
		{ID: 5, Action: "user.create"},
		{ID: 4, Action: "user.delete"},
		{ID: 3, Action: "user.create"},
		{ID: 2, Action: "auth.login"},
		{ID: 1, Action: "auth.login"},
	}}
}

func TestListReportsCursorWhenPageIsFull(t *testing.T) {
	service := New(newRepo())

	page, err := service.List(context.Background(), domainaudit.Filter{Limit: 2})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != 2 || !page.HasMore || page.NextID != 4 {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestListStopsPagingOnPartialPage(t *testing.T) {
	service := New(newRepo())

	page, err := service.List(context.Background(), domainaudit.Filter{Limit: 10, Action: "auth.login"})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != 2 || page.HasMore || page.NextID != 0 {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func TestListClampsLimit(t *testing.T) {
	repo := newRepo()
	service := New(repo)

	if _, err := service.List(context.Background(), domainaudit.Filter{Limit: 10000}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.filter.Limit != domainaudit.MaxLimit {
		t.Fatalf("limit = %d, want %d", repo.filter.Limit, domainaudit.MaxLimit)
	}
	if _, err := service.List(context.Background(), domainaudit.Filter{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	if repo.filter.Limit != domainaudit.DefaultPageSize {
		t.Fatalf("limit = %d, want %d", repo.filter.Limit, domainaudit.DefaultPageSize)
	}
}

func TestPruneRemovesRecordsOlderThanRetention(t *testing.T) {
	now := time.Now().UTC()
	repo := &memoryRepo{records: []domainaudit.Record{
		{ID: 1, CreatedAt: now.Add(-10 * 24 * time.Hour)},
		{ID: 2, CreatedAt: now.Add(-8 * 24 * time.Hour)},
		{ID: 3, CreatedAt: now.Add(-time.Hour)},
	}}
	service := New(repo)

	service.Prune(context.Background(), domainaudit.Retention)

	if len(repo.records) != 1 || repo.records[0].ID != 3 {
		t.Fatalf("surviving records = %+v", repo.records)
	}
}
