package pgdb

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/lib/pq"
)

const schemaAdvisoryLockKey int64 = 0x6570736765736368

const schemaMigrationsDDL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    name TEXT PRIMARY KEY,
    checksum TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

func Connect(ctx context.Context, databaseURL string) (*sql.DB, error) {
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(30 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	log.Printf("postgres: connected dsn=%s max_open_conns=8 max_idle_conns=4", redactDatabaseURL(databaseURL))
	if err := ApplySchema(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func redactDatabaseURL(databaseURL string) string {
	parsed, err := url.Parse(databaseURL)
	if err != nil || parsed.Host == "" {
		return "(unparsed)"
	}
	if parsed.User != nil {
		if username := parsed.User.Username(); username != "" {
			parsed.User = url.UserPassword(username, "***")
		} else {
			parsed.User = nil
		}
	}
	parsed.RawQuery = ""
	return parsed.String()
}

func schemaFilePath() string {
	if raw := strings.TrimSpace(os.Getenv("EPSGEN_SCHEMA_FILE")); raw != "" {
		return raw
	}
	home := strings.TrimSpace(os.Getenv("EPSGEN_HOME"))
	if home == "" {
		home = "/opt/epsgen"
	}
	return filepath.Join(home, "deploy", "postgres", "init", "001_schema.sql")
}

func schemaForceApply() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("EPSGEN_SCHEMA_FORCE_APPLY"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func ApplySchema(ctx context.Context, db *sql.DB) error {
	path := schemaFilePath()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			log.Printf("postgres: schema file %s not found, skipping runtime schema apply", path)
			return nil
		}
		return fmt.Errorf("read schema file %s: %w", path, err)
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire schema connection: %w", err)
	}
	defer func() { _ = conn.Close() }()

	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, schemaAdvisoryLockKey); err != nil {
		return fmt.Errorf("acquire schema lock: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, schemaAdvisoryLockKey)
	}()

	if _, err := conn.ExecContext(ctx, schemaMigrationsDDL); err != nil {
		return fmt.Errorf("ensure schema_migrations: %w", err)
	}

	name := filepath.Base(path)
	checksum := fmt.Sprintf("%x", sha256.Sum256(data))
	if !schemaForceApply() {
		var applied string
		err := conn.QueryRowContext(ctx, `SELECT checksum FROM schema_migrations WHERE name = $1`, name).Scan(&applied)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		if applied == checksum {
			log.Printf("postgres: schema %s unchanged (%s), skipping apply", name, checksum[:12])
			return nil
		}
	}

	if _, err := conn.ExecContext(ctx, string(data)); err != nil {
		return fmt.Errorf("apply schema %s: %w", path, err)
	}
	if _, err := conn.ExecContext(ctx, `
INSERT INTO schema_migrations (name, checksum, applied_at)
VALUES ($1, $2, now())
ON CONFLICT (name) DO UPDATE SET checksum = EXCLUDED.checksum, applied_at = EXCLUDED.applied_at
`, name, checksum); err != nil {
		return fmt.Errorf("record schema_migrations: %w", err)
	}
	log.Printf("postgres: applied schema from %s (%s)", path, checksum[:12])
	return nil
}
