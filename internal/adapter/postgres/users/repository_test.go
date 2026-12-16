package users

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"epsgen/internal/adapter/postgres/pgdb"
	domainauth "epsgen/internal/domain/auth"
	"epsgen/internal/domain/identity"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	url := os.Getenv("EPSGEN_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("EPSGEN_TEST_DATABASE_URL is not set")
	}
	db, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.PingContext(context.Background()); err != nil {
		t.Fatalf("ping: %v", err)
	}
	source, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "deploy", "postgres", "init", "001_schema.sql"))
	if err != nil {
		t.Fatalf("read schema source: %v", err)
	}
	path := filepath.Join(t.TempDir(), "001_schema.sql")
	if err := os.WriteFile(path, source, 0o644); err != nil {
		t.Fatalf("write schema copy: %v", err)
	}
	t.Setenv("EPSGEN_SCHEMA_FILE", path)
	t.Setenv("EPSGEN_SCHEMA_FORCE_APPLY", "1")
	if err := pgdb.ApplySchema(context.Background(), db); err != nil {
		t.Fatalf("apply schema: %v", err)
	}
	return NewRepository(db)
}

func TestUserRolesRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	username := "roles-round-trip"
	t.Cleanup(func() {
		_, _ = repo.db.ExecContext(ctx, `DELETE FROM app_users WHERE username = $1`, username)
	})
	_, _ = repo.db.ExecContext(ctx, `DELETE FROM app_users WHERE username = $1`, username)

	created, err := repo.Create(ctx, domainauth.Account{
		User:         identity.User{Username: username, Roles: []string{"postman", "script"}, Active: true},
		PasswordHash: "x",
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if strings.Join(created.Roles, ",") != "postman,script" {
		t.Fatalf("created roles = %v", created.Roles)
	}

	fetched, err := repo.ByUsername(ctx, username)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if strings.Join(fetched.Roles, ",") != "postman,script" {
		t.Fatalf("fetched roles = %v", fetched.Roles)
	}

	updated, err := repo.UpdateRoles(ctx, created.ID, []string{"operator", "nonsense", "operator"})
	if err != nil {
		t.Fatalf("update roles: %v", err)
	}
	if strings.Join(updated.Roles, ",") != "operator" {
		t.Fatalf("updated roles = %v, want [operator]", updated.Roles)
	}

	empty, err := repo.UpdateRoles(ctx, created.ID, nil)
	if err != nil {
		t.Fatalf("update roles with empty set: %v", err)
	}
	if strings.Join(empty.Roles, ",") != "operator" {
		t.Fatalf("empty role set = %v, want the operator fallback", empty.Roles)
	}

	listed, err := repo.List(ctx)
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	found := false
	for _, item := range listed {
		if item.Username == username {
			found = true
			if len(item.Roles) == 0 {
				t.Fatalf("listed user has no roles: %+v", item)
			}
		}
	}
	if !found {
		t.Fatalf("created user missing from List")
	}
}
