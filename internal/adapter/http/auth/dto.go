package auth

import (
	"time"

	domainauth "epsgen/internal/domain/auth"
)

type UserView struct {
	ID              int64    `json:"id"`
	Username        string   `json:"username"`
	Roles           []string `json:"roles"`
	Active          bool     `json:"active"`
	Source          string   `json:"source"`
	IsSystem        bool     `json:"is_system"`
	Online          bool     `json:"online,omitempty"`
	AvatarUpdatedAt string   `json:"avatar_updated_at,omitempty"`
	CreatedAt       string   `json:"created_at,omitempty"`
	UpdatedAt       string   `json:"updated_at,omitempty"`
}

type MeResponse struct {
	User UserView `json:"user"`
}

type UsersResponse struct {
	Items []UserView `json:"items"`
	Count int        `json:"count"`
}

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type CreateUserRequest struct {
	Username string   `json:"username"`
	Password string   `json:"password"`
	Roles    []string `json:"roles"`
	Active   *bool    `json:"active,omitempty"`
	Source   string   `json:"source,omitempty"`
}

type SetRolesRequest struct {
	Roles []string `json:"roles"`
}

type ChangeOwnPasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

type SetPasswordRequest struct {
	Password string `json:"password"`
}

type SetActiveRequest struct {
	Active bool `json:"active"`
}

func userView(member domainauth.Member) UserView {
	return UserView{
		ID:              member.ID,
		Username:        member.Username,
		Roles:           member.Roles,
		Active:          member.Active,
		Source:          domainauth.NormalizeSource(member.Source),
		IsSystem:        member.System,
		Online:          member.Online,
		AvatarUpdatedAt: formatOptionalTime(member.AvatarUpdatedAt),
		CreatedAt:       formatOptionalTime(member.CreatedAt),
		UpdatedAt:       formatOptionalTime(member.UpdatedAt),
	}
}

func formatOptionalTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}
