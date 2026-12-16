package pgtest

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"epsgen/internal/adapter/postgres/pgdb"
)

type PlainCipher struct{}

func (PlainCipher) Seal(plaintext []byte) ([]byte, error) {
	return plaintext, nil
}

func (PlainCipher) Open(sealed []byte) ([]byte, error) {
	return sealed, nil
}

func DB(t *testing.T) *sql.DB {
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
	return db
}

func User(t *testing.T, db *sql.DB, username string) int64 {
	t.Helper()
	ctx := context.Background()
	_, _ = db.ExecContext(ctx, `DELETE FROM app_users WHERE username = $1`, username)
	var id int64
	err := db.QueryRowContext(ctx, `
INSERT INTO app_users (username, password_hash, roles, active)
VALUES ($1, 'x', ARRAY['operator'], true)
RETURNING id
`, username).Scan(&id)
	if err != nil {
		t.Fatalf("create user %s: %v", username, err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM app_users WHERE id = $1`, id)
	})
	return id
}

func Truncate(t *testing.T, db *sql.DB, tables ...string) {
	t.Helper()
	clean := func() {
		for _, table := range tables {
			if _, err := db.ExecContext(context.Background(), `TRUNCATE `+table+` RESTART IDENTITY CASCADE`); err != nil {
				t.Fatalf("truncate %s: %v", table, err)
			}
		}
	}
	clean()
	t.Cleanup(clean)
}
