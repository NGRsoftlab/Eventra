package audit

import (
	"context"
	"testing"

	"epsgen/internal/adapter/postgres/pgtest"
	domainaudit "epsgen/internal/domain/audit"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "audit_events")
	return New(db)
}

func insertEvent(t *testing.T, repo *Repository, actor, action, entityType, entityName, details string) int64 {
	t.Helper()
	var id int64
	err := repo.db.QueryRowContext(context.Background(), `
INSERT INTO audit_events (actor_username, action, entity_type, entity_name, details)
VALUES ($1, $2, $3, $4, $5::jsonb)
RETURNING id
`, actor, action, entityType, entityName, details).Scan(&id)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	return id
}

func TestListSearchMatchesAcrossFieldsCaseInsensitively(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	insertEvent(t, repo, "alice", "user.create", "user", "bob", `{}`)
	insertEvent(t, repo, "carol", "load_job.start", "load_job", "Smoke 100% done", `{"eps": 50}`)

	cases := []struct {
		search string
		want   int
	}{
		{"ALICE", 1},
		{"user.create", 1},
		{"smoke", 1},
		{`"eps": 50`, 1},
		{"100%", 1},
		{"%", 1},
		{"_", 1},
		{"missing", 0},
	}
	for _, item := range cases {
		records, err := repo.List(ctx, domainaudit.Filter{Search: item.search, Limit: 10})
		if err != nil {
			t.Fatalf("list %q: %v", item.search, err)
		}
		if len(records) != item.want {
			t.Fatalf("search %q matched %d record(s), want %d", item.search, len(records), item.want)
		}
	}
}

func TestListSearchCombinesWithCursor(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	first := insertEvent(t, repo, "alice", "auth.login", "session", "", `{}`)
	second := insertEvent(t, repo, "alice", "auth.logout", "session", "", `{}`)

	records, err := repo.List(ctx, domainaudit.Filter{Search: "alice", BeforeID: second, Limit: 10})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(records) != 1 || records[0].ID != first {
		t.Fatalf("records = %+v, want only the event before the cursor", records)
	}
}

func TestSummaryCountsTheFilteredSet(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	insertEvent(t, repo, "alice", "user.create", "user", "bob", `{}`)
	insertEvent(t, repo, "alice", "user.create.failed", "user", "bob", `{}`)
	insertEvent(t, repo, "carol", "load_job.start", "load_job", "smoke", `{}`)

	summary, err := repo.Summary(ctx, domainaudit.Filter{})
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if summary.Total != 3 || summary.Last24h != 3 || summary.Failed != 1 || summary.Actors != 2 {
		t.Fatalf("summary = %+v", summary)
	}

	summary, err = repo.Summary(ctx, domainaudit.Filter{Search: "alice"})
	if err != nil {
		t.Fatalf("summary with search: %v", err)
	}
	if summary.Total != 2 || summary.Failed != 1 || summary.Actors != 1 {
		t.Fatalf("filtered summary = %+v", summary)
	}
}
