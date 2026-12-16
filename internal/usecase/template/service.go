package template

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"time"

	"epsgen/internal/config"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/protocol"
	"epsgen/internal/render"
)

const pcapServer = "192.0.2.10:80"

type Page struct {
	Items  []domaintemplate.Summary
	Count  int
	Limit  int
	Offset int
	Total  int
}

type Service struct {
	repo      domaintemplate.Repository
	overrides domaintemplate.Overrides
	audit     audit.Recorder
}

func New(repo domaintemplate.Repository, overrides domaintemplate.Overrides, recorder audit.Recorder) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{repo: repo, overrides: overrides, audit: recorder}
}

func (s *Service) List(ctx context.Context, kind string, group string, limit int, offset int) (Page, error) {
	items, err := s.repo.Summaries(ctx)
	if err != nil {
		return Page{}, err
	}
	items = domaintemplate.Filter(items, kind, group)
	total := len(items)
	items = page(items, limit, offset)
	return Page{Items: items, Count: len(items), Limit: limit, Offset: offset, Total: total}, nil
}

func (s *Service) Get(ctx context.Context, id int64) (domaintemplate.Template, error) {
	return s.repo.ByID(ctx, id)
}

func (s *Service) Create(ctx context.Context, item domaintemplate.Template) (domaintemplate.Template, error) {
	saved, err := s.repo.Insert(ctx, item)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "template.create",
			EntityType: "template",
			EntityName: item.Name,
			Details:    map[string]any{"group": item.Group, "kind": item.Kind},
		}, err)
		if errors.Is(err, domain.ErrAlreadyExists) {
			return domaintemplate.Template{}, domaintemplate.NameConflict(item.Name)
		}
		return domaintemplate.Template{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "template.create",
		EntityType: "template",
		EntityID:   strconv.FormatInt(saved.ID, 10),
		EntityName: saved.Name,
		Details:    map[string]any{"group": saved.Group, "kind": saved.Kind},
	})
	return saved, nil
}

func (s *Service) Update(ctx context.Context, id int64, item domaintemplate.Template) (domaintemplate.Template, error) {
	saved, err := s.repo.Update(ctx, id, item)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "template.update",
			EntityType: "template",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: item.Name,
			Details:    map[string]any{"group": item.Group, "kind": item.Kind},
		}, err)
		return domaintemplate.Template{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "template.update",
		EntityType: "template",
		EntityID:   strconv.FormatInt(saved.ID, 10),
		EntityName: saved.Name,
		Details:    map[string]any{"group": saved.Group, "kind": saved.Kind},
	})
	return saved, nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	if err := s.repo.Delete(ctx, id); err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "template.delete",
			EntityType: "template",
			EntityID:   strconv.FormatInt(id, 10),
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "template.delete",
		EntityType: "template",
		EntityID:   strconv.FormatInt(id, 10),
	})
	return nil
}

func (s *Service) Preview(ctx context.Context, body string, asJSON bool) (string, error) {
	if body == "" {
		return "", domaintemplate.ErrBodyRequired
	}
	return s.render(ctx, body, asJSON)
}

func (s *Service) PreviewSaved(ctx context.Context, id int64, asJSON bool) (string, error) {
	item, err := s.repo.ByID(ctx, id)
	if err != nil {
		return "", err
	}
	return s.render(ctx, item.Body, asJSON)
}

func (s *Service) PCAP(ctx context.Context, body string) ([]byte, error) {
	if body == "" {
		return nil, domaintemplate.ErrBodyRequired
	}
	rendered, err := s.render(ctx, body, false)
	if err != nil {
		return nil, err
	}
	target := config.TargetConfig{
		Protocol: "wire",
		Target:   pcapServer,
		Wire:     config.WireConfig{Dialect: config.WireDialectHTTP},
	}
	var out bytes.Buffer
	session := protocol.WireSession{Target: target, Payload: []byte(rendered)}
	if err := protocol.WriteWirePCAP(&out, []protocol.WireSession{session}, nil); err != nil {
		return nil, domain.Invalid("%s", err.Error())
	}
	return out.Bytes(), nil
}

func (s *Service) render(ctx context.Context, body string, asJSON bool) (string, error) {
	compiled, err := s.overrides.Compiled(ctx)
	if err != nil {
		return "", err
	}
	generator := render.NewWithOverrides(time.Now().UnixNano(), compiled)
	if asJSON {
		return generator.RenderJSON(body), nil
	}
	return generator.Render(body), nil
}

func (s *Service) ImportPCAP(_ context.Context, data []byte) (protocol.WireImport, error) {
	if len(data) == 0 {
		return protocol.WireImport{}, domaintemplate.ErrPCAPRequired
	}
	result, err := protocol.ReadWireImport(data)
	if err != nil {
		return protocol.WireImport{}, domaintemplate.InvalidPCAP(err)
	}
	return result, nil
}

func page(items []domaintemplate.Summary, limit int, offset int) []domaintemplate.Summary {
	if offset >= len(items) {
		return []domaintemplate.Summary{}
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}
