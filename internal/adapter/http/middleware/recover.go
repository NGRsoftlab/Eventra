package middleware

import (
	"log"
	"net/http"
	"runtime/debug"

	"epsgen/internal/adapter/http/httpx"
)

func Recover() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			guard, ok := w.(*responseRecorder)
			if !ok {
				guard = &responseRecorder{ResponseWriter: w, status: http.StatusOK}
			}
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				log.Printf("api: panic recovered method=%s path=%q remote=%q panic=%v\n%s",
					r.Method, r.URL.Path, httpx.ClientAddress(r), recovered, debug.Stack())
				if guard.written {
					return
				}
				httpx.WriteError(guard, http.StatusInternalServerError, "internal_error", "internal server error")
			}()
			next.ServeHTTP(guard, r)
		})
	}
}
