package auth

import (
	"context"
	"net/http"
	"strings"

	domainauth "epsgen/internal/domain/auth"
	"epsgen/internal/domain/identity"
)

type Sessions interface {
	Authenticate(token string) (identity.User, bool)
	Allow(user identity.User, path string) bool
}

type Tokens interface {
	AuthenticateBearer(ctx context.Context, secret string) (identity.User, bool)
}

type Guard struct {
	sessions   Sessions
	tokens     Tokens
	cookieName string
}

func NewGuard(sessions Sessions, tokens Tokens, cookieName string) *Guard {
	if cookieName == "" {
		cookieName = "epsgen_session"
	}
	return &Guard{sessions: sessions, tokens: tokens, cookieName: cookieName}
}

func (g *Guard) Authenticate(r *http.Request) (identity.User, bool) {
	if domainauth.BearerPath(r.URL.Path) {
		secret, ok := BearerToken(r)
		if !ok || g.tokens == nil {
			return identity.User{}, false
		}
		return g.tokens.AuthenticateBearer(r.Context(), secret)
	}
	cookie, err := r.Cookie(g.cookieName)
	if err != nil || cookie.Value == "" {
		return identity.User{}, false
	}
	return g.sessions.Authenticate(cookie.Value)
}

func (g *Guard) Allow(user identity.User, r *http.Request) bool {
	return g.sessions.Allow(user, r.URL.Path)
}

func PublicPath(r *http.Request) bool {
	return domainauth.PublicPath(r.URL.Path)
}

func Challenge(r *http.Request) string {
	if !domainauth.BearerPath(r.URL.Path) {
		return ""
	}
	if _, ok := BearerToken(r); ok {
		return `Bearer realm="epsgen", error="invalid_token", error_description="the access token is invalid, expired or revoked"`
	}
	return `Bearer realm="epsgen"`
}

func BearerToken(r *http.Request) (string, bool) {
	scheme, secret, found := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	secret = strings.TrimSpace(secret)
	return secret, secret != ""
}
