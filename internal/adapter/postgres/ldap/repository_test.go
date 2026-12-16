package ldap

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainldap "epsgen/internal/domain/ldap"
)

func testRepository(t *testing.T) *Repository {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "ldap_settings")
	return NewRepository(db, pgtest.PlainCipher{})
}

func settings() domainldap.Settings {
	return domainldap.Settings{
		Enabled: true,
		Domain:  "testldap.ru",
		Servers: []domainldap.Server{
			{Host: "dc1.testldap.ru", Port: 389},
			{Host: "dc2.testldap.ru", Port: 3268},
		},
		BindDN:            "CN=svc,DC=testldap,DC=ru",
		BindPassword:      "service-secret",
		UserBase:          "OU=people,DC=testldap,DC=ru",
		UsernameAttribute: "sAMAccountName",
		TLS:               domainldap.TLSStartTLS,
		ConnectTimeout:    7 * time.Second,
	}
}

func TestLoadWithoutRowReportsNotFound(t *testing.T) {
	repo := testRepository(t)

	if _, err := repo.Load(context.Background()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("empty settings: %v", err)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	owner := pgtest.User(t, repo.db, "ldap-admin")

	next := settings()
	next.UpdatedBy = "ldap-admin"
	next.UpdatedByUserID = owner

	saved, err := repo.Save(ctx, next)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.UpdatedBy != "ldap-admin" || saved.UpdatedAt.IsZero() {
		t.Fatalf("saved = %+v", saved)
	}

	loaded, err := repo.Load(ctx)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !loaded.Enabled || loaded.Domain != "testldap.ru" {
		t.Fatalf("loaded = %+v", loaded)
	}
	if len(loaded.Servers) != 2 || loaded.Servers[1].Address() != "dc2.testldap.ru:3268" {
		t.Fatalf("loaded servers = %+v", loaded.Servers)
	}
	if loaded.TLS != domainldap.TLSStartTLS || loaded.ConnectTimeout != 7*time.Second {
		t.Fatalf("loaded transport = %s / %s", loaded.TLS, loaded.ConnectTimeout)
	}
	if loaded.BindPassword != "service-secret" || !loaded.HasBindPassword {
		t.Fatalf("bind password did not survive the round trip: %+v", loaded)
	}
}

func TestBindPasswordIsStoredEncrypted(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()

	if _, err := repo.Save(ctx, settings()); err != nil {
		t.Fatalf("save: %v", err)
	}

	var stored []byte
	err := repo.db.QueryRowContext(ctx, `SELECT bind_password_encrypted FROM ldap_settings WHERE id = 1`).Scan(&stored)
	if err != nil {
		t.Fatalf("read column: %v", err)
	}
	if len(stored) == 0 {
		t.Fatal("the bind password column must not be empty")
	}
}

func TestSaveWithoutPasswordKeepsTheStoredOne(t *testing.T) {
	repo := testRepository(t)
	ctx := context.Background()
	if _, err := repo.Save(ctx, settings()); err != nil {
		t.Fatalf("seed save: %v", err)
	}

	next := settings()
	next.BindPassword = ""
	next.UserBase = "OU=staff,DC=testldap,DC=ru"
	saved, err := repo.Save(ctx, next)
	if err != nil {
		t.Fatalf("save without password: %v", err)
	}
	if saved.UserBase != "OU=staff,DC=testldap,DC=ru" {
		t.Fatalf("user base = %q", saved.UserBase)
	}
	if saved.BindPassword != "service-secret" || !saved.HasBindPassword {
		t.Fatalf("an empty password must keep the stored one, got %+v", saved)
	}
}

func TestRepositoryGuardsMissingDependencies(t *testing.T) {
	if err := NewRepository(nil, pgtest.PlainCipher{}).Ready(); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("without a database: %v", err)
	}
	db := pgtest.DB(t)
	if err := NewRepository(db, nil).Ready(); !errors.Is(err, domainldap.ErrEncryptionUnavailable) {
		t.Fatalf("without a cipher: %v", err)
	}
	if _, err := NewRepository(nil, nil).Load(context.Background()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("load without a database: %v", err)
	}
	if _, err := NewRepository(nil, nil).Save(context.Background(), settings()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("save without a database: %v", err)
	}
}
