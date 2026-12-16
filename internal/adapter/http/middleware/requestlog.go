package middleware

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain/identity"
)

var probePaths = map[string]struct{}{
	"/healthz": {},
	"/metrics": {},
}

type loggedActor struct {
	username string
	roles    string
}

type loggedActorKey struct{}

func MarkActor(ctx context.Context, user identity.User) {
	if actor, ok := ctx.Value(loggedActorKey{}).(*loggedActor); ok {
		actor.username = user.Username
		actor.roles = strings.Join(user.Roles, ",")
	}
}

type responseRecorder struct {
	http.ResponseWriter
	status  int
	bytes   int
	written bool
}

func (r *responseRecorder) WriteHeader(status int) {
	if !r.written {
		r.status = status
		r.written = true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *responseRecorder) Write(payload []byte) (int, error) {
	if !r.written {
		r.status = http.StatusOK
		r.written = true
	}
	n, err := r.ResponseWriter.Write(payload)
	r.bytes += n
	return n, err
}

func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("response writer does not support hijacking")
	}
	if !r.written {
		r.status = http.StatusSwitchingProtocols
		r.written = true
	}
	return hijacker.Hijack()
}

func (r *responseRecorder) Flush() {
	if !r.written {
		r.status = http.StatusOK
		r.written = true
	}
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func RequestLog() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if !envEnabled("EPSGEN_ACCESS_LOG", true) {
			return next
		}
		logProbes := envEnabled("EPSGEN_ACCESS_LOG_PROBES", false)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, isProbe := probePaths[r.URL.Path]; isProbe && !logProbes {
				next.ServeHTTP(w, r)
				return
			}
			started := time.Now()
			actor := &loggedActor{}
			recorder := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(recorder, r.WithContext(context.WithValue(r.Context(), loggedActorKey{}, actor)))
			log.Printf(
				"api: request method=%s path=%q status=%d duration_ms=%.1f bytes=%d user=%q roles=%q remote=%q",
				r.Method, r.URL.Path, recorder.status,
				float64(time.Since(started).Microseconds())/1000,
				recorder.bytes, actor.username, actor.roles, httpx.ClientAddress(r),
			)
		})
	}
}

func envEnabled(name string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func Chain(handler http.Handler, wrappers ...func(http.Handler) http.Handler) http.Handler {
	for i := len(wrappers) - 1; i >= 0; i-- {
		handler = wrappers[i](handler)
	}
	return handler
}
