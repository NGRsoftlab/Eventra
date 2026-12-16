package correlation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"epsgen/internal/domain"
	domaincorrelation "epsgen/internal/domain/correlation"

	"github.com/coder/websocket"
)

type stubService struct {
	mu        sync.Mutex
	created   domaincorrelation.Scenario
	startErr  error
	verdict   string
	comment   string
	runID     string
	listItems []domaincorrelation.Overview
}

func (s *stubService) List(context.Context) ([]domaincorrelation.Overview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listItems, nil
}

func (s *stubService) setList(items []domaincorrelation.Overview) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listItems = items
}

func (s *stubService) Get(context.Context, int64) (domaincorrelation.Scenario, error) {
	return domaincorrelation.Scenario{}, domain.ErrNotFound
}

func (s *stubService) Create(_ context.Context, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	s.created = item
	item.ID = 42
	return item, nil
}

func (s *stubService) Update(_ context.Context, _ int64, item domaincorrelation.Scenario) (domaincorrelation.Scenario, error) {
	return item, nil
}

func (s *stubService) Delete(context.Context, int64) error {
	return nil
}

func (s *stubService) Preview(context.Context, domaincorrelation.Scenario) (domaincorrelation.Preview, error) {
	return domaincorrelation.Preview{
		Values:      domaincorrelation.IterationValues{Iteration: 1, Values: []domaincorrelation.VariableValue{{Name: "ip", Value: "1.2.3.4"}}},
		Events:      []domaincorrelation.PlannedEvent{{Body: "x 1.2.3.4", Offset: 1500 * time.Millisecond}},
		TotalEvents: 1,
	}, nil
}

func (s *stubService) PCAP(_ context.Context, item domaincorrelation.Scenario) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created = item
	return []byte{0xd4, 0xc3, 0xb2, 0xa1}, nil
}

func (s *stubService) Start(_ context.Context, id int64) (domaincorrelation.Run, error) {
	if s.startErr != nil {
		return domaincorrelation.Run{}, s.startErr
	}
	return domaincorrelation.Run{ID: "corr-1", ScenarioID: id, Status: domaincorrelation.StatusRunning}, nil
}

func (s *stubService) Cancel(_ context.Context, runID string) (domaincorrelation.Run, error) {
	return domaincorrelation.Run{ID: runID, Status: domaincorrelation.StatusCancelled}, nil
}

func (s *stubService) GetRun(_ context.Context, runID string) (domaincorrelation.Run, error) {
	if runID == "missing" {
		return domaincorrelation.Run{}, domain.ErrNotFound
	}
	return domaincorrelation.Run{ID: runID, Status: domaincorrelation.StatusRunning, SentEvents: 3, TotalEvents: 10}, nil
}

func (s *stubService) ListRuns(context.Context, int64, int) ([]domaincorrelation.Run, error) {
	return nil, nil
}

func (s *stubService) SetVerdict(_ context.Context, runID string, verdict string, comment string) (domaincorrelation.Run, error) {
	s.runID, s.verdict, s.comment = runID, verdict, comment
	return domaincorrelation.Run{ID: runID, Verdict: verdict}, nil
}

func serve(t *testing.T, service Service, method string, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, path, strings.NewReader(body)))
	return recorder
}

func TestCreateMapsRequestToDomain(t *testing.T) {
	service := &stubService{}
	response := serve(t, service, http.MethodPost, "/api/correlation/scenarios", `{
		"name": "brute",
		"target": {"type": "syslog", "receiver": {"host": "siem", "port": 514, "transport": "udp"}},
		"executor_host_id": 3,
		"variables": [{"name": "ip", "values": ["{public_ip}"]}],
		"steps": [{"name": "fail", "template": "win-4625", "count": 5, "interval_ms": 250, "delay_after_ms": 2000,
		           "overrides": {"user": ["a", "b"]}}],
		"iterations": 2,
		"iteration_pause_ms": 30000
	}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	got := service.created
	if got.ExecutorHostID != 3 || got.Target.Receiver.Host != "siem" || got.Iterations != 2 ||
		got.IterationPause != 30*time.Second || got.Steps[0].Interval != 250*time.Millisecond ||
		got.Steps[0].DelayAfter != 2*time.Second || got.Steps[0].Event.Template != "win-4625" ||
		got.Variables[0].Values[0] != "{public_ip}" || got.Steps[0].Overrides["user"] == nil {
		t.Fatalf("scenario mapped wrong: %+v", got)
	}
	var decoded ItemResponse
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if decoded.Item.ID != 42 || decoded.Item.Steps[0].IntervalMS != 250 || decoded.Item.TotalEvents != 10 {
		t.Fatalf("response = %+v", decoded.Item)
	}
}

func TestStartReportsConflict(t *testing.T) {
	service := &stubService{startErr: domaincorrelation.ErrRunInProgress}
	response := serve(t, service, http.MethodPost, "/api/correlation/scenarios/7/runs", "")
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "correlation_run_in_progress") {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	service.startErr = nil
	response = serve(t, service, http.MethodPost, "/api/correlation/scenarios/7/runs", "")
	if response.Code != http.StatusAccepted || !strings.Contains(response.Body.String(), `"scenario_id":7`) {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
}

func TestVerdictAndPreviewRoutes(t *testing.T) {
	service := &stubService{}
	response := serve(t, service, http.MethodPut, "/api/correlation/runs/corr-9/verdict", `{"verdict":"triggered","comment":"ok"}`)
	if response.Code != http.StatusOK || service.runID != "corr-9" || service.verdict != "triggered" || service.comment != "ok" {
		t.Fatalf("status = %d body=%s stub=%+v", response.Code, response.Body.String(), service)
	}
	response = serve(t, service, http.MethodPost, "/api/correlation/scenarios/draft/preview", `{"name":"x"}`)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"offset_ms":1500`) {
		t.Fatalf("status = %d body=%s", response.Code, response.Body.String())
	}
	response = serve(t, service, http.MethodPost, "/api/correlation/scenarios", "{")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("broken json status = %d", response.Code)
	}
}

func dialStream(t *testing.T, server *httptest.Server, path string) (context.Context, *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+path, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", path, err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return ctx, conn
}

func readFrame(t *testing.T, ctx context.Context, conn *websocket.Conn, target any) {
	t.Helper()
	_, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if err := json.Unmarshal(payload, target); err != nil {
		t.Fatalf("decode frame: %v", err)
	}
}

func TestScenarioStreamPushesSnapshotOnKick(t *testing.T) {
	service := &stubService{}
	service.setList([]domaincorrelation.Overview{{Scenario: domaincorrelation.Scenario{ID: 1, Name: "brute"}}})
	handler := NewHandler(service, nil)
	mux := http.NewServeMux()
	handler.Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, conn := dialStream(t, server, "/api/correlation/scenarios/stream")
	var first ListResponse
	readFrame(t, ctx, conn, &first)
	if first.Count != 1 || first.Items[0].Name != "brute" || first.Items[0].LastRun != nil {
		t.Fatalf("first frame = %+v", first)
	}

	service.setList([]domaincorrelation.Overview{{
		Scenario: domaincorrelation.Scenario{ID: 1, Name: "brute"},
		LastRun:  &domaincorrelation.Run{ID: "corr-1", ScenarioID: 1, Status: domaincorrelation.StatusRunning},
	}})
	handler.Kick()
	var second ListResponse
	readFrame(t, ctx, conn, &second)
	if second.Items[0].LastRun == nil || second.Items[0].LastRun.ID != "corr-1" {
		t.Fatalf("second frame = %+v", second)
	}
}

func TestRunStreamEmitsRunAndRejectsUnknownRun(t *testing.T) {
	handler := NewHandler(&stubService{}, nil)
	mux := http.NewServeMux()
	handler.Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, conn := dialStream(t, server, "/api/correlation/runs/corr-5/stream")
	var frame RunResponse
	readFrame(t, ctx, conn, &frame)
	if frame.Run.ID != "corr-5" || frame.Run.SentEvents != 3 || frame.Run.Status != domaincorrelation.StatusRunning {
		t.Fatalf("frame = %+v", frame.Run)
	}

	response := serve(t, &stubService{}, http.MethodGet, "/api/correlation/runs/missing/stream", "")
	if response.Code != http.StatusNotFound {
		t.Fatalf("missing run status = %d body=%s", response.Code, response.Body.String())
	}
}

func TestListFiltersByKind(t *testing.T) {
	service := &stubService{listItems: []domaincorrelation.Overview{
		{Scenario: domaincorrelation.Scenario{ID: 1, Kind: domaincorrelation.KindSIEM, Name: "siem"}},
		{Scenario: domaincorrelation.Scenario{ID: 2, Kind: domaincorrelation.KindTraffic, Name: "traffic"}},
	}}
	response := serve(t, service, http.MethodGet, "/api/correlation/scenarios?kind=traffic", "")
	var decoded ListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("decode: %v body=%s", err, response.Body.String())
	}
	if decoded.Count != 1 || decoded.Items[0].ID != 2 || decoded.Items[0].Kind != "traffic" {
		t.Fatalf("list = %+v", decoded)
	}
	if response := serve(t, service, http.MethodGet, "/api/correlation/scenarios", ""); !strings.Contains(response.Body.String(), `"count":2`) {
		t.Fatalf("unfiltered list = %s", response.Body.String())
	}
	if response := serve(t, service, http.MethodGet, "/api/correlation/scenarios?kind=pcap", ""); response.Code != http.StatusBadRequest {
		t.Fatalf("bad kind status = %d", response.Code)
	}
}

func TestPCAPMapsSessionAndReturnsFile(t *testing.T) {
	service := &stubService{}
	response := serve(t, service, http.MethodPost, "/api/correlation/scenarios/draft/pcap", `{
		"kind": "traffic",
		"name": "upload",
		"executor_host_id": 2,
		"target": {"type": "wire", "receiver": {"host": "198.51.100.10", "port": 80}, "wire": {"interface": "ens224"}},
		"steps": [{"name": "get", "body": "GET / HTTP/1.1", "count": 1,
		           "session": {"client": "{user_ip}", "server": "203.0.113.5:8080", "vlan": 20}}]
	}`)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/vnd.tcpdump.pcap" {
		t.Fatalf("status = %d type = %q body=%s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
	got := service.created
	if got.Kind != "traffic" || got.Target.Wire.Interface != "ens224" || got.Steps[0].Session.Client != "{user_ip}" || got.Steps[0].Session.VLAN != 20 {
		t.Fatalf("scenario mapped wrong: %+v", got)
	}
}
