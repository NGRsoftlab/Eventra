package loadjob

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/domain"
	domainloadjob "epsgen/internal/domain/loadjob"
	"epsgen/internal/executor"
	loadjobusecase "epsgen/internal/usecase/loadjob"
)

type stubService struct {
	mu            sync.Mutex
	drainedHost   int64
	draining      bool
	summaries     []domainloadjob.Summary
	view          domainloadjob.View
	payloads      []domainloadjob.PreviewPayload
	err           error
	savedJob      domainloadjob.Job
	savedStop     bool
	sentIndex     int
	sentConfig    executor.Config
	sendOneCall   bool
	sendBatchCall bool
	sentCount     int
	folders       []domainloadjob.Folder
	movedFolder   int64
	movedJobs     []int64
}

func (s *stubService) Summaries(context.Context) ([]domainloadjob.Summary, error) {
	return s.summaries, s.err
}

func (s *stubService) Get(context.Context, int64) (domainloadjob.View, error) {
	return s.view, s.err
}

func (s *stubService) Create(_ context.Context, job domainloadjob.Job) (domainloadjob.View, error) {
	return domainloadjob.View{ID: 1, Name: job.Name, State: domainloadjob.StateStopped}, s.err
}

func (s *stubService) Save(_ context.Context, _ int64, job domainloadjob.Job, stopRunning bool) (domainloadjob.View, error) {
	s.savedJob = job
	s.savedStop = stopRunning
	return domainloadjob.View{ID: 1, Name: job.Name}, s.err
}

func (s *stubService) Delete(context.Context, int64) error {
	return s.err
}

func (s *stubService) Start(context.Context, int64) (domainloadjob.View, error) {
	return s.view, s.err
}

func (s *stubService) Restart(context.Context, int64) (domainloadjob.View, error) {
	return s.view, s.err
}

func (s *stubService) Stop(context.Context, int64) (domainloadjob.View, error) {
	return s.view, s.err
}

func (s *stubService) StopAll(context.Context) (int, []string) {
	return 2, []string{}
}

func (s *stubService) Preview(context.Context, executor.Config, int) ([]domainloadjob.PreviewPayload, error) {
	return s.payloads, s.err
}

func (s *stubService) PreviewSaved(context.Context, int64, int) ([]domainloadjob.PreviewPayload, error) {
	return s.payloads, s.err
}

func (s *stubService) Executors() []domainloadjob.ExecutorOption { return nil }

func (s *stubService) SendOne(_ context.Context, cfg executor.Config, sourceIndex int, _ int64) error {
	s.sendOneCall = true
	s.sentConfig = cfg
	s.sentIndex = sourceIndex
	return s.err
}

func (s *stubService) SendBatch(_ context.Context, cfg executor.Config, sourceIndex int, count int,
	_ int64) (int, error) {
	s.sendBatchCall = true
	s.sentConfig = cfg
	s.sentIndex = sourceIndex
	s.sentCount = count
	if s.err != nil {
		return 0, s.err
	}
	return count, nil
}

func (s *stubService) Runs(context.Context, int64, int) ([]loadjobusecase.RunView, error) {
	return nil, s.err
}

func (s *stubService) RunErrors(context.Context, int64) ([]domainloadjob.RunError, error) {
	return nil, s.err
}

func (s *stubService) ErrorStats(context.Context, int64, int) ([]domainloadjob.ErrorStat, error) {
	return nil, s.err
}

func (s *stubService) Placement(context.Context, int64) (domainloadjob.PlacementOverview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := 1
	from := int64(2)
	return domainloadjob.PlacementOverview{
		Nodes:  []domainloadjob.PlacementNode{{HostID: 0, Draining: s.draining}},
		Jobs:   []domainloadjob.PlacementJob{{ID: 3, Name: "spread", Slices: []domainloadjob.PlacementSlice{{Slot: 1, HostID: 2}}}},
		Events: []domainloadjob.PlacementEvent{{JobID: 3, Kind: domainloadjob.EventDropped, Slot: &slot, FromHostID: &from}},
	}, s.err
}

func (s *stubService) Folders(context.Context) ([]domainloadjob.Folder, error) {
	return s.folders, s.err
}

func (s *stubService) CreateFolder(_ context.Context, name string) (domainloadjob.Folder, error) {
	return domainloadjob.Folder{ID: 7, Name: name}, s.err
}

func (s *stubService) RenameFolder(_ context.Context, id int64, name string) (domainloadjob.Folder, error) {
	return domainloadjob.Folder{ID: id, Name: name}, s.err
}

func (s *stubService) DeleteFolder(context.Context, int64) error {
	return s.err
}

func (s *stubService) MoveJobs(_ context.Context, folderID int64, jobIDs []int64) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.movedFolder, s.movedJobs = folderID, jobIDs
	return int64(len(jobIDs)), s.err
}

func (s *stubService) SetNodeDraining(_ context.Context, hostID int64, draining bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drainedHost, s.draining = hostID, draining
	return s.err
}

func (s *stubService) PlacementAlerts(context.Context) domainloadjob.PlacementAlerts {
	s.mu.Lock()
	defer s.mu.Unlock()
	node := domainloadjob.PlacementNode{HostID: 2, Name: "gen-2", Draining: s.draining && s.drainedHost == 2}
	return domainloadjob.SummarizeNodes([]domainloadjob.PlacementNode{{HostID: 0, Healthy: true}, node})
}

func (s *stubService) ExecutorLabel(hostID int64) string {
	return fmt.Sprintf("gen-%d", hostID)
}

func serve(service Service, method string, target string, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, httptest.NewRequest(method, target, strings.NewReader(body)))
	return recorder
}

func TestListKeepsZeroCountersInThePayload(t *testing.T) {
	service := &stubService{summaries: []domainloadjob.Summary{{
		ID:      7,
		Name:    "demo",
		State:   domainloadjob.StateRunning,
		Running: true,
	}}}

	recorder := serve(service, http.MethodGet, "/api/load-jobs/list", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, field := range []string{`"dropped":0`, `"sent":0`, `"errors":0`, `"generated":0`} {
		if !strings.Contains(body, field) {
			t.Fatalf("list payload lost %s: %s", field, body)
		}
	}
}

func heavySource() executor.SourceConfig {
	source := executor.SourceConfig{Name: "beats-1", Type: "beats"}
	source.Receiver.Host = "10.0.0.5"
	source.Receiver.Port = 5044
	source.Generation.EPS = 100
	source.Generation.FieldOverrides = map[string]any{"user": "{username}", "src_ip": "{ip}"}
	return source
}

func errorReport(source executor.SourceConfig) ([]executor.ErrorSample, []executor.ErrorSummary) {
	at := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	light := executor.ErrorSourceOf(source)
	samples := []executor.ErrorSample{{Timestamp: at, Message: "write tcp: broken pipe", Source: light, PayloadBytes: 512}}
	summary := []executor.ErrorSummary{{Message: "write tcp: broken pipe", Count: 3, FirstSeen: at, LastSeen: at, LastSource: light}}
	return samples, summary
}

func TestGetSendsErrorSourcesWithoutConfig(t *testing.T) {
	source := heavySource()
	config := executor.Config{Sources: []executor.SourceConfig{source}}
	samples, summary := errorReport(source)
	service := &stubService{view: domainloadjob.View{
		ID:           7,
		Name:         "demo",
		Config:       config,
		Runtime:      &executor.Status{ID: "job-7", Config: config, ErrorSamples: samples, ErrorSummary: summary},
		Errors:       3,
		ErrorSamples: samples,
		ErrorSummary: summary,
	}}

	recorder := serve(service, http.MethodGet, "/api/load-jobs/7", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	if count := strings.Count(body, "field_overrides"); count != 1 {
		t.Fatalf("field_overrides appears %d times, want only inside config: %s", count, body)
	}
	var payload struct {
		Item map[string]json.RawMessage `json:"item"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload.Item["runtime"]; ok {
		t.Fatalf("runtime duplicates the top-level fields: %s", body)
	}
	var sent []map[string]any
	if err := json.Unmarshal(payload.Item["error_samples"], &sent); err != nil || len(sent) != 1 {
		t.Fatalf("error_samples = %s, err=%v", payload.Item["error_samples"], err)
	}
	want := map[string]any{"name": "beats-1", "type": "beats", "receiver": map[string]any{"host": "10.0.0.5", "port": float64(5044)}}
	if got := sent[0]["source"]; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("sample source = %v, want %v", got, want)
	}
}

func TestListOmitsErrorSamples(t *testing.T) {
	samples, summary := errorReport(heavySource())
	service := &stubService{summaries: []domainloadjob.Summary{{
		ID:           7,
		Name:         "demo",
		Errors:       3,
		ErrorSamples: samples,
		ErrorSummary: summary,
	}}}

	recorder := serve(service, http.MethodGet, "/api/load-jobs/list", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, field := range []string{"error_samples", "field_overrides", "generation"} {
		if strings.Contains(body, field) {
			t.Fatalf("list payload carries %s: %s", field, body)
		}
	}
	if !strings.Contains(body, `"last_source":{"name":"beats-1","type":"beats"`) {
		t.Fatalf("error_summary lost its source: %s", body)
	}
}

func TestActionResponsesCarryRuntimeID(t *testing.T) {
	service := &stubService{view: domainloadjob.View{
		ID:           7,
		Name:         "demo",
		State:        domainloadjob.StateRunning,
		Running:      true,
		RuntimeJobID: "loadjob-7-run-1",
	}}

	recorder := serve(service, http.MethodPost, "/api/load-jobs/7/start", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var response ActionResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response.Action != "start" || response.RuntimeJobID != "loadjob-7-run-1" || !response.Running {
		t.Fatalf("action response = %+v", response)
	}
}

func TestSavePassesStopRunningFlag(t *testing.T) {
	service := &stubService{}

	recorder := serve(service, http.MethodPut, "/api/load-jobs/7?stop_running=true",
		`{"name":"demo","config":{"sources":[{"name":"demo","type":"syslog","receiver":{"host":"127.0.0.1","port":514,"transport":"udp"},"generation":{"eps":1,"template":{"body":"x"}}}]}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !service.savedStop {
		t.Fatal("stop_running was not forwarded to the service")
	}
}

func TestSaveAcceptsTheAllExecutorsMode(t *testing.T) {
	service := &stubService{}

	recorder := serve(service, http.MethodPut, "/api/load-jobs/7",
		`{"name":"demo","executor_host_id":4,"executor_mode":"all","config":{"sources":[{"name":"demo","type":"syslog","receiver":{"host":"127.0.0.1","port":514,"transport":"udp"},"generation":{"eps":1,"template":{"body":"x"}}}]}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if service.savedJob.ExecutorMode != domainloadjob.ExecutorModeAll {
		t.Fatalf("saved job = %+v", service.savedJob)
	}
	if service.savedJob.ExecutorHostID != 0 {
		t.Fatalf("the all-hosts mode must clear the pinned executor, got %+v", service.savedJob)
	}
}

func TestSaveDefaultsToTheSingleExecutorMode(t *testing.T) {
	service := &stubService{}

	recorder := serve(service, http.MethodPut, "/api/load-jobs/7",
		`{"name":"demo","executor_host_id":4,"config":{"sources":[{"name":"demo","type":"syslog","receiver":{"host":"127.0.0.1","port":514,"transport":"udp"},"generation":{"eps":1,"template":{"body":"x"}}}]}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if service.savedJob.ExecutorMode != domainloadjob.ExecutorModeSingle || service.savedJob.ExecutorHostID != 4 {
		t.Fatalf("saved job = %+v", service.savedJob)
	}
}

func TestSaveRejectsAnUnknownExecutorMode(t *testing.T) {
	recorder := serve(&stubService{}, http.MethodPut, "/api/load-jobs/7",
		`{"name":"demo","executor_mode":"half","config":{"sources":[{"name":"demo","type":"syslog","receiver":{"host":"127.0.0.1","port":514,"transport":"udp"},"generation":{"eps":1,"template":{"body":"x"}}}]}}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestCreateRejectsAnonymousJob(t *testing.T) {
	recorder := serve(&stubService{}, http.MethodPost, "/api/load-jobs", `{"config":{}}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !strings.Contains(recorder.Body.String(), "name is required") {
		t.Fatalf("unexpected error payload: %s", recorder.Body.String())
	}
}

func TestPreviewWrapsPayloads(t *testing.T) {
	service := &stubService{payloads: []domainloadjob.PreviewPayload{
		{Payload: "first", WireBytes: 72},
		{Payload: "second"},
	}}

	recorder := serve(service, http.MethodPost, "/api/load-jobs/draft/preview", `{"count":2,"config":{}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var response PreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response.Count != 2 || response.Items[0].Payload != "first" || response.Items[0].WireBytes != 72 {
		t.Fatalf("preview response = %+v", response)
	}
}

func TestSendOneForwardsSourceIndex(t *testing.T) {
	service := &stubService{}

	recorder := serve(service, http.MethodPost, "/api/load-jobs/draft/send-one",
		`{"name":"demo","source_index":2,"config":{"sources":[{"type":"syslog"}]}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !service.sendOneCall || service.sentIndex != 2 || service.sentConfig.Name != "demo" {
		t.Fatalf("send one call = %+v index=%d", service.sendOneCall, service.sentIndex)
	}
	if !strings.Contains(recorder.Body.String(), `"sent":true`) {
		t.Fatalf("unexpected payload: %s", recorder.Body.String())
	}
}

func TestSendBatchForwardsCount(t *testing.T) {
	service := &stubService{}

	recorder := serve(service, http.MethodPost, "/api/load-jobs/draft/send-batch",
		`{"name":"demo","source_index":1,"count":5,"config":{"sources":[{"type":"syslog"}]}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if !service.sendBatchCall || service.sentIndex != 1 || service.sentCount != 5 {
		t.Fatalf("send batch call = %v index=%d count=%d", service.sendBatchCall, service.sentIndex, service.sentCount)
	}
	if !strings.Contains(recorder.Body.String(), `"sent":5`) {
		t.Fatalf("unexpected payload: %s", recorder.Body.String())
	}
}

func TestSendOneReportsUpstreamFailure(t *testing.T) {
	service := &stubService{err: domain.New(domain.KindUpstream, "send_failed", "connection refused")}

	recorder := serve(service, http.MethodPost, "/api/load-jobs/draft/send-one", `{"source_index":0,"config":{}}`)
	if recorder.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestDomainErrorsKeepTheirStatus(t *testing.T) {
	service := &stubService{err: domain.ErrNotFound}

	recorder := serve(service, http.MethodGet, "/api/load-jobs/7", "")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestSaveAcceptsAPickedSetOfExecutors(t *testing.T) {
	service := &stubService{}

	recorder := serve(service, http.MethodPut, "/api/load-jobs/7",
		`{"name":"demo","executor_host_id":4,"executor_mode":"set","executor_host_ids":[5,0,5,2],"config":{"sources":[{"name":"demo","type":"syslog","receiver":{"host":"127.0.0.1","port":514,"transport":"udp"},"generation":{"eps":1,"template":{"body":"x"}}}]}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	saved := service.savedJob
	if saved.ExecutorMode != domainloadjob.ExecutorModeSet || saved.ExecutorHostID != 0 {
		t.Fatalf("saved job = %+v", saved)
	}
	if len(saved.ExecutorHostIDs) != 3 || saved.ExecutorHostIDs[0] != 0 || saved.ExecutorHostIDs[1] != 2 || saved.ExecutorHostIDs[2] != 5 {
		t.Fatalf("host ids = %v, want them deduplicated and sorted", saved.ExecutorHostIDs)
	}
}

func TestSaveRefusesAnEmptySetOfExecutors(t *testing.T) {
	recorder := serve(&stubService{}, http.MethodPut, "/api/load-jobs/7",
		`{"name":"demo","executor_mode":"set","config":{"sources":[{"name":"demo","type":"syslog","receiver":{"host":"127.0.0.1","port":514,"transport":"udp"},"generation":{"eps":1,"template":{"body":"x"}}}]}}`)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "executor_set_empty") {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestSaveAcceptsEveryExecutorButTheBuiltIn(t *testing.T) {
	service := &stubService{}

	recorder := serve(service, http.MethodPut, "/api/load-jobs/7",
		`{"name":"demo","executor_host_id":4,"executor_mode":"external","executor_host_ids":[3],"config":{"sources":[{"name":"demo","type":"syslog","receiver":{"host":"127.0.0.1","port":514,"transport":"udp"},"generation":{"eps":1,"template":{"body":"x"}}}]}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if saved := service.savedJob; saved.ExecutorMode != domainloadjob.ExecutorModeExternal || saved.ExecutorHostID != 0 || len(saved.ExecutorHostIDs) != 0 {
		t.Fatalf("saved job = %+v, external keeps no pinned host and no set", saved)
	}
}

func TestPlacementNamesTheHostsOfTheJournal(t *testing.T) {
	recorder := serve(&stubService{}, http.MethodGet, "/api/placement", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
	var response PlacementResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(response.Jobs) != 1 || len(response.Jobs[0].Slices) != 1 || response.Nodes == nil {
		t.Fatalf("response = %+v", response)
	}
	if len(response.Events) != 1 || response.Events[0].FromHost != "gen-2" || response.Events[0].ToHost != "" {
		t.Fatalf("events = %+v, want the journal with host names", response.Events)
	}
}

func TestPlacementStreamPushesDrainAtOnce(t *testing.T) {
	service := &stubService{drainedHost: -1}
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/placement/stream", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	read := func(timeout time.Duration) PlacementResponse {
		t.Helper()
		readCtx, cancelRead := context.WithTimeout(ctx, timeout)
		defer cancelRead()
		_, payload, err := conn.Read(readCtx)
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		var response PlacementResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return response
	}

	if first := read(2 * time.Second); len(first.Nodes) != 1 || first.Nodes[0].Draining {
		t.Fatalf("first frame nodes = %+v", first.Nodes)
	}
	request, _ := http.NewRequest(http.MethodPut, server.URL+"/api/placement/nodes/0/drain", strings.NewReader(`{"draining":true}`))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("drain: %v", err)
	}
	_ = response.Body.Close()
	if next := read(500 * time.Millisecond); len(next.Nodes) != 1 || !next.Nodes[0].Draining {
		t.Fatalf("frame after drain nodes = %+v", next.Nodes)
	}
}

func TestPlacementAlertsStreamDropsADrainedGeneratorAtOnce(t *testing.T) {
	service := &stubService{drainedHost: -1}
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/placement/alerts/stream", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()

	read := func(timeout time.Duration) PlacementAlertsResponse {
		t.Helper()
		readCtx, cancelRead := context.WithTimeout(ctx, timeout)
		defer cancelRead()
		_, payload, err := conn.Read(readCtx)
		if err != nil {
			t.Fatalf("read frame: %v", err)
		}
		var response PlacementAlertsResponse
		if err := json.Unmarshal(payload, &response); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return response
	}

	first := read(2 * time.Second)
	if first.Total != 2 || first.Usable != 1 || len(first.Alerts) != 1 || first.Alerts[0].Name != "gen-2" || first.Alerts[0].Reason != "offline" {
		t.Fatalf("first frame = %+v, want gen-2 offline", first)
	}
	request, _ := http.NewRequest(http.MethodPut, server.URL+"/api/placement/nodes/2/drain", strings.NewReader(`{"draining":true}`))
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("drain: %v", err)
	}
	_ = response.Body.Close()
	if next := read(500 * time.Millisecond); len(next.Alerts) != 0 || next.Alerts == nil {
		t.Fatalf("frame after drain = %+v, a drained generator is not an alert", next)
	}
}

func TestDrainAcceptsTheBuiltInGenerator(t *testing.T) {
	service := &stubService{drainedHost: -1}
	recorder := serve(service, http.MethodPut, "/api/placement/nodes/0/drain", `{"draining":true}`)
	if recorder.Code != http.StatusNoContent || service.drainedHost != 0 || !service.draining {
		t.Fatalf("status = %d host = %d draining = %t", recorder.Code, service.drainedHost, service.draining)
	}
	recorder = serve(service, http.MethodPut, "/api/placement/nodes/-3/drain", `{"draining":true}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, a negative host id must be refused", recorder.Code)
	}
}

func TestMoveJobsAcceptsTheNoFolderID(t *testing.T) {
	service := &stubService{movedFolder: -1}
	recorder := serve(service, http.MethodPut, "/api/load-job-folders/0/jobs", `{"job_ids":[3,4]}`)
	if recorder.Code != http.StatusOK || service.movedFolder != 0 || len(service.movedJobs) != 2 {
		t.Fatalf("status = %d folder = %d jobs = %v", recorder.Code, service.movedFolder, service.movedJobs)
	}
	if !strings.Contains(recorder.Body.String(), `"moved":2`) {
		t.Fatalf("body = %s", recorder.Body.String())
	}
	recorder = serve(service, http.MethodPut, "/api/load-job-folders/-1/jobs", `{"job_ids":[3]}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, a negative folder id must be refused", recorder.Code)
	}
}

func TestFolderErrorsKeepTheirStatus(t *testing.T) {
	service := &stubService{err: domainloadjob.FolderNameConflict("steps")}
	recorder := serve(service, http.MethodPost, "/api/load-job-folders", `{"name":"steps"}`)
	if recorder.Code != http.StatusConflict || !strings.Contains(recorder.Body.String(), "load_job_folder_exists") {
		t.Fatalf("status = %d body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestSummariesCarryTheFolder(t *testing.T) {
	service := &stubService{summaries: []domainloadjob.Summary{{ID: 1, Name: "a", FolderID: 5}, {ID: 2, Name: "b"}}}
	recorder := serve(service, http.MethodGet, "/api/load-jobs/list", "")
	var payload struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.Items[0]["folder_id"] != float64(5) {
		t.Fatalf("folder_id = %v", payload.Items[0]["folder_id"])
	}
	if _, ok := payload.Items[1]["folder_id"]; ok {
		t.Fatalf("a job outside of any folder must not carry folder_id: %v", payload.Items[1])
	}
}
