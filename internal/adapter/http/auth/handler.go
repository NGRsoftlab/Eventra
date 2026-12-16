package auth

import (
	"context"
	"net/http"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/adapter/http/middleware"
	domainauth "epsgen/internal/domain/auth"
)

type Service interface {
	Login(ctx context.Context, username string, password string) (domainauth.Session, domainauth.Member, error)
	Logout(ctx context.Context, token string)
	Me(ctx context.Context, token string) (domainauth.Member, error)
	List(ctx context.Context) ([]domainauth.Member, error)
	Create(ctx context.Context, username string, password string, roles []string, active *bool,
		source string) (domainauth.Member, error)
	ChangeOwnPassword(ctx context.Context, token string, currentPassword string, newPassword string) (domainauth.Member, error)
	SetPassword(ctx context.Context, id int64, password string) (domainauth.Member, error)
	SetRoles(ctx context.Context, id int64, roles []string) (domainauth.Member, error)
	SetActive(ctx context.Context, id int64, active bool) (domainauth.Member, error)
	Delete(ctx context.Context, id int64) error
}

type Handler struct {
	service    Service
	cookieName string
}

func NewHandler(service Service, cookieName string) *Handler {
	if cookieName == "" {
		cookieName = "epsgen_session"
	}
	return &Handler{service: service, cookieName: cookieName}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/auth/login", h.login)
	mux.HandleFunc("POST /api/auth/logout", h.logout)
	mux.HandleFunc("GET /api/auth/me", h.me)
	mux.HandleFunc("PUT /api/auth/password", h.changeOwnPassword)
	mux.HandleFunc("GET /api/users", h.listUsers)
	mux.HandleFunc("POST /api/users", h.createUser)
	mux.HandleFunc("PUT /api/users/{id}/password", h.setUserPassword)
	mux.HandleFunc("PUT /api/users/{id}/roles", h.setUserRoles)
	mux.HandleFunc("PUT /api/users/{id}/active", h.setUserActive)
	mux.HandleFunc("DELETE /api/users/{id}", h.deleteUser)
}

// @Summary Authenticate and start a session
// @Tags auth
// @Accept json
// @Produce json
// @Param credentials body LoginRequest true "Username and password"
// @Success 200 {object} MeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/auth/login [post]
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	session, member, err := h.service.Login(r.Context(), req.Username, req.Password)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	http.SetCookie(w, h.sessionCookie(session.Token, session.ExpiresAt, r.TLS != nil))
	middleware.MarkActor(r.Context(), member.User)
	httpx.WriteJSON(w, http.StatusOK, MeResponse{User: userView(member)})
}

// @Summary End the current session
// @Tags auth
// @Produce json
// @Success 200 {object} httpx.StatusResponse
// @Router /api/auth/logout [post]
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	h.service.Logout(r.Context(), h.token(r))
	http.SetCookie(w, h.sessionCookie("", time.Unix(0, 0), r.TLS != nil))
	httpx.WriteJSON(w, http.StatusOK, httpx.StatusResponse{Status: "ok"})
}

// @Summary Return the currently authenticated user
// @Tags auth
// @Produce json
// @Success 200 {object} MeResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/auth/me [get]
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	member, err := h.service.Me(r.Context(), h.token(r))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, MeResponse{User: userView(member)})
}

// @Summary Change the current user's password
// @Tags auth
// @Accept json
// @Produce json
// @Param payload body ChangeOwnPasswordRequest true "Current and new password"
// @Success 200 {object} MeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/auth/password [put]
func (h *Handler) changeOwnPassword(w http.ResponseWriter, r *http.Request) {
	var req ChangeOwnPasswordRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	member, err := h.service.ChangeOwnPassword(r.Context(), h.token(r), req.CurrentPassword, req.NewPassword)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, MeResponse{User: userView(member)})
}

// @Summary List application users (admin only)
// @Tags users
// @Produce json
// @Success 200 {object} UsersResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/users [get]
func (h *Handler) listUsers(w http.ResponseWriter, r *http.Request) {
	members, err := h.service.List(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]UserView, 0, len(members))
	for _, member := range members {
		items = append(items, userView(member))
	}
	httpx.WriteJSON(w, http.StatusOK, UsersResponse{Items: items, Count: len(items)})
}

// @Summary Create a new user (admin only)
// @Description Source selects where the password lives: "local" keeps it in the database, "ldap" delegates every sign-in to the directory and ignores the password field.
// @Tags users
// @Accept json
// @Produce json
// @Param user body CreateUserRequest true "User payload"
// @Success 200 {object} MeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/users [post]
func (h *Handler) createUser(w http.ResponseWriter, r *http.Request) {
	var req CreateUserRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	member, err := h.service.Create(r.Context(), req.Username, req.Password, req.Roles, req.Active, req.Source)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, MeResponse{User: userView(member)})
}

// @Summary Reset a user's password (admin only)
// @Tags users
// @Accept json
// @Produce json
// @Param id path int true "User ID"
// @Param payload body SetPasswordRequest true "New password"
// @Success 200 {object} MeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/users/{id}/password [put]
func (h *Handler) setUserPassword(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	var req SetPasswordRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	member, err := h.service.SetPassword(r.Context(), id, req.Password)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, MeResponse{User: userView(member)})
}

// @Summary Replace a user's roles (admin only)
// @Description Roles are additive: the user gets the union of every role's API surface. Mirrors the delete hierarchy, so only the system administrator can change admin accounts, and the system admin row is protected. Changing roles drops the target's sessions.
// @Tags users
// @Accept json
// @Produce json
// @Param id path int true "User ID"
// @Param payload body SetRolesRequest true "Full role set"
// @Success 200 {object} MeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/users/{id}/roles [put]
func (h *Handler) setUserRoles(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	var req SetRolesRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	member, err := h.service.SetRoles(r.Context(), id, req.Roles)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, MeResponse{User: userView(member)})
}

// @Summary Activate or deactivate a user (admin only)
// @Description Mirrors the delete hierarchy: system admin can toggle anyone except itself; regular admins can toggle operators only. A deactivated user keeps their row and audit history but cannot log in.
// @Tags users
// @Accept json
// @Produce json
// @Param id path int true "User ID"
// @Param payload body SetActiveRequest true "Desired active state"
// @Success 200 {object} MeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/users/{id}/active [put]
func (h *Handler) setUserActive(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	var req SetActiveRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	member, err := h.service.SetActive(r.Context(), id, req.Active)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, MeResponse{User: userView(member)})
}

// @Summary Delete a user (admin only)
// @Description System administrator can delete anyone; regular admins can delete operators only. The system admin row and the currently authenticated user are protected.
// @Tags users
// @Produce json
// @Param id path int true "User ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/users/{id} [delete]
func (h *Handler) deleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.Delete(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

func (h *Handler) token(r *http.Request) string {
	cookie, err := r.Cookie(h.cookieName)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func (h *Handler) sessionCookie(value string, expires time.Time, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     h.cookieName,
		Value:    value,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}
