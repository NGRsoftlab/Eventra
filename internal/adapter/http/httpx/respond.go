package httpx

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"epsgen/internal/domain"
)

func ContentDisposition(name string, inline bool) string {
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	ascii := strings.Map(func(symbol rune) rune {
		if symbol < 32 || symbol > 126 || symbol == '"' || symbol == '\\' {
			return '_'
		}
		return symbol
	}, name)
	if strings.TrimSpace(ascii) == "" {
		ascii = "file"
	}
	return fmt.Sprintf("%s; filename=%q; filename*=UTF-8''%s", disposition, ascii, url.PathEscape(name))
}

func WriteJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func WriteError(w http.ResponseWriter, status int, code string, message string) {
	WriteJSON(w, status, ErrorResponse{Error: ErrorDetail{Code: code, Message: message}})
}

func WriteBadRequest(w http.ResponseWriter, message string) {
	WriteError(w, http.StatusBadRequest, "bad_request", message)
}

func WriteUnauthorized(w http.ResponseWriter) {
	WriteError(w, http.StatusUnauthorized, "unauthorized", "authentication is required")
}

func Write(w http.ResponseWriter, err error) {
	domainErr, ok := domain.AsError(err)
	if !ok {
		WriteError(w, http.StatusInternalServerError, "internal_error", err.Error())
		return
	}
	code := domainErr.Code
	if code == "" {
		code = "internal_error"
	}
	message := domainErr.Message
	if message == "" {
		message = domainErr.Error()
	}
	WriteError(w, StatusFor(domainErr.Kind), code, message)
}

func StatusFor(kind domain.Kind) int {
	switch kind {
	case domain.KindInvalid:
		return http.StatusBadRequest
	case domain.KindUnauthorized:
		return http.StatusUnauthorized
	case domain.KindForbidden:
		return http.StatusForbidden
	case domain.KindNotFound:
		return http.StatusNotFound
	case domain.KindConflict:
		return http.StatusConflict
	case domain.KindUnavailable:
		return http.StatusServiceUnavailable
	case domain.KindRateLimited:
		return http.StatusTooManyRequests
	case domain.KindUpstream:
		return http.StatusBadGateway
	default:
		return http.StatusInternalServerError
	}
}

func DecodeJSON(r *http.Request, target any) error {
	if err := json.NewDecoder(r.Body).Decode(target); err != nil {
		return domain.Invalid("%s", err.Error())
	}
	return nil
}
