package loadjob

import (
	"context"
	"strings"

	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
)

type Catalog interface {
	List(ctx context.Context) ([]domaintemplate.Template, error)
	ByName(ctx context.Context, name string) (domaintemplate.Template, error)
}

type TemplateResolver struct {
	catalog Catalog
}

func NewTemplateResolver(catalog Catalog) *TemplateResolver {
	return &TemplateResolver{catalog: catalog}
}

func (r *TemplateResolver) Resolve(ctx context.Context, cfg *executor.Config) error {
	if strings.TrimSpace(cfg.TemplateBody) != "" {
		return nil
	}
	if strings.TrimSpace(cfg.TemplateName) != "" {
		item, err := r.catalog.ByName(ctx, cfg.TemplateName)
		if err != nil {
			return err
		}
		if !item.Is(domaintemplate.KindEvent) {
			return domaintemplate.WrongKind(item.Name, domaintemplate.KindEvent)
		}
		cfg.TemplateBody = item.Body
		return nil
	}
	if err := r.resolveSources(ctx, cfg); err != nil {
		return err
	}
	return executor.ValidateTemplateInput(executor.EngineInput{
		TemplateBody:    cfg.TemplateBody,
		SourceTemplates: cfg.SourceTemplates,
		Sources:         cfg.Sources,
	})
}

func (r *TemplateResolver) resolveSources(ctx context.Context, cfg *executor.Config) error {
	groups := map[string]string{}
	for index, source := range cfg.Sources {
		kind := sourceTemplateKind(source)
		if strings.TrimSpace(executor.SourceTemplateBody(source)) != "" {
			continue
		}
		if name := executor.SourceTemplateName(source); name != "" {
			item, err := r.catalog.ByName(ctx, name)
			if err != nil {
				return err
			}
			if !item.Is(kind) {
				return domaintemplate.WrongKind(item.Name, kind)
			}
			source.Generation.Template.Name = item.Name
			source = executor.SetSourceTemplateBody(source, item.Body)
			if strings.TrimSpace(source.Generation.Template.Group) == "" {
				source.Generation.Template.Group = item.Group
			}
			cfg.Sources[index] = source
			continue
		}
		if group := executor.SourceTemplateGroup(source); group != "" {
			if _, ok := groups[group]; !ok {
				groups[group] = kind
			}
		}
	}
	if len(groups) == 0 {
		return nil
	}
	templates, err := r.catalog.List(ctx)
	if err != nil {
		return err
	}
	resolved := map[string][]string{}
	for _, item := range templates {
		if kind, ok := groups[item.Group]; !ok || !item.Is(kind) {
			continue
		}
		resolved[item.Group] = append(resolved[item.Group], item.Body)
	}
	missing := []string{}
	for group := range groups {
		if len(resolved[group]) == 0 {
			missing = append(missing, group)
		}
	}
	if len(missing) > 0 {
		return domain.Invalid("no templates found for template_group: %s", strings.Join(missing, ", "))
	}
	cfg.SourceTemplates = resolved
	return nil
}

func sourceTemplateKind(source executor.SourceConfig) string {
	if executor.IsWireSource(source) {
		return domaintemplate.KindTraffic
	}
	return domaintemplate.KindEvent
}

type OverridesSource interface {
	Overrides(ctx context.Context) (map[string]any, error)
}

type OverridesApplier struct {
	source OverridesSource
}

func NewOverridesApplier(source OverridesSource) *OverridesApplier {
	return &OverridesApplier{source: source}
}

func (a *OverridesApplier) Apply(ctx context.Context, cfg executor.Config) (executor.Config, error) {
	if a == nil || a.source == nil {
		return cfg, nil
	}
	overrides, err := a.source.Overrides(ctx)
	if err != nil {
		return cfg, err
	}
	if len(overrides) == 0 {
		return cfg, nil
	}
	for index, source := range cfg.Sources {
		local := source.Generation.FieldOverrides
		if len(local) == 0 {
			source.Generation.FieldOverrides = overrides
			cfg.Sources[index] = source
			continue
		}
		merged := make(map[string]any, len(overrides)+len(local))
		for name, rule := range overrides {
			merged[name] = rule
		}
		for name, value := range local {
			merged[name] = value
		}
		source.Generation.FieldOverrides = merged
		cfg.Sources[index] = source
	}
	return cfg, nil
}
