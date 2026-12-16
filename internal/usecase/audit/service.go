package audit

import (
	"context"
	"log"
	"time"

	"epsgen/internal/cleanup"
	domainaudit "epsgen/internal/domain/audit"
)

type Service struct {
	repo domainaudit.Repository
}

func New(repo domainaudit.Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) List(ctx context.Context, filter domainaudit.Filter) (domainaudit.Page, error) {
	if filter.Limit <= 0 {
		filter.Limit = domainaudit.DefaultPageSize
	}
	filter = filter.Normalized()
	items, err := s.repo.List(ctx, filter)
	if err != nil {
		return domainaudit.Page{}, err
	}
	page := domainaudit.Page{Items: items, HasMore: len(items) == filter.Limit}
	if page.HasMore && len(items) > 0 {
		page.NextID = items[len(items)-1].ID
	}
	return page, nil
}

func (s *Service) Summary(ctx context.Context, filter domainaudit.Filter) (domainaudit.Summary, error) {
	return s.repo.Summary(ctx, filter)
}

func (s *Service) Prune(ctx context.Context, retention time.Duration) {
	threshold := time.Now().UTC().Add(-retention)
	deleted, err := s.repo.DeleteOlderThan(ctx, threshold)
	if err != nil {
		log.Printf("api: prune audit events: %v", err)
		return
	}
	if deleted > 0 {
		log.Printf("api: pruned %d audit event(s) older than %s", deleted, threshold.Format(time.RFC3339))
	}
}

func (s *Service) StartCleanup(ctx context.Context, source cleanup.Source) {
	if s == nil {
		return
	}
	cleanup.Start(ctx, source, s.Prune)
}
