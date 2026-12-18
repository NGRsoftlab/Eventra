package update

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	domainupdate "epsgen/internal/domain/update"
	"epsgen/internal/hostupdate"
)

type fakeService struct {
	password string
}

func (s *fakeService) Status(context.Context) (domainupdate.Status, error) {
	return domainupdate.Status{CheckState: domainupdate.CheckState{CurrentVersion: "1.0.1"}}, nil
}
func (s *fakeService) Check(context.Context) (domainupdate.CheckState, error) {
	return domainupdate.CheckState{CurrentVersion: "1.0.1"}, nil
}
func (s *fakeService) Snapshots(context.Context) ([]hostupdate.Snapshot, error) {
	return []hostupdate.Snapshot{{ID: "snapshot-1"}}, nil
}
func (s *fakeService) Apply(_ context.Context, password string) (hostupdate.Status, error) {
	s.password = password
	return hostupdate.Status{State: "pending", Version: "1.0.2"}, nil
}
func (s *fakeService) Restore(context.Context, string, string) (hostupdate.Status, error) {
	return hostupdate.Status{State: "pending", Operation: "restore"}, nil
}

func TestApply(t *testing.T) {
	service := &fakeService{}
	handler := NewHandler(service)
	mux := http.NewServeMux()
	handler.Register(mux)
	request := httptest.NewRequest(http.MethodPost, "/api/settings/update/apply", strings.NewReader(`{"password":"secret"}`))
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	if service.password != "secret" {
		t.Fatal("password was not passed to the service")
	}
	var status hostupdate.Status
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Version != "1.0.2" {
		t.Fatalf("version = %q", status.Version)
	}
}
