package apitoken

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNewValidatesNameAndLifetime(t *testing.T) {
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		ttl  int
		want error
	}{
		{"  ", 0, ErrNameRequired},
		{strings.Repeat("я", MaxNameLength+1), 0, ErrNameTooLong},
		{"ci", -1, ErrInvalidTTL},
		{"ci", MaxTTLDays + 1, ErrInvalidTTL},
	}
	for _, item := range cases {
		if _, err := New(1, item.name, item.ttl, now); !errors.Is(err, item.want) {
			t.Fatalf("New(%q, %d) = %v, want %v", item.name, item.ttl, err, item.want)
		}
	}
	forever, err := New(1, " claude ", 0, now)
	if err != nil || forever.Name != "claude" || forever.ExpiresAt != nil {
		t.Fatalf("token without expiry = %+v, %v", forever, err)
	}
	monthly, err := New(1, "ci", 30, now)
	if err != nil || monthly.ExpiresAt == nil || !monthly.ExpiresAt.Equal(now.Add(30*24*time.Hour)) {
		t.Fatalf("token with expiry = %+v, %v", monthly, err)
	}
	if monthly.Expired(now) || !monthly.Expired(now.Add(31*24*time.Hour)) {
		t.Fatal("expiry boundary is wrong")
	}
}

func TestGenerateHashAndHint(t *testing.T) {
	first, err := Generate()
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	second, _ := Generate()
	if first == second || !Plausible(first) || len(first) < 40 {
		t.Fatalf("weak secret %q", first)
	}
	if Hash(first) == Hash(second) || len(Hash(first)) != 64 {
		t.Fatal("hash must be a distinct sha256 hex digest")
	}
	if hint := Hint(first); len(hint) != HintLength || !strings.HasPrefix(first, hint) {
		t.Fatalf("hint %q is not a prefix of the secret", hint)
	}
	if Plausible("epsgen_session") || Plausible(SecretPrefix) {
		t.Fatal("foreign strings must not pass as tokens")
	}
}

func TestNeedsTouch(t *testing.T) {
	now := time.Now()
	if !(Token{}).NeedsTouch(now) {
		t.Fatal("never used token must be touched")
	}
	recent := now.Add(-TouchInterval / 2)
	if (Token{LastUsedAt: &recent}).NeedsTouch(now) {
		t.Fatal("recently used token must not be touched again")
	}
}
