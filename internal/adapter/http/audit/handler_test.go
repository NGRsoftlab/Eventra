package audit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	domainaudit "epsgen/internal/domain/audit"
)

type stubService struct {
	filter domainaudit.Filter
}

func (s *stubService) List(_ context.Context, filter domainaudit.Filter) (domainaudit.Page, error) {
	s.filter = filter
	return domainaudit.Page{}, nil
}

func (s *stubService) Summary(_ context.Context, filter domainaudit.Filter) (domainaudit.Summary, error) {
	s.filter = filter
	return domainaudit.Summary{Total: 7, Last24h: 3, Failed: 1, Actors: 2}, nil
}

func serve(t *testing.T, target string) *stubService {
	t.Helper()
	service := &stubService{}
	mux := http.NewServeMux()
	NewHandler(service).Register(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	return service
}

func TestListLeavesLimitToServiceWhenQueryOmitsIt(t *testing.T) {
	service := serve(t, "/api/audit-events")
	if service.filter.Limit != 0 {
		t.Fatalf("limit = %d, want 0 so the default page size applies", service.filter.Limit)
	}
}

func TestListPassesExplicitLimit(t *testing.T) {
	service := serve(t, "/api/audit-events?limit=500")
	if service.filter.Limit != 500 {
		t.Fatalf("limit = %d, want 500", service.filter.Limit)
	}
}

func TestListPassesSearch(t *testing.T) {
	service := serve(t, "/api/audit-events?search=user.create")
	if service.filter.Search != "user.create" {
		t.Fatalf("search = %q, want user.create", service.filter.Search)
	}
}

func TestSummaryPassesSearch(t *testing.T) {
	service := serve(t, "/api/audit-events/summary?search=alice")
	if service.filter.Search != "alice" {
		t.Fatalf("search = %q, want alice", service.filter.Search)
	}
}
