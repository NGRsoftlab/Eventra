package template

import (
	"context"
	"errors"
	"testing"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "templates")
	return NewRepository(db)
}

func TestTemplatesRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	item, err := repo.Insert(ctx, domaintemplate.Template{
		Name:        "cdr",
		Group:       "billing",
		Description: "запись о звонке",
		Body:        "id={UUID}",
	})
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if item.ID == 0 || item.Description != "запись о звонке" {
		t.Fatalf("inserted template = %+v", item)
	}

	if _, err := repo.Insert(ctx, domaintemplate.Template{
		Name:  "cdr",
		Group: "billing",
		Body:  "id={UUID};ts={NOW}",
	}); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("insert with a taken name = %v", err)
	}

	byName, err := repo.ByName(ctx, "cdr")
	if err != nil {
		t.Fatalf("by name: %v", err)
	}
	if byName.Body != "id={UUID}" {
		t.Fatalf("body did not survive the round trip: %q", byName.Body)
	}
	byID, err := repo.ByID(ctx, item.ID)
	if err != nil {
		t.Fatalf("by id: %v", err)
	}
	if byID.Name != byName.Name {
		t.Fatalf("lookups disagree: %+v vs %+v", byID, byName)
	}
	if _, err := repo.ByName(ctx, "missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing template: %v", err)
	}

	other, err := repo.Insert(ctx, domaintemplate.Template{
		Name:  "sms",
		Group: "messaging",
		Body:  "text={WORD}",
	})
	if err != nil {
		t.Fatalf("insert second template: %v", err)
	}

	if _, err := repo.Update(ctx, other.ID, domaintemplate.Template{
		Name:  "cdr",
		Group: "messaging",
		Body:  "text={WORD}",
	}); err == nil {
		t.Fatal("expected a rename onto a taken name to fail")
	}

	updated, err := repo.Update(ctx, other.ID, domaintemplate.Template{
		Name:        "sms-2",
		Group:       "messaging",
		Description: "смс через smpp",
		Body:        "text={WORD};id={UUID}",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "sms-2" || updated.Description != "смс через smpp" {
		t.Fatalf("updated template = %+v", updated)
	}

	summaries, err := repo.Summaries(ctx)
	if err != nil {
		t.Fatalf("summaries: %v", err)
	}
	if len(summaries) != 2 || summaries[0].Group != "billing" {
		t.Fatalf("summaries = %+v", summaries)
	}
	if summaries[1].Description != "смс через smpp" {
		t.Fatalf("description is lost in summaries: %+v", summaries[1])
	}

	all, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(all) != 2 || all[0].Body == "" {
		t.Fatalf("listed templates = %+v", all)
	}

	if err := repo.Delete(ctx, item.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := repo.Delete(ctx, item.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestTemplateKindDefaultsAndSurvivesUpdate(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	event, err := repo.Insert(ctx, domaintemplate.Template{Name: "login", Group: "auth", Body: "ok"})
	if err != nil || event.Kind != domaintemplate.KindEvent {
		t.Fatalf("insert without kind = %+v, %v", event, err)
	}
	traffic, err := repo.Insert(ctx, domaintemplate.Template{Name: "pop3", Group: "mail", Kind: domaintemplate.KindTraffic, Body: "@app: raw"})
	if err != nil || traffic.Kind != domaintemplate.KindTraffic {
		t.Fatalf("insert traffic = %+v, %v", traffic, err)
	}

	updated, err := repo.Update(ctx, traffic.ID, domaintemplate.Template{Name: "pop3", Group: "mail", Body: "@app: raw\n>>>\nQUIT"})
	if err != nil || updated.Kind != domaintemplate.KindTraffic {
		t.Fatalf("update without kind must keep it: %+v, %v", updated, err)
	}
	updated, err = repo.Update(ctx, traffic.ID, domaintemplate.Template{Name: "pop3", Group: "mail", Kind: domaintemplate.KindEvent, Body: "x"})
	if err != nil || updated.Kind != domaintemplate.KindEvent {
		t.Fatalf("update with kind = %+v, %v", updated, err)
	}

	summaries, err := repo.Summaries(ctx)
	if err != nil || len(summaries) != 2 || summaries[0].Kind == "" || summaries[1].Kind == "" {
		t.Fatalf("summaries = %+v, %v", summaries, err)
	}
}
