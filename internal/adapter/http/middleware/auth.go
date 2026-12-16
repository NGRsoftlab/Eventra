package middleware

import (
	"fmt"
	"log"
	"net/http"
	"strings"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain/identity"
)

type Authenticator interface {
	Authenticate(r *http.Request) (identity.User, bool)
}

type Authorizer interface {
	Allow(user identity.User, r *http.Request) bool
}

type AuthOptions struct {
	Authenticator Authenticator
	Authorizer    Authorizer
	Public        func(r *http.Request) bool
	Challenge     func(r *http.Request) string
}

func Auth(opts AuthOptions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			request := r.WithContext(identity.WithActor(r.Context(), identity.Actor{
				RemoteAddr: httpx.ClientAddress(r),
				UserAgent:  r.UserAgent(),
			}))
			if opts.Authenticator == nil {
				next.ServeHTTP(w, request)
				return
			}
			if r.Method == http.MethodOptions || (opts.Public != nil && opts.Public(r)) {
				next.ServeHTTP(w, request)
				return
			}
			user, ok := opts.Authenticator.Authenticate(r)
			if !ok {
				log.Printf("api: auth rejected method=%s path=%q remote=%q reason=%q",
					r.Method, r.URL.Path, httpx.ClientAddress(r), "no_valid_session")
				if opts.Challenge != nil {
					if challenge := opts.Challenge(r); challenge != "" {
						w.Header().Set("WWW-Authenticate", challenge)
					}
				}
				httpx.WriteUnauthorized(w)
				return
			}
			MarkActor(r.Context(), user)
			if opts.Authorizer != nil && !opts.Authorizer.Allow(user, r) {
				log.Printf("api: auth rejected method=%s path=%q remote=%q user=%q roles=%q reason=%q",
					r.Method, r.URL.Path, httpx.ClientAddress(r), user.Username, strings.Join(user.Roles, ","), "role_not_allowed")
				httpx.WriteError(w, http.StatusForbidden, "forbidden",
					fmt.Sprintf("roles %q are not allowed to use this endpoint", strings.Join(user.Roles, ",")))
				return
			}
			next.ServeHTTP(w, r.WithContext(identity.WithActor(r.Context(), identity.Actor{
				User:       user,
				RemoteAddr: httpx.ClientAddress(r),
				UserAgent:  r.UserAgent(),
			})))
		})
	}
}
