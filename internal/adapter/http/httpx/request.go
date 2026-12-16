package httpx

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"epsgen/internal/domain"
)

const maxPageLimit = 5000

func QueryInt(r *http.Request, name string, fallback int) int {
	value := r.URL.Query().Get(name)
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func QueryInt64(r *http.Request, name string, fallback int64) int64 {
	return int64(QueryInt(r, name, int(fallback)))
}

func QueryBool(r *http.Request, name string, fallback bool) bool {
	value := strings.TrimSpace(r.URL.Query().Get(name))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func QueryPage(r *http.Request, fallbackLimit int) (int, int) {
	limit := QueryInt(r, "limit", fallbackLimit)
	if limit <= 0 {
		limit = fallbackLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	offset := QueryInt(r, "offset", 0)
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func PathInt64(r *http.Request, name string) (int64, error) {
	raw := strings.TrimSpace(r.PathValue(name))
	if raw == "" {
		return 0, domain.Invalid("%s is required", name)
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return 0, domain.Invalid("%s must be a positive integer", name)
	}
	return value, nil
}

func PageSlice[T any](items []T, limit int, offset int) []T {
	if offset >= len(items) {
		return []T{}
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	return items[offset:end]
}

func ClientAddress(r *http.Request) string {
	for _, header := range []string{"X-Forwarded-For", "X-Real-IP"} {
		value := strings.TrimSpace(r.Header.Get(header))
		if value == "" {
			continue
		}
		if index := strings.Index(value, ","); index >= 0 {
			value = strings.TrimSpace(value[:index])
		}
		return value
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}
