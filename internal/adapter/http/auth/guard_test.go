package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"epsgen/internal/domain/identity"
)

type stubSessions struct{}

func (stubSessions) Authenticate(token string) (identity.User, bool) {
	if token == "cookie-session" {
		return identity.User{ID: 1, Username: "cookie"}, true
	}
	return identity.User{}, false
}

func (stubSessions) Allow(identity.User, string) bool {
	return true
}

type stubTokens struct{}

func (stubTokens) AuthenticateBearer(_ context.Context, secret string) (identity.User, bool) {
	if secret == "eps_valid" {
		return identity.User{ID: 2, Username: "bearer"}, true
	}
	return identity.User{}, false
}

func request(path string, cookie string, authorization string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, path, nil)
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: "epsgen_session", Value: cookie})
	}
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	return r
}

func TestGuardSeparatesCookiesAndBearer(t *testing.T) {
	guard := NewGuard(stubSessions{}, stubTokens{}, "")
	cases := []struct {
		name string
		r    *http.Request
		want string
	}{
		{"bearer on mcp", request("/api/mcp", "", "Bearer eps_valid"), "bearer"},
		{"scheme is case insensitive", request("/api/mcp", "", "bearer eps_valid"), "bearer"},
		{"cookie is ignored on mcp", request("/api/mcp", "cookie-session", ""), ""},
		{"wrong bearer on mcp", request("/api/mcp", "cookie-session", "Bearer eps_wrong"), ""},
		{"basic auth on mcp", request("/api/mcp", "", "Basic eps_valid"), ""},
		{"cookie elsewhere", request("/api/load-jobs/list", "cookie-session", ""), "cookie"},
		{"bearer is ignored elsewhere", request("/api/load-jobs/list", "", "Bearer eps_valid"), ""},
	}
	for _, item := range cases {
		user, ok := guard.Authenticate(item.r)
		if got := user.Username; ok != (item.want != "") || got != item.want {
			t.Fatalf("%s: user=%q ok=%v, want %q", item.name, got, ok, item.want)
		}
	}
}

func TestChallengeOnlyForBearerPaths(t *testing.T) {
	if got := Challenge(request("/api/load-jobs/list", "", "")); got != "" {
		t.Fatalf("cookie path challenge = %q", got)
	}
	if got := Challenge(request("/api/mcp", "", "")); got != `Bearer realm="epsgen"` {
		t.Fatalf("missing token challenge = %q", got)
	}
	if got := Challenge(request("/api/mcp", "", "Bearer eps_wrong")); !strings.Contains(got, `error="invalid_token"`) {
		t.Fatalf("invalid token challenge = %q", got)
	}
}
