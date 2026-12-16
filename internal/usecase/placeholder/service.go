package placeholder

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sync/singleflight"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainplaceholder "epsgen/internal/domain/placeholder"
	"epsgen/internal/render"
)

type Service struct {
	repo  domainplaceholder.Repository
	audit audit.Recorder

	mu       sync.RWMutex
	loaded   bool
	cached   domainplaceholder.Overrides
	loadings singleflight.Group
}

func New(repo domainplaceholder.Repository, recorder audit.Recorder) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{repo: repo, audit: recorder}
}

func (s *Service) List(ctx context.Context, category string) ([]domainplaceholder.Placeholder, error) {
	items := domainplaceholder.Catalog()
	indexByName := make(map[string]int, len(items))
	for index, item := range items {
		indexByName[item.Name] = index
	}
	rules, err := s.repo.List(ctx)
	if err != nil && !errors.Is(err, domain.ErrUnavailable) {
		return nil, err
	}
	for _, rule := range rules {
		described := rule.Describe()
		if index, ok := indexByName[rule.Name]; ok {
			items[index] = described
			continue
		}
		items = append(items, described)
	}
	category = strings.TrimSpace(category)
	if category == "" {
		return items, nil
	}
	filtered := make([]domainplaceholder.Placeholder, 0, len(items))
	for _, item := range items {
		if strings.EqualFold(item.Category, category) {
			filtered = append(filtered, item)
		}
	}
	return filtered, nil
}

func (s *Service) Preview(_ context.Context, rule domainplaceholder.Rule) (string, error) {
	var parsed any
	if err := json.Unmarshal(rule.Rule, &parsed); err != nil {
		return "", domain.Invalid("rule: %s", err.Error())
	}
	generator := render.NewWithOverrides(nowSeed(), render.CompileOverrides(map[string]any{rule.Name: parsed}))
	return generator.Value(rule.Name), nil
}

func (s *Service) Create(ctx context.Context, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error) {
	created, err := s.repo.Insert(ctx, rule)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "placeholder.create",
			EntityType: "placeholder",
			EntityName: rule.Name,
		}, err)
		return domainplaceholder.Placeholder{}, err
	}
	s.Invalidate()
	s.audit.Record(ctx, audit.Event{
		Action:     "placeholder.create",
		EntityType: "placeholder",
		EntityID:   strconv.FormatInt(created.ID, 10),
		EntityName: created.Name,
		Details:    map[string]any{"category": created.Category},
	})
	return created.Describe(), nil
}

func (s *Service) Update(ctx context.Context, id int64, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error) {
	updated, err := s.repo.Update(ctx, id, rule)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "placeholder.update",
			EntityType: "placeholder",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: rule.Name,
		}, err)
		return domainplaceholder.Placeholder{}, err
	}
	s.Invalidate()
	s.audit.Record(ctx, audit.Event{
		Action:     "placeholder.update",
		EntityType: "placeholder",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Name,
		Details:    map[string]any{"category": updated.Category},
	})
	return updated.Describe(), nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.repo.Delete(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "placeholder.delete",
			EntityType: "placeholder",
			EntityID:   strconv.FormatInt(id, 10),
		}, err)
		return err
	}
	s.Invalidate()
	s.audit.Record(ctx, audit.Event{
		Action:     "placeholder.delete",
		EntityType: "placeholder",
		EntityID:   strconv.FormatInt(id, 10),
	})
	return nil
}

func (s *Service) Overrides(ctx context.Context) (map[string]any, error) {
	overrides, err := s.overrides(ctx)
	return overrides.Parsed, err
}

func (s *Service) Compiled(ctx context.Context) (render.CompiledOverrides, error) {
	overrides, err := s.overrides(ctx)
	return overrides.Compiled, err
}

func (s *Service) Invalidate() {
	s.mu.Lock()
	s.cached = domainplaceholder.Overrides{}
	s.loaded = false
	s.mu.Unlock()
}

func (s *Service) overrides(ctx context.Context) (domainplaceholder.Overrides, error) {
	s.mu.RLock()
	if s.loaded {
		cached := s.cached
		s.mu.RUnlock()
		return cached, nil
	}
	s.mu.RUnlock()

	value, err, _ := s.loadings.Do("placeholder-rules", func() (any, error) {
		s.mu.RLock()
		if s.loaded {
			cached := s.cached
			s.mu.RUnlock()
			return cached, nil
		}
		s.mu.RUnlock()

		rules, err := s.repo.List(ctx)
		if errors.Is(err, domain.ErrUnavailable) {
			return s.store(domainplaceholder.Overrides{Parsed: map[string]any{}}), nil
		}
		if err != nil {
			return domainplaceholder.Overrides{}, err
		}
		overrides, err := domainplaceholder.Compile(rules)
		if err != nil {
			return domainplaceholder.Overrides{}, err
		}
		return s.store(overrides), nil
	})
	if err != nil {
		return domainplaceholder.Overrides{}, err
	}
	return value.(domainplaceholder.Overrides), nil
}

func (s *Service) store(overrides domainplaceholder.Overrides) domainplaceholder.Overrides {
	s.mu.Lock()
	s.cached = overrides
	s.loaded = true
	s.mu.Unlock()
	return overrides
}
