package auth

import (
	"fmt"
	"strings"
	"time"

	"epsgen/internal/domain"
	"epsgen/internal/domain/identity"
)

const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RolePostman  = "postman"
	RoleScript   = "script"
	RoleSSH      = "ssh"
	RoleGitLab   = "gitlab"
)

const (
	SourceLocal = "local"
	SourceLDAP  = "ldap"
)

type Account struct {
	identity.User
	PasswordHash string
	Source       string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (a Account) External() bool {
	return a.Source == SourceLDAP
}

func NormalizeSource(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SourceLDAP:
		return SourceLDAP
	default:
		return SourceLocal
	}
}

type Session struct {
	Token     string
	Account   Account
	ExpiresAt time.Time
}

func (s Session) User() identity.User {
	return s.Account.User
}

func (s Session) Expired(now time.Time) bool {
	return s.ExpiresAt.Before(now)
}

var (
	ErrInvalidCredentials     = domain.New(domain.KindUnauthorized, "invalid_credentials", "invalid username or password")
	ErrInvalidCurrentPassword = domain.New(domain.KindForbidden, "invalid_current_password", "current password is invalid")
	ErrCredentialsRequired    = domain.Invalid("username and password are required")
	ErrPasswordRequired       = domain.Invalid("password is required")
	ErrNewPasswordRequired    = domain.Invalid("new_password is required")
	ErrRolesRequired          = domain.Invalid("roles must not be empty")
	ErrSelfPassword           = Forbidden("change your own password on the profile page, the current one is required")
	ErrSystemAdminPassword    = Forbidden("system administrator password can be changed by its owner only")
	ErrSelfRoles              = Forbidden("cannot change roles of the currently authenticated user")
	ErrSelfActive             = Forbidden("cannot change active flag of the currently authenticated user")
	ErrSelfDelete             = Forbidden("cannot delete the currently authenticated user")
	ErrSystemAdminRoles       = Forbidden("system administrator roles cannot be changed")
	ErrSystemAdminActive      = Forbidden("system administrator active flag cannot be changed")
	ErrSystemAdminDelete      = Forbidden("system administrator cannot be deleted")
	ErrAdminTargetProtected   = Forbidden("only the system administrator can change admin accounts")
	ErrAdminGrantProtected    = Forbidden("only the system administrator can grant the admin role")
	ErrAdminDeleteProtected   = Forbidden("only the system administrator can delete admin accounts")
	ErrExternalPassword       = Forbidden("password of a domain account is managed by the directory")
	ErrExternalSystemAdmin    = domain.Invalid("the system administrator must stay a local account")
	ErrDirectoryDisabled      = domain.New(domain.KindUnavailable, "ldap_disabled",
		"domain accounts require LDAP to be configured")
)

func Forbidden(message string) *domain.Error {
	return domain.New(domain.KindForbidden, "forbidden", message)
}

func UsernameConflict(username string) *domain.Error {
	return domain.New(domain.KindConflict, "username_conflict",
		fmt.Sprintf("user with username %q already exists", username))
}

func NormalizeRoles(roles []string) []string {
	result := make([]string, 0, len(roles))
	seen := map[string]struct{}{}
	for _, role := range roles {
		switch normalized := strings.ToLower(strings.TrimSpace(role)); normalized {
		case RoleAdmin, RoleOperator, RolePostman, RoleScript, RoleSSH, RoleGitLab:
			if _, ok := seen[normalized]; ok {
				continue
			}
			seen[normalized] = struct{}{}
			result = append(result, normalized)
		}
	}
	if len(result) == 0 {
		return []string{RoleOperator}
	}
	return result
}
