package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	domainauth "epsgen/internal/domain/auth"
	"epsgen/internal/domain/identity"
)

type Options struct {
	SessionTTL          time.Duration
	SystemAdminUsername string
}

type Service struct {
	repo      domainauth.Repository
	sessions  domainauth.Sessions
	hasher    domainauth.Hasher
	presence  domainauth.Presence
	directory domainauth.Directory
	audit     audit.Recorder
	options   Options
}

func New(repo domainauth.Repository, sessions domainauth.Sessions, hasher domainauth.Hasher,
	presence domainauth.Presence, directory domainauth.Directory, recorder audit.Recorder,
	options Options) *Service {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	return &Service{repo: repo, sessions: sessions, hasher: hasher, presence: presence,
		directory: directory, audit: recorder, options: options}
}

func (s *Service) Authenticate(token string) (identity.User, bool) {
	if strings.TrimSpace(token) == "" {
		return identity.User{}, false
	}
	session, ok := s.sessions.Get(token)
	if !ok {
		return identity.User{}, false
	}
	if session.Expired(time.Now().UTC()) {
		s.sessions.Delete(token)
		return identity.User{}, false
	}
	return session.User(), true
}

func (s *Service) Allow(user identity.User, path string) bool {
	if domainauth.SystemAdminOnlyPath(path) {
		return s.IsSystemAdmin(user.Username)
	}
	return domainauth.AllowPath(user.Roles, path)
}

func (s *Service) Login(ctx context.Context, username string, password string) (domainauth.Session, domainauth.Member, error) {
	username = strings.TrimSpace(username)
	account, err := s.repo.ByUsername(ctx, username)
	if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrUnavailable) {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "auth.login",
			EntityType: "user",
			EntityName: username,
			Details:    map[string]any{"reason": "unknown_user"},
		}, errors.New("unknown user"))
		return domainauth.Session{}, domainauth.Member{}, domainauth.ErrInvalidCredentials
	}
	if err != nil {
		return domainauth.Session{}, domainauth.Member{}, err
	}
	if !account.Active {
		s.rejectLogin(ctx, account, "inactive")
		return domainauth.Session{}, domainauth.Member{}, domainauth.ErrInvalidCredentials
	}
	if err := s.verify(ctx, account, password); err != nil {
		return domainauth.Session{}, domainauth.Member{}, err
	}
	token, err := newSessionToken()
	if err != nil {
		return domainauth.Session{}, domainauth.Member{}, domain.Internal(err)
	}
	session := domainauth.Session{
		Token:     token,
		Account:   account,
		ExpiresAt: time.Now().UTC().Add(s.options.SessionTTL),
	}
	s.sessions.Save(session)
	s.audit.Record(withActor(ctx, account.User), audit.Event{
		Action:     "auth.login",
		EntityType: "user",
		EntityID:   strconv.FormatInt(account.ID, 10),
		EntityName: account.Username,
	})
	return session, s.member(account), nil
}

func (s *Service) Logout(ctx context.Context, token string) {
	if strings.TrimSpace(token) == "" {
		return
	}
	session, ok := s.sessions.Get(token)
	s.sessions.Delete(token)
	if !ok {
		return
	}
	s.audit.Record(withActor(ctx, session.User()), audit.Event{
		Action:     "auth.logout",
		EntityType: "user",
		EntityID:   strconv.FormatInt(session.Account.ID, 10),
		EntityName: session.Account.Username,
	})
}

func (s *Service) Me(ctx context.Context, token string) (domainauth.Member, error) {
	session, ok := s.sessions.Get(token)
	if !ok {
		if user, found := identity.UserFrom(ctx); found {
			return s.member(domainauth.Account{User: user}), nil
		}
		return domainauth.Member{}, domain.ErrUnauthorized
	}
	if fresh, err := s.repo.ByUsername(ctx, session.Account.Username); err == nil {
		s.sessions.Refresh(token, fresh)
		return s.member(fresh), nil
	}
	return s.member(session.Account), nil
}

func (s *Service) List(ctx context.Context) ([]domainauth.Member, error) {
	accounts, err := s.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	members := make([]domainauth.Member, 0, len(accounts))
	for _, account := range accounts {
		member := s.member(account)
		member.Online = s.online(account.ID)
		members = append(members, member)
	}
	return members, nil
}

func (s *Service) Create(ctx context.Context, username string, password string, roles []string,
	active *bool, source string) (domainauth.Member, error) {
	username = strings.TrimSpace(username)
	source = domainauth.NormalizeSource(source)
	external := source == domainauth.SourceLDAP
	if username == "" || (!external && strings.TrimSpace(password) == "") {
		return domainauth.Member{}, domainauth.ErrCredentialsRequired
	}
	if external && s.IsSystemAdmin(username) {
		return domainauth.Member{}, domainauth.ErrExternalSystemAdmin
	}
	normalized := domainauth.NormalizeRoles(roles)
	enabled := true
	if active != nil {
		enabled = *active
	}
	passwordHash := ""
	if !external {
		hashed, err := s.hasher.Hash(password)
		if err != nil {
			return domainauth.Member{}, domain.Internal(err)
		}
		passwordHash = hashed
	}
	created, err := s.repo.Create(ctx, domainauth.Account{
		User:         identity.User{Username: username, Roles: normalized, Active: enabled},
		PasswordHash: passwordHash,
		Source:       source,
	})
	if errors.Is(err, domain.ErrAlreadyExists) {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.create",
			EntityType: "user",
			EntityName: username,
			Details:    map[string]any{"roles": normalized},
		}, err)
		return domainauth.Member{}, domainauth.UsernameConflict(username)
	}
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.create",
			EntityType: "user",
			EntityName: username,
			Details:    map[string]any{"roles": normalized},
		}, err)
		return domainauth.Member{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "user.create",
		EntityType: "user",
		EntityID:   strconv.FormatInt(created.ID, 10),
		EntityName: created.Username,
		Details:    map[string]any{"roles": created.Roles, "active": created.Active, "source": created.Source},
	})
	return s.member(created), nil
}

func (s *Service) ConfirmPassword(ctx context.Context, password string) error {
	user, ok := identity.UserFrom(ctx)
	if !ok {
		return domain.ErrUnauthorized
	}
	account, err := s.repo.ByUsername(ctx, user.Username)
	if err != nil {
		return err
	}
	if account.External() {
		return domainauth.ErrExternalPassword
	}
	if password == "" || !s.hasher.Compare(account.PasswordHash, password) {
		return domainauth.ErrInvalidCurrentPassword
	}
	return nil
}

func (s *Service) ChangeOwnPassword(ctx context.Context, token string, currentPassword string, newPassword string) (domainauth.Member, error) {
	user, ok := identity.UserFrom(ctx)
	if !ok {
		return domainauth.Member{}, domain.ErrUnauthorized
	}
	if strings.TrimSpace(newPassword) == "" {
		return domainauth.Member{}, domainauth.ErrNewPasswordRequired
	}
	fresh, err := s.repo.ByUsername(ctx, user.Username)
	if err != nil {
		return domainauth.Member{}, err
	}
	if fresh.External() {
		return domainauth.Member{}, domainauth.ErrExternalPassword
	}
	if !s.hasher.Compare(fresh.PasswordHash, currentPassword) {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.password.change",
			EntityType: "user",
			EntityID:   strconv.FormatInt(fresh.ID, 10),
			EntityName: fresh.Username,
			Details:    map[string]any{"reason": "invalid_current_password"},
		}, errors.New("invalid_current_password"))
		return domainauth.Member{}, domainauth.ErrInvalidCurrentPassword
	}
	updated, err := s.updatePassword(ctx, fresh.ID, newPassword)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.password.change",
			EntityType: "user",
			EntityID:   strconv.FormatInt(fresh.ID, 10),
			EntityName: fresh.Username,
		}, err)
		return domainauth.Member{}, err
	}
	s.sessions.Refresh(token, updated)
	s.audit.Record(ctx, audit.Event{
		Action:     "user.password.change",
		EntityType: "user",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Username,
	})
	return s.member(updated), nil
}

func (s *Service) SetPassword(ctx context.Context, id int64, password string) (domainauth.Member, error) {
	if strings.TrimSpace(password) == "" {
		return domainauth.Member{}, domainauth.ErrPasswordRequired
	}
	actor, _ := identity.UserFrom(ctx)
	if actor.ID == id {
		return domainauth.Member{}, domainauth.ErrSelfPassword
	}
	target, err := s.byID(ctx, id)
	if err != nil {
		return domainauth.Member{}, err
	}
	if target.External() {
		return domainauth.Member{}, s.reject(ctx, "user.password.set", target, "external_account", nil,
			domainauth.ErrExternalPassword)
	}
	if s.IsSystemAdmin(target.Username) {
		return domainauth.Member{}, s.reject(ctx, "user.password.set", target, "system_admin_protected", nil,
			domainauth.ErrSystemAdminPassword)
	}
	if target.HasRole(domainauth.RoleAdmin) && !s.IsSystemAdmin(actor.Username) {
		return domainauth.Member{}, s.reject(ctx, "user.password.set", target, "admin_requires_system_admin", nil,
			domainauth.ErrAdminTargetProtected)
	}
	updated, err := s.updatePassword(ctx, id, password)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.password.set",
			EntityType: "user",
			EntityID:   strconv.FormatInt(id, 10),
		}, err)
		return domainauth.Member{}, err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "user.password.set",
		EntityType: "user",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Username,
	})
	return s.member(updated), nil
}

func (s *Service) SetRoles(ctx context.Context, id int64, roles []string) (domainauth.Member, error) {
	if len(roles) == 0 {
		return domainauth.Member{}, domainauth.ErrRolesRequired
	}
	normalized := domainauth.NormalizeRoles(roles)
	actor, _ := identity.UserFrom(ctx)
	if actor.ID == id {
		return domainauth.Member{}, domainauth.ErrSelfRoles
	}
	target, err := s.byID(ctx, id)
	if err != nil {
		return domainauth.Member{}, err
	}
	details := map[string]any{"requested_roles": normalized}
	if s.IsSystemAdmin(target.Username) {
		return domainauth.Member{}, s.reject(ctx, "user.roles.update", target, "system_admin_protected", details, domainauth.ErrSystemAdminRoles)
	}
	if target.HasRole(domainauth.RoleAdmin) && !s.IsSystemAdmin(actor.Username) {
		return domainauth.Member{}, s.reject(ctx, "user.roles.update", target, "admin_requires_system_admin", details, domainauth.ErrAdminTargetProtected)
	}
	if hasRole(normalized, domainauth.RoleAdmin) && !s.IsSystemAdmin(actor.Username) {
		return domainauth.Member{}, s.reject(ctx, "user.roles.update", target, "admin_requires_system_admin", details, domainauth.ErrAdminGrantProtected)
	}
	updated, err := s.repo.UpdateRoles(ctx, id, normalized)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.roles.update",
			EntityType: "user",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: target.Username,
			Details:    details,
		}, err)
		return domainauth.Member{}, err
	}
	s.sessions.DeleteUser(updated.ID)
	s.audit.Record(ctx, audit.Event{
		Action:     "user.roles.update",
		EntityType: "user",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Username,
		Details:    map[string]any{"previous_roles": target.Roles, "roles": updated.Roles},
	})
	return s.member(updated), nil
}

func (s *Service) SetActive(ctx context.Context, id int64, active bool) (domainauth.Member, error) {
	actor, _ := identity.UserFrom(ctx)
	if actor.ID == id {
		return domainauth.Member{}, domainauth.ErrSelfActive
	}
	target, err := s.byID(ctx, id)
	if err != nil {
		return domainauth.Member{}, err
	}
	details := map[string]any{"requested_active": active}
	if s.IsSystemAdmin(target.Username) {
		return domainauth.Member{}, s.reject(ctx, "user.active.update", target, "system_admin_protected", details, domainauth.ErrSystemAdminActive)
	}
	if target.HasRole(domainauth.RoleAdmin) && !s.IsSystemAdmin(actor.Username) {
		return domainauth.Member{}, s.reject(ctx, "user.active.update", target, "admin_requires_system_admin", details, domainauth.ErrAdminTargetProtected)
	}
	updated, err := s.repo.SetActive(ctx, id, active)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.active.update",
			EntityType: "user",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: target.Username,
			Details:    details,
		}, err)
		return domainauth.Member{}, err
	}
	if !updated.Active {
		s.sessions.DeleteUser(updated.ID)
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "user.active.update",
		EntityType: "user",
		EntityID:   strconv.FormatInt(updated.ID, 10),
		EntityName: updated.Username,
		Details:    map[string]any{"previous_active": target.Active, "active": updated.Active},
	})
	return s.member(updated), nil
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	actor, _ := identity.UserFrom(ctx)
	if actor.ID == id {
		return domainauth.ErrSelfDelete
	}
	target, err := s.byID(ctx, id)
	if err != nil {
		return err
	}
	if s.IsSystemAdmin(target.Username) {
		return s.reject(ctx, "user.delete", target, "system_admin_protected", nil, domainauth.ErrSystemAdminDelete)
	}
	if target.HasRole(domainauth.RoleAdmin) && !s.IsSystemAdmin(actor.Username) {
		return s.reject(ctx, "user.delete", target, "admin_requires_system_admin", nil, domainauth.ErrAdminDeleteProtected)
	}
	deleted, err := s.repo.Delete(ctx, id)
	if err != nil {
		s.audit.RecordFailure(ctx, audit.Event{
			Action:     "user.delete",
			EntityType: "user",
			EntityID:   strconv.FormatInt(id, 10),
			EntityName: target.Username,
		}, err)
		return err
	}
	s.audit.Record(ctx, audit.Event{
		Action:     "user.delete",
		EntityType: "user",
		EntityID:   strconv.FormatInt(deleted.ID, 10),
		EntityName: deleted.Username,
		Details:    map[string]any{"roles": deleted.Roles},
	})
	return nil
}

func (s *Service) ByID(ctx context.Context, id int64) (domainauth.Member, error) {
	account, err := s.byID(ctx, id)
	if err != nil {
		return domainauth.Member{}, err
	}
	member := s.member(account)
	member.Online = s.online(account.ID)
	return member, nil
}

func (s *Service) IsSystemAdmin(username string) bool {
	configured := strings.TrimSpace(s.options.SystemAdminUsername)
	if configured == "" {
		return false
	}
	return username == configured
}

func (s *Service) byID(ctx context.Context, id int64) (domainauth.Account, error) {
	accounts, err := s.repo.List(ctx)
	if err != nil {
		return domainauth.Account{}, err
	}
	for _, account := range accounts {
		if account.ID == id {
			return account, nil
		}
	}
	return domainauth.Account{}, domain.ErrNotFound
}

func (s *Service) reject(ctx context.Context, action string, target domainauth.Account, reason string,
	details map[string]any, failure *domain.Error) error {
	merged := map[string]any{"reason": reason}
	for key, value := range details {
		merged[key] = value
	}
	s.audit.RecordFailure(ctx, audit.Event{
		Action:     action,
		EntityType: "user",
		EntityID:   strconv.FormatInt(target.ID, 10),
		EntityName: target.Username,
		Details:    merged,
	}, errors.New(reason))
	return failure
}

func (s *Service) verify(ctx context.Context, account domainauth.Account, password string) error {
	if !account.External() {
		if !s.hasher.Compare(account.PasswordHash, password) {
			s.rejectLogin(ctx, account, "invalid_password")
			return domainauth.ErrInvalidCredentials
		}
		return nil
	}
	if s.directory == nil || !s.directory.Enabled() {
		s.rejectLogin(ctx, account, "ldap_disabled")
		return domainauth.ErrInvalidCredentials
	}
	err := s.directory.Authenticate(ctx, account.Username, password)
	if err == nil {
		return nil
	}
	reason := "ldap_rejected"
	if failure, ok := domain.AsError(err); ok {
		reason = failure.Code
	}
	s.rejectLogin(ctx, account, reason)
	switch domain.KindOf(err) {
	case domain.KindUnauthorized, domain.KindNotFound, domain.KindConflict:
		return domainauth.ErrInvalidCredentials
	default:
		return err
	}
}

func (s *Service) rejectLogin(ctx context.Context, account domainauth.Account, reason string) {
	s.audit.RecordFailure(ctx, audit.Event{
		Action:     "auth.login",
		EntityType: "user",
		EntityID:   strconv.FormatInt(account.ID, 10),
		EntityName: account.Username,
		Details:    map[string]any{"reason": reason, "source": account.Source},
	}, errors.New(reason))
}

func (s *Service) updatePassword(ctx context.Context, id int64, password string) (domainauth.Account, error) {
	passwordHash, err := s.hasher.Hash(password)
	if err != nil {
		return domainauth.Account{}, domain.Internal(err)
	}
	return s.repo.UpdatePassword(ctx, id, passwordHash)
}

func (s *Service) member(account domainauth.Account) domainauth.Member {
	return domainauth.Member{Account: account, System: s.IsSystemAdmin(account.Username)}
}

func (s *Service) online(userID int64) bool {
	if s.presence == nil {
		return false
	}
	return s.presence.Online(userID)
}

func hasRole(roles []string, role string) bool {
	for _, item := range roles {
		if item == role {
			return true
		}
	}
	return false
}

func withActor(ctx context.Context, user identity.User) context.Context {
	actor, _ := identity.ActorFrom(ctx)
	actor.User = user
	return identity.WithActor(ctx, actor)
}

func newSessionToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
