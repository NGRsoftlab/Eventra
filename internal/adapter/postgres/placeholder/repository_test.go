package placeholder

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainplaceholder "epsgen/internal/domain/placeholder"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "placeholder_rules")
	return NewRepository(db)
}

func TestPlaceholderRulesRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	rule, err := domainplaceholder.Validate("MSISDN", json.RawMessage(`{"type":"choice","values":["79001234567","79007654321"]}`))
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	rule.Category = "Telecom"
	rule.Description = "номер абонента"

	stored, err := repo.Insert(ctx, rule)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if stored.ID == 0 || stored.Name != "MSISDN" || stored.Category != "Telecom" {
		t.Fatalf("inserted rule = %+v", stored)
	}

	if _, err := repo.Insert(ctx, rule); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("expected a name conflict, got %v", err)
	}

	items, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("listed rules = %d", len(items))
	}
	var parsed map[string]any
	if err := json.Unmarshal(items[0].Rule, &parsed); err != nil {
		t.Fatalf("rule json did not survive the round trip: %s %v", items[0].Rule, err)
	}
	if parsed["type"] != "choice" {
		t.Fatalf("rule payload = %v", parsed)
	}

	overrides, err := domainplaceholder.Compile(items)
	if err != nil {
		t.Fatalf("compile stored rules: %v", err)
	}
	if _, ok := overrides.Parsed["MSISDN"]; !ok {
		t.Fatalf("compiled overrides = %+v", overrides.Parsed)
	}

	next, err := domainplaceholder.Validate("MSISDN_2", json.RawMessage(`{"type":"template","value":"79000000000"}`))
	if err != nil {
		t.Fatalf("validate second: %v", err)
	}
	updated, err := repo.Update(ctx, stored.ID, next)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != "MSISDN_2" || updated.Category != "" {
		t.Fatalf("updated rule = %+v", updated)
	}

	if err := repo.Delete(ctx, stored.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := repo.Delete(ctx, stored.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}
