package pgdb

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func testDB(t *testing.T) *sql.DB {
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
	return db
}

func schemaSeq(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var last int64
	if err := db.QueryRow(`SELECT last_value FROM app_users_id_seq`).Scan(&last); err != nil {
		t.Fatalf("read sequence: %v", err)
	}
	return last
}

func TestApplySchemaSkipsUnchangedFile(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	source, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "deploy", "postgres", "init", "001_schema.sql"))
	if err != nil {
		t.Fatalf("read schema source: %v", err)
	}
	path := filepath.Join(t.TempDir(), "001_schema.sql")
	if err := os.WriteFile(path, source, 0o644); err != nil {
		t.Fatalf("write schema copy: %v", err)
	}
	t.Setenv("EPSGEN_SCHEMA_FILE", path)

	if err := ApplySchema(ctx, db); err != nil {
		t.Fatalf("first apply: %v", err)
	}
	afterFirst := schemaSeq(t, db)

	if err := ApplySchema(ctx, db); err != nil {
		t.Fatalf("second apply: %v", err)
	}
	if got := schemaSeq(t, db); got != afterFirst {
		t.Fatalf("sequence advanced on unchanged replay: %d -> %d", afterFirst, got)
	}

	if err := os.WriteFile(path, append(source, []byte("\n-- touch\n")...), 0o644); err != nil {
		t.Fatalf("touch schema copy: %v", err)
	}
	if err := ApplySchema(ctx, db); err != nil {
		t.Fatalf("third apply: %v", err)
	}
	if got := schemaSeq(t, db); got == afterFirst {
		t.Fatalf("sequence did not advance after schema change, replay likely skipped")
	}

	beforeForce := schemaSeq(t, db)
	t.Setenv("EPSGEN_SCHEMA_FORCE_APPLY", "1")
	if err := ApplySchema(ctx, db); err != nil {
		t.Fatalf("forced apply: %v", err)
	}
	if got := schemaSeq(t, db); got == beforeForce {
		t.Fatalf("forced apply did not replay the file")
	}
}
