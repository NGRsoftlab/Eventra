package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/orchestrator"
	loadjobusecase "epsgen/internal/usecase/loadjob"
)

type stubService struct {
	settings orchestrator.Settings
}

func (s *stubService) State(context.Context) (loadjobusecase.State, error) {
	return loadjobusecase.State{
		UpdatedAt:     time.Now().UTC(),
		Orchestration: orchestrator.Status{Settings: s.settings},
	}, nil
}

func (s *stubService) Overview(context.Context) (loadjobusecase.Overview, error) {
	return loadjobusecase.Overview{UpdatedAt: time.Now().UTC()}, nil
}

func (s *stubService) OrchestrationStatus() orchestrator.Status {
	return orchestrator.Status{Settings: s.settings}
}

func newHandler(service *stubService) http.Handler {
	mux := http.NewServeMux()
	NewHandler(service, nil, []string{"*"}).Register(mux)
	return mux
}

func TestOrchestrationStatusIsServed(t *testing.T) {
	handler := newHandler(&stubService{settings: orchestrator.Settings{RampUp: 30 * time.Second}})

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/orchestration/status", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var status orchestrator.Status
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.Settings.RampUp != 30*time.Second {
		t.Fatalf("settings = %+v", status.Settings)
	}
}

func readSnapshotFrame(t *testing.T, server *httptest.Server, path string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+path, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	defer func() { _ = conn.CloseNow() }()
	_, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	return payload
}

func TestStreamsEmitSnapshotFrames(t *testing.T) {
	service := &stubService{settings: orchestrator.Settings{RampUp: 30 * time.Second}}
	server := httptest.NewServer(newHandler(service))
	defer server.Close()

	var overview OverviewResponse
	if err := json.Unmarshal(readSnapshotFrame(t, server, "/api/runtime/stream"), &overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if overview.Status != "ok" {
		t.Fatalf("overview = %+v", overview)
	}

	var state StateResponse
	if err := json.Unmarshal(readSnapshotFrame(t, server, "/api/runtime/monitor/stream"), &state); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	if state.Status != "ok" || state.Orchestration.Settings.RampUp != 30*time.Second {
		t.Fatalf("state = %+v", state)
	}
}

func TestStreamRejectsForeignOrigin(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(&stubService{}, nil, []string{"console.example.com"}).Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/runtime/stream",
		&websocket.DialOptions{HTTPHeader: http.Header{"Origin": []string{"http://evil.example.com"}}})
	if err == nil {
		t.Fatal("foreign origin was accepted")
	}
}
