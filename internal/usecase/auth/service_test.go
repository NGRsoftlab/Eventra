package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/memory/sessions"
	"epsgen/internal/adapter/security/password"
	"epsgen/internal/domain"
	domainaudit "epsgen/internal/domain/audit"
	domainauth "epsgen/internal/domain/auth"
	"epsgen/internal/domain/identity"
	domainldap "epsgen/internal/domain/ldap"
)

type memoryAccounts struct {
	users  map[string]domainauth.Account
	nextID int64
}

func newMemoryAccounts(t *testing.T) *memoryAccounts {
	t.Helper()
	hash, err := password.NewHasher().Hash("epsgen")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	store := &memoryAccounts{users: map[string]domainauth.Account{}, nextID: 2}
	store.users["admin"] = domainauth.Account{
		User:         identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true},
		PasswordHash: hash,
	}
	return store
}

func (m *memoryAccounts) ByUsername(_ context.Context, username string) (domainauth.Account, error) {
	account, ok := m.users[username]
	if !ok {
		return domainauth.Account{}, domain.ErrNotFound
	}
	return account, nil
}

func (m *memoryAccounts) List(context.Context) ([]domainauth.Account, error) {
	items := make([]domainauth.Account, 0, len(m.users))
	for _, account := range m.users {
		items = append(items, account)
	}
	return items, nil
}

func (m *memoryAccounts) Create(_ context.Context, account domainauth.Account) (domainauth.Account, error) {
	if _, exists := m.users[account.Username]; exists {
		return domainauth.Account{}, domain.ErrAlreadyExists
	}
	account.ID = m.nextID
	m.nextID++
	account.Roles = domainauth.NormalizeRoles(account.Roles)
	m.users[account.Username] = account
	return account, nil
}

func (m *memoryAccounts) UpdatePassword(_ context.Context, id int64, passwordHash string) (domainauth.Account, error) {
	return m.update(id, func(account *domainauth.Account) { account.PasswordHash = passwordHash })
}

func (m *memoryAccounts) UpdateRoles(_ context.Context, id int64, roles []string) (domainauth.Account, error) {
	return m.update(id, func(account *domainauth.Account) { account.Roles = domainauth.NormalizeRoles(roles) })
}

func (m *memoryAccounts) SetActive(_ context.Context, id int64, active bool) (domainauth.Account, error) {
	return m.update(id, func(account *domainauth.Account) { account.Active = active })
}

func (m *memoryAccounts) Delete(_ context.Context, id int64) (domainauth.Account, error) {
	for username, account := range m.users {
		if account.ID != id {
			continue
		}
		delete(m.users, username)
		return account, nil
	}
	return domainauth.Account{}, domain.ErrNotFound
}

func (m *memoryAccounts) update(id int64, mutate func(*domainauth.Account)) (domainauth.Account, error) {
	for username, account := range m.users {
		if account.ID != id {
			continue
		}
		mutate(&account)
		m.users[username] = account
		return account, nil
	}
	return domainauth.Account{}, domain.ErrNotFound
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

func (r *recordingAudit) count(action string) int {
	total := 0
	for _, event := range r.events {
		if event.Action == action {
			total++
		}
	}
	return total
}

type offlinePresence struct{}

func (offlinePresence) Online(int64) bool { return false }

type disabledDirectory struct{}

func (disabledDirectory) Enabled() bool { return false }

func (disabledDirectory) Authenticate(context.Context, string, string) error {
	return domainldap.ErrNotConfigured
}

type stubDirectory struct {
	enabled  bool
	err      error
	username string
	password string
}

func (s *stubDirectory) Enabled() bool { return s.enabled }

func (s *stubDirectory) Authenticate(_ context.Context, username string, password string) error {
	s.username = username
	s.password = password
	return s.err
}

func newService(t *testing.T) (*Service, *memoryAccounts, *recordingAudit) {
	t.Helper()
	return newServiceWith(t, disabledDirectory{})
}

func newServiceWith(t *testing.T, directory domainauth.Directory) (*Service, *memoryAccounts, *recordingAudit) {
	t.Helper()
	accounts := newMemoryAccounts(t)
	recorder := &recordingAudit{}
	service := New(accounts, sessions.New(), password.NewHasher(), offlinePresence{}, directory, recorder, Options{
		SessionTTL:          time.Hour,
		SystemAdminUsername: "admin",
	})
	return service, accounts, recorder
}

func actorContext(user identity.User) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{User: user})
}

func loginAdmin(t *testing.T, service *Service) domainauth.Session {
	t.Helper()
	session, _, err := service.Login(context.Background(), "admin", "epsgen")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	return session
}

func TestLoginAuditsSuccessAndFailures(t *testing.T) {
	service, _, recorder := newService(t)

	if _, _, err := service.Login(context.Background(), "ghost", "nope"); !errors.Is(err, domainauth.ErrInvalidCredentials) {
		t.Fatalf("unknown user: %v", err)
	}
	loginAdmin(t, service)
	if _, _, err := service.Login(context.Background(), "admin", "wrong"); !errors.Is(err, domainauth.ErrInvalidCredentials) {
		t.Fatalf("bad password: %v", err)
	}

	if got := recorder.count("auth.login"); got != 1 {
		t.Fatalf("auth.login events = %d, want 1", got)
	}
	if got := recorder.count("auth.login.failed"); got != 2 {
		t.Fatalf("auth.login.failed events = %d, want 2", got)
	}
	for _, event := range recorder.events {
		if event.Action != "auth.login.failed" {
			continue
		}
		if reason, _ := event.Details["reason"].(string); reason == "" {
			t.Fatalf("failed login without reason: %+v", event.Details)
		}
	}
}

func TestAuthenticateRejectsExpiredSession(t *testing.T) {
	accounts := newMemoryAccounts(t)
	store := sessions.New()
	service := New(accounts, store, password.NewHasher(), offlinePresence{}, disabledDirectory{}, nil, Options{
		SessionTTL:          -time.Minute,
		SystemAdminUsername: "admin",
	})
	session := loginAdmin(t, service)

	if _, ok := service.Authenticate(session.Token); ok {
		t.Fatal("expired session should not authenticate")
	}
	if _, found := store.Get(session.Token); found {
		t.Fatal("expired session should be dropped")
	}
}

func TestDeactivatedUserCannotLogin(t *testing.T) {
	service, _, _ := newService(t)
	admin := identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true}
	ctx := actorContext(admin)

	victim, err := service.Create(ctx, "victim", "secret", []string{"operator"}, nil, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, _, err := service.Login(context.Background(), "victim", "secret"); err != nil {
		t.Fatalf("login before deactivation: %v", err)
	}
	if _, err := service.SetActive(ctx, victim.ID, false); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if _, _, err := service.Login(context.Background(), "victim", "secret"); !errors.Is(err, domainauth.ErrInvalidCredentials) {
		t.Fatalf("deactivated login: %v", err)
	}
}

func TestDeleteHierarchy(t *testing.T) {
	service, _, _ := newService(t)
	systemAdmin := identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true}
	systemCtx := actorContext(systemAdmin)

	secondAdmin, err := service.Create(systemCtx, "admin2", "secret", []string{domainauth.RoleAdmin}, nil, "")
	if err != nil {
		t.Fatalf("create admin2: %v", err)
	}
	operator, err := service.Create(systemCtx, "operator", "secret", []string{"operator"}, nil, "")
	if err != nil {
		t.Fatalf("create operator: %v", err)
	}
	secondCtx := actorContext(secondAdmin.User)

	if err := service.Delete(systemCtx, systemAdmin.ID); !errors.Is(err, domainauth.ErrSelfDelete) {
		t.Fatalf("self delete: %v", err)
	}
	if err := service.Delete(secondCtx, systemAdmin.ID); !errors.Is(err, domainauth.ErrSystemAdminDelete) {
		t.Fatalf("admin2 deleting system admin: %v", err)
	}
	if err := service.Delete(secondCtx, secondAdmin.ID); !errors.Is(err, domainauth.ErrSelfDelete) {
		t.Fatalf("admin2 deleting itself: %v", err)
	}
	if err := service.Delete(secondCtx, operator.ID); err != nil {
		t.Fatalf("admin2 deleting operator: %v", err)
	}
	if err := service.Delete(systemCtx, secondAdmin.ID); err != nil {
		t.Fatalf("system admin deleting admin2: %v", err)
	}
}

func TestSetActiveHierarchy(t *testing.T) {
	service, _, _ := newService(t)
	systemAdmin := identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true}
	systemCtx := actorContext(systemAdmin)

	secondAdmin, err := service.Create(systemCtx, "admin2", "secret", []string{domainauth.RoleAdmin}, nil, "")
	if err != nil {
		t.Fatalf("create admin2: %v", err)
	}
	operator, err := service.Create(systemCtx, "operator", "secret", []string{"operator"}, nil, "")
	if err != nil {
		t.Fatalf("create operator: %v", err)
	}
	secondCtx := actorContext(secondAdmin.User)

	if _, err := service.SetActive(systemCtx, systemAdmin.ID, false); !errors.Is(err, domainauth.ErrSelfActive) {
		t.Fatalf("system admin toggling itself: %v", err)
	}
	if _, err := service.SetActive(systemCtx, secondAdmin.ID, false); err != nil {
		t.Fatalf("system admin deactivating admin2: %v", err)
	}
	if _, err := service.SetActive(secondCtx, systemAdmin.ID, false); !errors.Is(err, domainauth.ErrSystemAdminActive) {
		t.Fatalf("admin2 toggling system admin: %v", err)
	}
	if _, err := service.SetActive(secondCtx, operator.ID, false); err != nil {
		t.Fatalf("admin2 deactivating operator: %v", err)
	}
}

func TestSetRolesGuardsAdminGrants(t *testing.T) {
	service, _, _ := newService(t)
	systemCtx := actorContext(identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true})

	secondAdmin, err := service.Create(systemCtx, "admin2", "secret", []string{domainauth.RoleAdmin}, nil, "")
	if err != nil {
		t.Fatalf("create admin2: %v", err)
	}
	operator, err := service.Create(systemCtx, "operator", "secret", []string{"operator"}, nil, "")
	if err != nil {
		t.Fatalf("create operator: %v", err)
	}
	secondCtx := actorContext(secondAdmin.User)

	if _, err := service.SetRoles(secondCtx, operator.ID, []string{domainauth.RoleAdmin}); !errors.Is(err, domainauth.ErrAdminGrantProtected) {
		t.Fatalf("admin2 granting admin: %v", err)
	}
	if _, err := service.SetRoles(systemCtx, operator.ID, nil); !errors.Is(err, domainauth.ErrRolesRequired) {
		t.Fatalf("empty roles: %v", err)
	}
	updated, err := service.SetRoles(systemCtx, operator.ID, []string{"postman", "nonsense"})
	if err != nil {
		t.Fatalf("set roles: %v", err)
	}
	if len(updated.Roles) != 1 || updated.Roles[0] != "postman" {
		t.Fatalf("roles = %v", updated.Roles)
	}
}

func TestRolesUpdateDropsSessions(t *testing.T) {
	accounts := newMemoryAccounts(t)
	store := sessions.New()
	service := New(accounts, store, password.NewHasher(), offlinePresence{}, disabledDirectory{}, nil, Options{
		SessionTTL:          time.Hour,
		SystemAdminUsername: "admin",
	})
	systemCtx := actorContext(identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true})
	operator, err := service.Create(systemCtx, "operator", "secret", []string{"operator"}, nil, "")
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	session, _, err := service.Login(context.Background(), "operator", "secret")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if _, err := service.SetRoles(systemCtx, operator.ID, []string{"postman"}); err != nil {
		t.Fatalf("set roles: %v", err)
	}
	if _, ok := service.Authenticate(session.Token); ok {
		t.Fatal("session survived a role change")
	}
}

func TestMeMarksSystemAdmin(t *testing.T) {
	service, _, _ := newService(t)
	session := loginAdmin(t, service)

	member, err := service.Me(context.Background(), session.Token)
	if err != nil {
		t.Fatalf("me: %v", err)
	}
	if !member.System {
		t.Fatalf("expected is_system for the configured admin: %+v", member)
	}
}

func TestChangeOwnPasswordChecksCurrent(t *testing.T) {
	service, _, _ := newService(t)
	session := loginAdmin(t, service)
	ctx := actorContext(session.User())

	if _, err := service.ChangeOwnPassword(ctx, session.Token, "wrong", "next-secret"); !errors.Is(err, domainauth.ErrInvalidCurrentPassword) {
		t.Fatalf("wrong current password: %v", err)
	}
	if _, err := service.ChangeOwnPassword(ctx, session.Token, "epsgen", "next-secret"); err != nil {
		t.Fatalf("change password: %v", err)
	}
	if _, _, err := service.Login(context.Background(), "admin", "next-secret"); err != nil {
		t.Fatalf("login with the new password: %v", err)
	}
}

func TestCreateRejectsDuplicateUsername(t *testing.T) {
	service, _, _ := newService(t)
	ctx := actorContext(identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true})

	_, err := service.Create(ctx, "admin", "secret", []string{"operator"}, nil, "")
	if !errors.Is(err, domainauth.UsernameConflict("admin")) {
		t.Fatalf("duplicate username error = %v", err)
	}
	if domain.KindOf(err) != domain.KindConflict {
		t.Fatalf("duplicate username kind = %s", domain.KindOf(err))
	}
	if _, err := service.Create(ctx, "", "secret", nil, nil, ""); !errors.Is(err, domainauth.ErrCredentialsRequired) {
		t.Fatalf("missing username error = %v", err)
	}
}

func TestOnlyTheSystemAdminReachesPlatformSettings(t *testing.T) {
	service, _, _ := newService(t)

	systemAdmin := identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true}
	otherAdmin := identity.User{ID: 2, Username: "second", Roles: []string{domainauth.RoleAdmin}, Active: true}
	operator := identity.User{ID: 3, Username: "operator", Roles: []string{domainauth.RoleOperator}, Active: true}

	if !service.Allow(systemAdmin, "/api/settings") {
		t.Fatal("the system admin must reach the platform settings")
	}
	if service.Allow(otherAdmin, "/api/settings") {
		t.Fatal("a regular admin must not reach the platform settings")
	}
	if service.Allow(operator, "/api/settings") {
		t.Fatal("an operator must not reach the platform settings")
	}
	if !service.Allow(otherAdmin, "/api/users") {
		t.Fatal("a regular admin still administers users")
	}
}

func createDomainUser(t *testing.T, service *Service, username string) domainauth.Member {
	t.Helper()
	systemCtx := actorContext(identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true})
	member, err := service.Create(systemCtx, username, "", []string{domainauth.RoleOperator}, nil, domainauth.SourceLDAP)
	if err != nil {
		t.Fatalf("create domain user: %v", err)
	}
	if member.Source != domainauth.SourceLDAP {
		t.Fatalf("source = %q, want %q", member.Source, domainauth.SourceLDAP)
	}
	return member
}

func TestCreateDomainUserNeedsNoPassword(t *testing.T) {
	service, accounts, _ := newService(t)

	member := createDomainUser(t, service, "tester@testldap.ru")

	stored := accounts.users[member.Username]
	if stored.PasswordHash != "" {
		t.Fatalf("domain account must not store a password hash, got %q", stored.PasswordHash)
	}
}

func TestCreateRejectsDomainSystemAdmin(t *testing.T) {
	service, _, _ := newService(t)
	systemCtx := actorContext(identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true})

	_, err := service.Create(systemCtx, "admin", "", []string{domainauth.RoleAdmin}, nil, domainauth.SourceLDAP)
	if !errors.Is(err, domainauth.ErrExternalSystemAdmin) {
		t.Fatalf("system admin as a domain account = %v", err)
	}
}

func TestLoginDelegatesDomainAccountToDirectory(t *testing.T) {
	directory := &stubDirectory{enabled: true}
	service, _, recorder := newServiceWith(t, directory)
	createDomainUser(t, service, "tester@testldap.ru")

	session, member, err := service.Login(context.Background(), "tester@testldap.ru", "domain-secret")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if session.Token == "" {
		t.Fatal("domain login must open a session")
	}
	if member.Source != domainauth.SourceLDAP {
		t.Fatalf("member source = %q", member.Source)
	}
	if directory.username != "tester@testldap.ru" || directory.password != "domain-secret" {
		t.Fatalf("directory received %q/%q", directory.username, directory.password)
	}
	if got := recorder.count("auth.login"); got != 1 {
		t.Fatalf("auth.login events = %d, want 1", got)
	}
}

func TestLoginRejectsDomainAccountWhenDirectoryIsOff(t *testing.T) {
	service, _, recorder := newService(t)
	createDomainUser(t, service, "tester@testldap.ru")

	if _, _, err := service.Login(context.Background(), "tester@testldap.ru", "domain-secret"); !errors.Is(err, domainauth.ErrInvalidCredentials) {
		t.Fatalf("login without LDAP = %v", err)
	}
	for _, event := range recorder.events {
		if event.Action != "auth.login.failed" {
			continue
		}
		if reason, _ := event.Details["reason"].(string); reason != "ldap_disabled" {
			t.Fatalf("reason = %q, want ldap_disabled", reason)
		}
	}
}

func TestLoginReportsDirectoryOutage(t *testing.T) {
	directory := &stubDirectory{enabled: true, err: domainldap.ErrUnreachable}
	service, _, _ := newServiceWith(t, directory)
	createDomainUser(t, service, "tester@testldap.ru")

	_, _, err := service.Login(context.Background(), "tester@testldap.ru", "domain-secret")
	if !errors.Is(err, domainldap.ErrUnreachable) {
		t.Fatalf("unreachable directory error = %v", err)
	}
	if domain.KindOf(err) != domain.KindUpstream {
		t.Fatalf("unreachable directory kind = %s, want upstream", domain.KindOf(err))
	}
}

func TestLoginHidesDirectoryCredentialErrors(t *testing.T) {
	directory := &stubDirectory{enabled: true, err: domainldap.ErrInvalidCredentials}
	service, _, _ := newServiceWith(t, directory)
	createDomainUser(t, service, "tester@testldap.ru")

	_, _, err := service.Login(context.Background(), "tester@testldap.ru", "wrong")
	if !errors.Is(err, domainauth.ErrInvalidCredentials) {
		t.Fatalf("rejected credentials error = %v", err)
	}
}

func TestLocalLoginIgnoresTheDirectory(t *testing.T) {
	directory := &stubDirectory{enabled: true, err: domainldap.ErrUnreachable}
	service, _, _ := newServiceWith(t, directory)

	loginAdmin(t, service)

	if directory.username != "" {
		t.Fatalf("local login must not reach the directory, got %q", directory.username)
	}
}

func TestDomainPasswordsStayInTheDirectory(t *testing.T) {
	service, _, _ := newService(t)
	systemCtx := actorContext(identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true})
	member := createDomainUser(t, service, "tester@testldap.ru")

	if _, err := service.SetPassword(systemCtx, member.ID, "secret"); !errors.Is(err, domainauth.ErrExternalPassword) {
		t.Fatalf("admin reset of a domain password = %v", err)
	}

	ownCtx := actorContext(identity.User{ID: member.ID, Username: member.Username, Roles: member.Roles, Active: true})
	if _, err := service.ChangeOwnPassword(ownCtx, "", "old", "new"); !errors.Is(err, domainauth.ErrExternalPassword) {
		t.Fatalf("self change of a domain password = %v", err)
	}
}

func TestSetPasswordHierarchy(t *testing.T) {
	service, accounts, _ := newService(t)
	systemAdmin := identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true}
	systemCtx := actorContext(systemAdmin)

	secondAdmin, err := service.Create(systemCtx, "admin2", "secret", []string{domainauth.RoleAdmin}, nil, "")
	if err != nil {
		t.Fatalf("create admin2: %v", err)
	}
	thirdAdmin, err := service.Create(systemCtx, "admin3", "secret", []string{domainauth.RoleAdmin}, nil, "")
	if err != nil {
		t.Fatalf("create admin3: %v", err)
	}
	operator, err := service.Create(systemCtx, "operator", "secret", []string{"operator"}, nil, "")
	if err != nil {
		t.Fatalf("create operator: %v", err)
	}
	secondCtx := actorContext(secondAdmin.User)

	if _, err := service.SetPassword(systemCtx, systemAdmin.ID, "next"); !errors.Is(err, domainauth.ErrSelfPassword) {
		t.Fatalf("system admin resetting itself: %v", err)
	}
	if _, err := service.SetPassword(secondCtx, secondAdmin.ID, "next"); !errors.Is(err, domainauth.ErrSelfPassword) {
		t.Fatalf("admin2 resetting itself: %v", err)
	}
	if _, err := service.SetPassword(secondCtx, systemAdmin.ID, "next"); !errors.Is(err, domainauth.ErrSystemAdminPassword) {
		t.Fatalf("admin2 resetting the system admin: %v", err)
	}
	if _, err := service.SetPassword(secondCtx, thirdAdmin.ID, "next"); !errors.Is(err, domainauth.ErrAdminTargetProtected) {
		t.Fatalf("admin2 resetting admin3: %v", err)
	}
	if _, err := service.SetPassword(secondCtx, operator.ID, "next"); err != nil {
		t.Fatalf("admin2 resetting an operator: %v", err)
	}
	if _, err := service.SetPassword(systemCtx, thirdAdmin.ID, "next"); err != nil {
		t.Fatalf("system admin resetting admin3: %v", err)
	}

	if hash := accounts.users["admin"].PasswordHash; !password.NewHasher().Compare(hash, "epsgen") {
		t.Fatal("the system admin password must survive every rejected reset")
	}
}

func TestSetPasswordKeepsAuditTrail(t *testing.T) {
	service, _, recorder := newService(t)
	systemCtx := actorContext(identity.User{ID: 1, Username: "admin", Roles: []string{domainauth.RoleAdmin}, Active: true})

	secondAdmin, err := service.Create(systemCtx, "admin2", "secret", []string{domainauth.RoleAdmin}, nil, "")
	if err != nil {
		t.Fatalf("create admin2: %v", err)
	}
	if _, err := service.SetPassword(actorContext(secondAdmin.User), 1, "next"); err == nil {
		t.Fatal("admin2 must not reset the system admin password")
	}

	if got := recorder.count("user.password.set.failed"); got != 1 {
		t.Fatalf("rejected reset events = %d, want 1", got)
	}
	for _, event := range recorder.events {
		if event.Action != "user.password.set.failed" {
			continue
		}
		if reason, _ := event.Details["reason"].(string); reason != "system_admin_protected" {
			t.Fatalf("reason = %q, want system_admin_protected", reason)
		}
	}
}
