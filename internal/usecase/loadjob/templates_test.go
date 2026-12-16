package loadjob

import (
	"context"
	"errors"
	"testing"

	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
)

func TestTemplateResolverKeepsKindsApart(t *testing.T) {
	catalog := fakeCatalog{
		"login":   {Name: "login", Group: "auth", Kind: domaintemplate.KindEvent, Body: "login ok"},
		"legacy":  {Name: "legacy", Group: "auth", Body: "legacy ok"},
		"smtp":    {Name: "smtp", Group: "auth", Kind: domaintemplate.KindTraffic, Body: "@app: smtp"},
		"tls-cdn": {Name: "tls-cdn", Group: "web", Kind: domaintemplate.KindTraffic, Body: "@app: tls"},
	}
	resolver := NewTemplateResolver(catalog)
	source := func(kind, name, group string) executor.SourceConfig {
		var item executor.SourceConfig
		item.Type = kind
		item.Generation.Template = executor.TemplateConfig{Name: name, Group: group}
		return item
	}

	cfg := executor.Config{Sources: []executor.SourceConfig{source("syslog", "", "auth")}}
	if err := resolver.Resolve(context.Background(), &cfg); err != nil {
		t.Fatalf("Resolve(event group) error = %v", err)
	}
	if pool := cfg.SourceTemplates["auth"]; len(pool) != 2 {
		t.Fatalf("event pool = %q, traffic templates must stay out", pool)
	}

	cfg = executor.Config{Sources: []executor.SourceConfig{source("syslog", "smtp", "")}}
	err := resolver.Resolve(context.Background(), &cfg)
	if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("traffic template on a syslog source: error = %v", err)
	}

	cfg = executor.Config{Sources: []executor.SourceConfig{source("wire", "", "web")}}
	if err := resolver.Resolve(context.Background(), &cfg); err != nil || len(cfg.SourceTemplates["web"]) != 1 {
		t.Fatalf("wire source must use traffic templates: %v, %q", err, cfg.SourceTemplates)
	}

	cfg = executor.Config{Sources: []executor.SourceConfig{source("wire", "login", "")}}
	if err := resolver.Resolve(context.Background(), &cfg); !errors.Is(err, domaintemplate.WrongKind("login", domaintemplate.KindTraffic)) {
		t.Fatalf("event template on a wire source: error = %v", err)
	}
}
