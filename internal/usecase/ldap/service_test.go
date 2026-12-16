package ldap

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainaudit "epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
	domainldap "epsgen/internal/domain/ldap"
)

type memorySettings struct {
	stored  domainldap.Settings
	present bool
	saves   int
}

func (m *memorySettings) Ready() error {
	return nil
}

func (m *memorySettings) Load(context.Context) (domainldap.Settings, error) {
	if !m.present {
		return domainldap.Settings{}, domain.ErrNotFound
	}
	return m.stored, nil
}

func (m *memorySettings) Save(_ context.Context, settings domainldap.Settings) (domainldap.Settings, error) {
	m.saves++
	if settings.BindPassword == "" && m.present {
		settings.BindPassword = m.stored.BindPassword
	}
	settings.HasBindPassword = settings.BindPassword != ""
	settings.UpdatedAt = time.Unix(1700000000, 0).UTC()
	m.stored = settings
	m.present = true
	return settings, nil
}

type stubDirectory struct {
	err      error
	result   domainldap.ProbeResult
	settings domainldap.Settings
	username string
	password string
}

func (s *stubDirectory) Authenticate(_ context.Context, settings domainldap.Settings,
	username string, password string) error {
	s.settings = settings
	s.username = username
	s.password = password
	return s.err
}

func (s *stubDirectory) Probe(_ context.Context, settings domainldap.Settings) (domainldap.ProbeResult, error) {
	s.settings = settings
	return s.result, s.err
}

type recordingAudit struct {
	events []domainaudit.Event
}

func (r *recordingAudit) Record(_ context.Context, event domainaudit.Event) {
	r.events = append(r.events, event)
}

func (r *recordingAudit) RecordFailure(_ context.Context, event domainaudit.Event, err error) {
	if err == nil {
		return
	}
	event.Action += ".failed"
	r.events = append(r.events, event)
}

func workingSettings() domainldap.Settings {
	return domainldap.Settings{
		Enabled:           true,
		Domain:            "testldap.ru",
		Servers:           []domainldap.Server{{Host: "dc1.testldap.ru", Port: 389}},
		BindDN:            "CN=svc,DC=testldap,DC=ru",
		BindPassword:      "service-secret",
		UserBase:          "OU=people,DC=testldap,DC=ru",
		UsernameAttribute: "sAMAccountName",
		TLS:               domainldap.TLSNone,
		ConnectTimeout:    5 * time.Second,
	}
}

func adminContext() context.Context {
	return identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: 1, Username: "admin", Active: true},
	})
}

func TestUpdateStoresAndCachesSettings(t *testing.T) {
	repo := &memorySettings{}
	service := New(repo, &stubDirectory{}, nil)

	saved, err := service.Update(adminContext(), workingSettings())
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if !saved.HasBindPassword {
		t.Fatal("saved settings must report a stored bind password")
	}
	if saved.UpdatedBy != "admin" {
		t.Fatalf("updated_by = %q, want admin", saved.UpdatedBy)
	}
	if !service.Enabled() {
		t.Fatal("configured settings must enable the directory")
	}
	if got := service.Current().UserBase; got != "OU=people,DC=testldap,DC=ru" {
		t.Fatalf("cached user base = %q", got)
	}
}

func TestUpdateKeepsStoredBindPassword(t *testing.T) {
	repo := &memorySettings{}
	service := New(repo, &stubDirectory{}, nil)
	if _, err := service.Update(adminContext(), workingSettings()); err != nil {
		t.Fatalf("seed update: %v", err)
	}

	next := workingSettings()
	next.BindPassword = ""
	next.UserBase = "OU=staff,DC=testldap,DC=ru"
	saved, err := service.Update(adminContext(), next)
	if err != nil {
		t.Fatalf("update without password: %v", err)
	}
	if !saved.HasBindPassword {
		t.Fatal("an empty payload password must keep the stored one")
	}
	if repo.stored.BindPassword != "service-secret" {
		t.Fatalf("stored bind password = %q, want the previous one", repo.stored.BindPassword)
	}
}

func TestUpdateRejectsIncompleteSettings(t *testing.T) {
	service := New(&memorySettings{}, &stubDirectory{}, nil)

	broken := workingSettings()
	broken.Servers = nil
	if _, err := service.Update(adminContext(), broken); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("enabled without servers = %v", err)
	}

	broken = workingSettings()
	broken.UserBase = ""
	if _, err := service.Update(adminContext(), broken); domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("enabled without user base = %v", err)
	}

	if service.Enabled() {
		t.Fatal("rejected settings must not reach the cache")
	}
}

func TestAuditNeverCarriesTheBindPassword(t *testing.T) {
	recorder := &recordingAudit{}
	service := New(&memorySettings{}, &stubDirectory{}, recorder)

	if _, err := service.Update(adminContext(), workingSettings()); err != nil {
		t.Fatalf("update: %v", err)
	}
	if len(recorder.events) == 0 {
		t.Fatal("update must be audited")
	}
	for _, event := range recorder.events {
		for field, value := range event.Details {
			if text, ok := value.(string); ok && text == "service-secret" {
				t.Fatalf("audit detail %q leaked the bind password", field)
			}
		}
	}
}

func TestAuthenticateNeedsConfiguredSettings(t *testing.T) {
	directory := &stubDirectory{}
	service := New(&memorySettings{}, directory, nil)

	if err := service.Authenticate(context.Background(), "tester", "secret"); !errors.Is(err, domainldap.ErrNotConfigured) {
		t.Fatalf("unconfigured authenticate = %v", err)
	}
	if directory.username != "" {
		t.Fatal("unconfigured settings must not reach the directory")
	}
}

func TestAuthenticatePassesCurrentSettings(t *testing.T) {
	directory := &stubDirectory{}
	service := New(&memorySettings{}, directory, nil)
	if _, err := service.Update(adminContext(), workingSettings()); err != nil {
		t.Fatalf("update: %v", err)
	}

	if err := service.Authenticate(context.Background(), "tester", "secret"); err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if directory.username != "tester" || directory.password != "secret" {
		t.Fatalf("directory received %q/%q", directory.username, directory.password)
	}
	if directory.settings.BindPassword != "service-secret" {
		t.Fatal("the directory needs the decrypted bind password")
	}
}

func TestTestProbesWithoutSaving(t *testing.T) {
	repo := &memorySettings{}
	directory := &stubDirectory{result: domainldap.ProbeResult{Server: "dc1.testldap.ru:389", Entries: 3}}
	service := New(repo, directory, nil)

	result, err := service.Test(adminContext(), workingSettings())
	if err != nil {
		t.Fatalf("test: %v", err)
	}
	if result.Entries != 3 || result.Server != "dc1.testldap.ru:389" {
		t.Fatalf("probe result = %+v", result)
	}
	if repo.saves != 0 {
		t.Fatalf("probe must not save settings, saves = %d", repo.saves)
	}
	if service.Enabled() {
		t.Fatal("probe must not enable the directory")
	}
}

func TestLoadAppliesStoredSettings(t *testing.T) {
	repo := &memorySettings{stored: workingSettings(), present: true}
	repo.stored.HasBindPassword = true
	service := New(repo, &stubDirectory{}, nil)

	service.Load(context.Background())

	if !service.Enabled() {
		t.Fatal("stored settings must be applied on load")
	}
}

func TestLoadIgnoresBrokenStoredSettings(t *testing.T) {
	broken := workingSettings()
	broken.Servers = nil
	repo := &memorySettings{stored: broken, present: true}
	service := New(repo, &stubDirectory{}, nil)

	service.Load(context.Background())

	if service.Enabled() {
		t.Fatal("invalid stored settings must leave the directory disabled")
	}
}
