package avatar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainavatar "epsgen/internal/domain/avatar"
)

type stubService struct {
	stored     domainavatar.Avatar
	uploaded   []byte
	err        error
	removeErr  error
	requested  int64
	removeSeen bool
}

func (s *stubService) Upload(_ context.Context, data []byte) (domainavatar.Avatar, error) {
	s.uploaded = data
	return s.stored, s.err
}

func (s *stubService) Remove(context.Context) error {
	s.removeSeen = true
	return s.removeErr
}

func (s *stubService) ByUserID(_ context.Context, userID int64) (domainavatar.Avatar, error) {
	s.requested = userID
	return s.stored, s.err
}

func serve(t *testing.T, service Service, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(service).Register(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func TestGetServesImageWithETag(t *testing.T) {
	moment := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	service := &stubService{stored: domainavatar.Avatar{
		UserID:    42,
		MIME:      "image/jpeg",
		Image:     []byte{1, 2, 3, 4},
		UpdatedAt: moment,
	}}

	response := serve(t, service, httptest.NewRequest(http.MethodGet, "/api/avatars/42", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if service.requested != 42 {
		t.Fatalf("requested user = %d, want 42", service.requested)
	}
	if got := response.Header().Get("Content-Type"); got != "image/jpeg" {
		t.Fatalf("content type = %q, want image/jpeg", got)
	}
	if response.Body.Len() != 4 {
		t.Fatalf("body length = %d, want 4", response.Body.Len())
	}
	tag := response.Header().Get("ETag")
	if tag != `"`+strconv.FormatInt(moment.UnixNano(), 10)+`"` {
		t.Fatalf("etag = %q", tag)
	}

	cached := httptest.NewRequest(http.MethodGet, "/api/avatars/42", nil)
	cached.Header.Set("If-None-Match", tag)
	repeat := serve(t, service, cached)
	if repeat.Code != http.StatusNotModified {
		t.Fatalf("cached status = %d, want 304", repeat.Code)
	}
	if repeat.Body.Len() != 0 {
		t.Fatalf("cached body = %d bytes, want empty", repeat.Body.Len())
	}
}

func TestGetMissingAvatar(t *testing.T) {
	service := &stubService{err: domain.ErrNotFound}

	response := serve(t, service, httptest.NewRequest(http.MethodGet, "/api/avatars/7", nil))
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

func TestUploadReturnsDataURL(t *testing.T) {
	service := &stubService{stored: domainavatar.Avatar{
		UserID:    5,
		MIME:      "image/jpeg",
		Image:     []byte{0xff, 0xd8},
		UpdatedAt: time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC),
	}}

	request := httptest.NewRequest(http.MethodPut, "/api/profile/avatar", strings.NewReader("raw-bytes"))
	response := serve(t, service, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if string(service.uploaded) != "raw-bytes" {
		t.Fatalf("uploaded = %q", string(service.uploaded))
	}
	var body AvatarResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasPrefix(body.Image, "data:image/jpeg;base64,") {
		t.Fatalf("image = %q, want a jpeg data url", body.Image)
	}
	if body.UpdatedAt == "" || body.UserID != 5 {
		t.Fatalf("unexpected response: %+v", body)
	}
}

func TestUploadRejectsOversizedBody(t *testing.T) {
	service := &stubService{}
	oversized := strings.Repeat("x", domainavatar.MaxUploadBytes+1)

	request := httptest.NewRequest(http.MethodPut, "/api/profile/avatar", strings.NewReader(oversized))
	response := serve(t, service, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
	if service.uploaded != nil {
		t.Fatalf("service was called with %d bytes", len(service.uploaded))
	}
}

func TestRemoveAvatar(t *testing.T) {
	service := &stubService{}

	response := serve(t, service, httptest.NewRequest(http.MethodDelete, "/api/profile/avatar", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if !service.removeSeen {
		t.Fatal("service.Remove was not called")
	}
}
