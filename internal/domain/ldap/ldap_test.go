package ldap

import (
	"errors"
	"testing"
	"time"

	"epsgen/internal/domain"
)

func configured() Settings {
	return Settings{
		Enabled:           true,
		Domain:            "TestLDAP.ru",
		Servers:           []Server{{Host: "DC1.testldap.ru", Port: 389}},
		BindDN:            "CN=svc,DC=testldap,DC=ru",
		BindPassword:      "secret",
		UserBase:          "OU=people,DC=testldap,DC=ru",
		UsernameAttribute: "sAMAccountName",
		TLS:               TLSNone,
		ConnectTimeout:    5 * time.Second,
	}
}

func TestValidatedFillsDefaults(t *testing.T) {
	settings := configured()
	settings.UsernameAttribute = ""
	settings.TLS = ""
	settings.ConnectTimeout = 0

	validated, err := settings.Validated()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if validated.UsernameAttribute != DefaultUsernameAttribute {
		t.Fatalf("username attribute = %q", validated.UsernameAttribute)
	}
	if validated.TLS != TLSNone {
		t.Fatalf("tls = %q", validated.TLS)
	}
	if validated.ConnectTimeout != DefaultConnectTimeout {
		t.Fatalf("connect timeout = %s", validated.ConnectTimeout)
	}
	if validated.Domain != "testldap.ru" || validated.Servers[0].Host != "dc1.testldap.ru" {
		t.Fatalf("host names must be lowercased, got %+v", validated)
	}
}

func TestValidatedRequiresEverythingWhenEnabled(t *testing.T) {
	cases := map[string]func(*Settings){
		"servers":       func(s *Settings) { s.Servers = nil },
		"bind_dn":       func(s *Settings) { s.BindDN = "" },
		"bind_password": func(s *Settings) { s.BindPassword = "" },
		"user_base":     func(s *Settings) { s.UserBase = "" },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			settings := configured()
			breakIt(&settings)
			if _, err := settings.Validated(); domain.KindOf(err) != domain.KindInvalid {
				t.Fatalf("missing %s = %v", name, err)
			}
		})
	}
}

func TestValidatedKeepsStoredBindPassword(t *testing.T) {
	settings := configured()
	settings.BindPassword = ""
	settings.HasBindPassword = true

	if _, err := settings.Validated(); err != nil {
		t.Fatalf("a stored password must satisfy validation: %v", err)
	}
}

func TestValidatedAllowsEmptyWhenDisabled(t *testing.T) {
	settings := Defaults()

	validated, err := settings.Validated()
	if err != nil {
		t.Fatalf("disabled settings: %v", err)
	}
	if validated.Configured() {
		t.Fatal("disabled settings must not count as configured")
	}
}

func TestValidatedRejectsBadValues(t *testing.T) {
	settings := configured()
	settings.TLS = "tls13"
	if _, err := settings.Validated(); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("unknown tls mode = %v", err)
	}

	settings = configured()
	settings.UsernameAttribute = "sAM;drop"
	if _, err := settings.Validated(); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("attribute with punctuation = %v", err)
	}

	settings = configured()
	settings.ConnectTimeout = time.Hour
	if _, err := settings.Validated(); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("out of range timeout = %v", err)
	}
}

func TestValidatedDropsDuplicateServers(t *testing.T) {
	settings := configured()
	settings.Servers = []Server{
		{Host: "dc1.testldap.ru", Port: 389},
		{Host: "DC1.testldap.ru", Port: 389},
		{Host: "dc2.testldap.ru"},
		{Host: "   "},
	}

	validated, err := settings.Validated()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if len(validated.Servers) != 2 {
		t.Fatalf("servers = %+v, want two", validated.Servers)
	}
	if validated.Servers[1].Port != DefaultPort {
		t.Fatalf("missing port must fall back to %d, got %d", DefaultPort, validated.Servers[1].Port)
	}
}

func TestLDAPSDefaultsToPort636(t *testing.T) {
	settings := configured()
	settings.TLS = TLSLDAPS
	settings.Servers = []Server{{Host: "dc1.testldap.ru"}}

	validated, err := settings.Validated()
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if validated.Servers[0].Port != DefaultTLSPort {
		t.Fatalf("ldaps port = %d, want %d", validated.Servers[0].Port, DefaultTLSPort)
	}
}

func TestParseServer(t *testing.T) {
	cases := []struct {
		raw  string
		host string
		port int
	}{
		{"dc1.testldap.ru", "dc1.testldap.ru", DefaultPort},
		{"DC1.testldap.ru:3268", "dc1.testldap.ru", 3268},
		{"ldaps://dc1.testldap.ru:636", "dc1.testldap.ru", 636},
		{"ldap://dc1.testldap.ru/", "dc1.testldap.ru", DefaultPort},
	}
	for _, item := range cases {
		server, err := ParseServer(item.raw, DefaultPort)
		if err != nil {
			t.Fatalf("parse %q: %v", item.raw, err)
		}
		if server.Host != item.host || server.Port != item.port {
			t.Fatalf("parse %q = %+v, want %s:%d", item.raw, server, item.host, item.port)
		}
	}

	if _, err := ParseServer("dc1.testldap.ru:port", DefaultPort); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("non numeric port = %v", err)
	}
	if _, err := ParseServer("   ", DefaultPort); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("empty address = %v", err)
	}
}

func TestUserPrincipal(t *testing.T) {
	settings := Settings{Domain: "testldap.ru"}

	if got := settings.UserPrincipal("tester"); got != "tester@testldap.ru" {
		t.Fatalf("principal = %q", got)
	}
	if got := settings.UserPrincipal("tester@other.ru"); got != "tester@other.ru" {
		t.Fatalf("an explicit principal must survive, got %q", got)
	}
	if got := (Settings{}).UserPrincipal("tester"); got != "tester" {
		t.Fatalf("without a domain the login stays as is, got %q", got)
	}
}

func TestErrorsCarryStableKinds(t *testing.T) {
	if !errors.Is(ErrUnreachable, ErrUnreachable) {
		t.Fatal("sentinel comparison is broken")
	}
	if domain.KindOf(ErrUnreachable) != domain.KindUpstream {
		t.Fatalf("unreachable kind = %s", domain.KindOf(ErrUnreachable))
	}
	if domain.KindOf(ErrInvalidCredentials) != domain.KindUnauthorized {
		t.Fatalf("invalid credentials kind = %s", domain.KindOf(ErrInvalidCredentials))
	}
	if domain.KindOf(ErrNotConfigured) != domain.KindUnavailable {
		t.Fatalf("not configured kind = %s", domain.KindOf(ErrNotConfigured))
	}
}
