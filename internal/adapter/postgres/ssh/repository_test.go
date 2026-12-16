package ssh

import (
	"context"
	"errors"
	"testing"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/sshclient"
)

func testRepository(t *testing.T) (*Repository, int64, int64) {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "ssh_known_hosts", "ssh_hosts")
	owner := pgtest.User(t, db, "ssh-owner")
	stranger := pgtest.User(t, db, "ssh-stranger")
	return NewRepository(db, pgtest.PlainCipher{}), owner, stranger
}

func TestHostsAreScopedToTheirOwner(t *testing.T) {
	repo, owner, stranger := testRepository(t)
	ctx := context.Background()

	if err := repo.Ready(); err != nil {
		t.Fatalf("ready: %v", err)
	}

	password := "s3cret"
	host, err := repo.InsertHost(ctx, domainssh.Host{
		OwnerID:  owner,
		Name:     "bastion",
		Host:     "10.0.0.1",
		Port:     22,
		Username: "deploy",
		Password: &password,
	})
	if err != nil {
		t.Fatalf("insert host: %v", err)
	}
	if host.ID == 0 || !host.HasSecret || host.Password != nil {
		t.Fatalf("inserted host must report the secret without returning it: %+v", host)
	}

	second, err := repo.InsertHost(ctx, domainssh.Host{
		OwnerID:  owner,
		Name:     "db",
		Host:     "10.0.0.2",
		Port:     2222,
		Username: "postgres",
	})
	if err != nil {
		t.Fatalf("insert second host: %v", err)
	}
	if second.SortOrder != host.SortOrder+1 {
		t.Fatalf("sort order should follow the previous host: %d then %d", host.SortOrder, second.SortOrder)
	}
	if second.HasSecret {
		t.Fatalf("a host without a password must not report a secret: %+v", second)
	}

	mine, err := repo.ListHosts(ctx, owner)
	if err != nil {
		t.Fatalf("list hosts: %v", err)
	}
	if len(mine) != 2 {
		t.Fatalf("listed hosts = %d", len(mine))
	}
	theirs, err := repo.ListHosts(ctx, stranger)
	if err != nil {
		t.Fatalf("list other hosts: %v", err)
	}
	if len(theirs) != 0 {
		t.Fatalf("hosts leaked across owners: %+v", theirs)
	}
	if _, err := repo.Host(ctx, stranger, host.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a stranger must not read the host: %v", err)
	}

	target, loaded, err := repo.Target(ctx, owner, host.ID)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if target.Password != password || target.Host != "10.0.0.1" || target.Port != 22 {
		t.Fatalf("target = %+v", target)
	}
	if loaded.Username != "deploy" {
		t.Fatalf("loaded host = %+v", loaded)
	}
	if _, _, err := repo.Target(ctx, owner, second.ID); !errors.Is(err, domainssh.ErrPasswordMissing) {
		t.Fatalf("a host without a password: %v", err)
	}

	renamed, err := repo.UpdateHost(ctx, owner, host.ID, domainssh.Host{
		Name:     "bastion-2",
		Host:     "10.0.0.9",
		Port:     22,
		Username: "root",
	})
	if err != nil {
		t.Fatalf("update host: %v", err)
	}
	if renamed.Name != "bastion-2" || renamed.Username != "root" || !renamed.HasSecret {
		t.Fatalf("an update without a password must keep the stored one: %+v", renamed)
	}
	kept, _, err := repo.Target(ctx, owner, host.ID)
	if err != nil {
		t.Fatalf("target after update: %v", err)
	}
	if kept.Password != password {
		t.Fatalf("stored password was replaced: %q", kept.Password)
	}

	if _, err := repo.UpdateHost(ctx, stranger, host.ID, domainssh.Host{Name: "x", Host: "y", Port: 22, Username: "z"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a stranger must not update the host: %v", err)
	}
	if err := repo.DeleteHost(ctx, stranger, host.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a stranger must not delete the host: %v", err)
	}
	if err := repo.DeleteHost(ctx, owner, host.ID); err != nil {
		t.Fatalf("delete host: %v", err)
	}
	if err := repo.DeleteHost(ctx, owner, host.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestKnownHostsArePinnedOncePerOwner(t *testing.T) {
	repo, owner, _ := testRepository(t)
	ctx := context.Background()
	other := pgtest.User(t, repo.db, "ssh-stranger")

	if _, err := repo.GetKnownHost(ctx, owner, "10.0.0.1", 22); !errors.Is(err, sshclient.ErrKnownHostNotFound) {
		t.Fatalf("unpinned host: %v", err)
	}

	pinned, err := repo.PinKnownHost(ctx, sshclient.KnownHost{
		OwnerID:     owner,
		Host:        "10.0.0.1",
		Port:        22,
		KeyType:     "ssh-ed25519",
		Fingerprint: "SHA256:abc",
	})
	if err != nil {
		t.Fatalf("pin: %v", err)
	}
	if pinned.ID == 0 || pinned.Fingerprint != "SHA256:abc" {
		t.Fatalf("pinned host = %+v", pinned)
	}

	if _, err := repo.PinKnownHost(ctx, sshclient.KnownHost{
		OwnerID:     owner,
		Host:        "10.0.0.1",
		Port:        22,
		KeyType:     "ssh-ed25519",
		Fingerprint: "SHA256:other",
	}); !errors.Is(err, sshclient.ErrKnownHostExists) {
		t.Fatalf("expected the pin to be rejected, got %v", err)
	}

	if _, err := repo.PinKnownHost(ctx, sshclient.KnownHost{
		OwnerID:     other,
		Host:        "10.0.0.1",
		Port:        22,
		KeyType:     "ssh-ed25519",
		Fingerprint: "SHA256:stranger",
	}); err != nil {
		t.Fatalf("another owner must pin the same endpoint independently: %v", err)
	}

	found, err := repo.GetKnownHost(ctx, owner, "10.0.0.1", 22)
	if err != nil {
		t.Fatalf("get known host: %v", err)
	}
	if found.Fingerprint != "SHA256:abc" {
		t.Fatalf("known host = %+v", found)
	}

	items, err := repo.ListKnownHosts(ctx, owner)
	if err != nil {
		t.Fatalf("list known hosts: %v", err)
	}
	if len(items) != 1 || items[0].OwnerID != owner {
		t.Fatalf("listed known hosts = %+v", items)
	}

	if err := repo.DeleteKnownHost(ctx, other, items[0].ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a stranger was allowed to unpin: %v", err)
	}
	if err := repo.DeleteKnownHost(ctx, owner, items[0].ID); err != nil {
		t.Fatalf("forget known host: %v", err)
	}
	if err := repo.DeleteKnownHost(ctx, owner, items[0].ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second forget: %v", err)
	}
	if _, err := repo.GetKnownHost(ctx, owner, "10.0.0.1", 22); !errors.Is(err, sshclient.ErrKnownHostNotFound) {
		t.Fatalf("host is still pinned: %v", err)
	}
}
