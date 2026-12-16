package remotehost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainremotehost "epsgen/internal/domain/remotehost"
	"epsgen/internal/hostmetrics"
	"epsgen/internal/playbook"

	"github.com/coder/websocket"
)

type stubService struct {
	hosts       []domainremotehost.Host
	host        domainremotehost.Host
	created     domainremotehost.Host
	updated     domainremotehost.Host
	preflight   domainremotehost.Preflight
	health      domainremotehost.Health
	healthAll   []domainremotehost.Health
	healthCalls int
	metrics     []domainremotehost.Metrics
	run         domainremotehost.Run
	runs        []domainremotehost.Run
	err         error
	deletedID   int64
	deletedHard bool
	action      string
	actionID    int64
	component   string
	limit       int
	binary      bool
	digest      string
}

func (s *stubService) List(context.Context) ([]domainremotehost.Host, error) {
	return s.hosts, s.err
}

func (s *stubService) Get(context.Context, int64) (domainremotehost.Host, error) {
	return s.host, s.err
}

func (s *stubService) Create(_ context.Context, host domainremotehost.Host) (domainremotehost.Host, error) {
	if s.err != nil {
		return domainremotehost.Host{}, s.err
	}
	s.created = host
	return host, nil
}

func (s *stubService) Update(_ context.Context, _ int64, host domainremotehost.Host) (domainremotehost.Host, error) {
	if s.err != nil {
		return domainremotehost.Host{}, s.err
	}
	s.updated = host
	return host, nil
}

func (s *stubService) Delete(_ context.Context, id int64, force bool) error {
	s.deletedID = id
	s.deletedHard = force
	return s.err
}

func (s *stubService) Check(context.Context, int64) (domainremotehost.Preflight, error) {
	return s.preflight, s.err
}

func (s *stubService) Health(context.Context, int64) (domainremotehost.Health, error) {
	return s.health, s.err
}

func (s *stubService) HealthAll(context.Context) ([]domainremotehost.Health, error) {
	s.healthCalls++
	return s.healthAll, s.err
}

func (s *stubService) Metrics(context.Context) ([]domainremotehost.Metrics, error) {
	return s.metrics, s.err
}

func (s *stubService) MetricsFor(_ context.Context, id int64) (domainremotehost.Metrics, error) {
	if s.err != nil {
		return domainremotehost.Metrics{}, s.err
	}
	return domainremotehost.Metrics{HostID: id}, nil
}

func (s *stubService) Launch(_ context.Context, id int64, action string) (domainremotehost.Run, error) {
	if s.err != nil {
		return domainremotehost.Run{}, s.err
	}
	s.actionID = id
	s.action = action
	return s.run, nil
}

func (s *stubService) LaunchComponent(_ context.Context, id int64, component string, action string) (domainremotehost.Run, error) {
	s.component = component
	return s.Launch(context.Background(), id, action)
}

func (s *stubService) Runs(_ context.Context, limit int) ([]domainremotehost.Run, error) {
	s.limit = limit
	return s.runs, s.err
}

func (s *stubService) Run(context.Context, string) (domainremotehost.Run, error) {
	return s.run, s.err
}

func (s *stubService) StopRun(context.Context, string) (domainremotehost.Run, error) {
	return s.run, s.err
}

func (s *stubService) Subscribe(context.Context, string, int) (domainremotehost.Run, playbook.Subscription, error) {
	return s.run, playbook.Subscription{Cancel: func() {}}, s.err
}

func (s *stubService) BinaryAvailable() bool             { return s.binary }
func (s *stubService) BinaryPath() string                { return "/usr/lib/epsgen/epsgen-generator" }
func (s *stubService) BinaryDigest() string              { return s.digest }
func (s *stubService) ScriptRunnerBinaryAvailable() bool { return s.binary }
func (s *stubService) ScriptRunnerBinaryPath() string    { return "/usr/lib/epsgen/epsgen-script-runner" }
func (s *stubService) ScriptRunnerBinaryDigest() string  { return s.digest }

func newHandler(service Service) http.Handler {
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)
	return mux
}

func do(t *testing.T, handler http.Handler, method string, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestListReportsHostsAndBinaryAvailability(t *testing.T) {
	seen := time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC)
	service := &stubService{
		binary: true,
		hosts: []domainremotehost.Host{{
			ID: 1, Name: "gen-1", Host: "10.0.0.7", SSHPort: 22, Username: "deploy",
			HasSecret: true,
			State:     domainremotehost.StateInstalled, BinarySHA256: "abc", LastSeenAt: &seen,
		}},
	}
	response := do(t, newHandler(service), http.MethodGet, "/api/executors", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	var body HostListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Count != 1 || !body.BinaryAvailable {
		t.Fatalf("body = %+v", body)
	}
	item := body.Items[0]
	if item.Host != "10.0.0.7" || item.State != "installed" {
		t.Fatalf("item = %+v", item)
	}
	for _, leak := range []string{`"password"`, `"token"`, `"secret"`} {
		if strings.Contains(response.Body.String(), leak) {
			t.Fatalf("%s leaked into the response: %s", leak, response.Body.String())
		}
	}
}

func TestMetricsAreServedForEveryHost(t *testing.T) {
	service := &stubService{metrics: []domainremotehost.Metrics{
		{
			HostID: domainremotehost.LocalID, Name: domainremotehost.LocalName, Local: true, Available: true,
			Snapshot: hostmetrics.Snapshot{
				CollectedAt: time.Now().UTC(), Hostname: "epsgen-01", CPUCores: 8, CPUPercent: 42,
				MemTotalBytes: 1000, MemUsedBytes: 250,
			},
		},
		{HostID: 7, Name: "gen-1"},
	}}

	response := do(t, newHandler(service), http.MethodGet, "/api/executors/metrics", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", response.Code, response.Body.String())
	}
	var body MetricsListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Count != 2 {
		t.Fatalf("body = %+v", body)
	}
	local := body.Items[0]
	if !local.Local || !local.Available || local.CPUPercent != 42 || local.MemUsedPercent != 25 {
		t.Fatalf("local metrics = %+v", local)
	}
	if body.Items[1].Available || body.Items[1].CollectedAt != nil {
		t.Fatalf("an executor without telemetry must stay empty: %+v", body.Items[1])
	}
}

func TestCreateAcceptsOnlySSHHostSettings(t *testing.T) {
	service := &stubService{}
	handler := newHandler(service)

	response := do(t, handler, http.MethodPost, "/api/executors",
		`{"name":"gen-1","host":"10.0.0.7","ssh_port":2222,"username":"deploy","password":"s3cret"}`)
	if response.Code != http.StatusCreated {
		t.Fatalf("status = %d body = %s", response.Code, response.Body.String())
	}
	if service.created.SSHPort != 2222 {
		t.Fatalf("created = %+v", service.created)
	}
	if service.created.Password == nil || *service.created.Password != "s3cret" {
		t.Fatal("the password must reach the service")
	}
}

func TestDomainErrorsBecomeStatuses(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"conflict", domainremotehost.NameConflict("gen-1"), http.StatusConflict, "name_conflict"},
		{"binary", domainremotehost.ErrBinaryUnavailable, http.StatusServiceUnavailable, "executor_binary_unavailable"},
		{"not found", domain.ErrNotFound, http.StatusNotFound, ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			handler := newHandler(&stubService{err: testCase.err})
			response := do(t, handler, http.MethodPost, "/api/executors",
				`{"name":"gen-1","host":"10.0.0.7","username":"deploy","password":"x"}`)
			if response.Code != testCase.status {
				t.Fatalf("status = %d, want %d", response.Code, testCase.status)
			}
			if testCase.code == "" {
				return
			}
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if body.Error.Code != testCase.code {
				t.Fatalf("code = %q, want %q", body.Error.Code, testCase.code)
			}
		})
	}
}

func TestDeletePassesForce(t *testing.T) {
	service := &stubService{}
	handler := newHandler(service)

	if response := do(t, handler, http.MethodDelete, "/api/executors/5", ""); response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	if service.deletedID != 5 || service.deletedHard {
		t.Fatalf("delete = %d force=%t", service.deletedID, service.deletedHard)
	}

	if response := do(t, handler, http.MethodDelete, "/api/executors/5?force=true", ""); response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	if !service.deletedHard {
		t.Fatal("force=true must reach the service")
	}
}

func TestActionIsAcceptedAndReturnsTheRun(t *testing.T) {
	service := &stubService{run: domainremotehost.Run{
		ID: "run-1", HostID: 5, HostName: "gen-1", Action: domainremotehost.ActionInstall,
		Status: domainremotehost.StatusQueued,
		Steps: []domainremotehost.Step{
			{Name: "connect", Title: "SSH", Status: domainremotehost.StatusQueued},
		},
	}}
	response := do(t, newHandler(service), http.MethodPost, "/api/executors/5/actions",
		`{"action":"install","component":"script_runner"}`)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status = %d body = %s", response.Code, response.Body.String())
	}
	if service.actionID != 5 || service.action != "install" {
		t.Fatalf("action = %q on %d", service.action, service.actionID)
	}
	if service.component != domainremotehost.ComponentScriptRunner {
		t.Fatalf("component = %q", service.component)
	}
	var body RunEnvelope
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Run.ID != "run-1" || len(body.Run.Steps) != 1 || body.Run.Steps[0].Name != "connect" {
		t.Fatalf("run = %+v", body.Run)
	}
}

func TestPreflightAndHealthAreServed(t *testing.T) {
	service := &stubService{
		preflight: domainremotehost.Preflight{Reachable: true, OS: "Linux", Arch: "x86_64", Systemd: true, Sudo: true},
		health:    domainremotehost.Health{HostID: 5, Reachable: true, LatencyMS: 12, CheckedAt: time.Now().UTC()},
		healthAll: []domainremotehost.Health{{HostID: 5, Reachable: true}, {HostID: 6, Error: "нет ответа"}},
	}
	handler := newHandler(service)

	check := do(t, handler, http.MethodPost, "/api/executors/5/check", "")
	if check.Code != http.StatusOK {
		t.Fatalf("check status = %d", check.Code)
	}
	var info PreflightResponse
	if err := json.Unmarshal(check.Body.Bytes(), &info); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !info.Reachable || info.Arch != "x86_64" || !info.Systemd || !info.Sudo {
		t.Fatalf("preflight = %+v", info)
	}

	one := do(t, handler, http.MethodGet, "/api/executors/5/health", "")
	if one.Code != http.StatusOK {
		t.Fatalf("health status = %d", one.Code)
	}

	all := do(t, handler, http.MethodGet, "/api/executors/health", "")
	if all.Code != http.StatusOK {
		t.Fatalf("health list status = %d", all.Code)
	}
	var list HealthListResponse
	if err := json.Unmarshal(all.Body.Bytes(), &list); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if list.Count != 2 {
		t.Fatalf("health list = %+v", list)
	}
}

func TestRunRoutesDoNotCollideWithHostRoutes(t *testing.T) {
	service := &stubService{
		runs: []domainremotehost.Run{{ID: "run-1", HostID: 5, Status: domainremotehost.StatusSucceeded}},
		run:  domainremotehost.Run{ID: "run-1", HostID: 5, Status: domainremotehost.StatusSucceeded},
	}
	handler := newHandler(service)

	list := do(t, handler, http.MethodGet, "/api/executor-runs?limit=7", "")
	if list.Code != http.StatusOK {
		t.Fatalf("runs status = %d", list.Code)
	}
	if service.limit != 7 {
		t.Fatalf("limit = %d", service.limit)
	}

	single := do(t, handler, http.MethodGet, "/api/executor-runs/run-1", "")
	if single.Code != http.StatusOK {
		t.Fatalf("run status = %d", single.Code)
	}
	stop := do(t, handler, http.MethodPost, "/api/executor-runs/run-1/stop", "")
	if stop.Code != http.StatusOK {
		t.Fatalf("stop status = %d", stop.Code)
	}
}

func TestStreamEndsImmediatelyForAFinishedRun(t *testing.T) {
	service := &stubService{run: domainremotehost.Run{
		ID: "run-1", Status: domainremotehost.StatusSucceeded, LogTail: "готово",
	}}
	response := do(t, newHandler(service), http.MethodGet, "/api/executor-runs/run-1/stream", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	body := response.Body.String()
	if !strings.Contains(body, "event: tail") || !strings.Contains(body, "event: end") {
		t.Fatalf("stream = %q", body)
	}
}

func TestListFlagsExecutorsRunningAnOlderBinary(t *testing.T) {
	service := &stubService{
		binary: true,
		digest: "new-digest",
		hosts: []domainremotehost.Host{
			{ID: 1, Name: "stale", State: domainremotehost.StateInstalled, BinarySHA256: "old-digest"},
			{ID: 2, Name: "fresh", State: domainremotehost.StateInstalled, BinarySHA256: "new-digest"},
			{ID: 3, Name: "never-installed", State: domainremotehost.StateNew},
			{ID: 4, Name: "installed-before-digests", State: domainremotehost.StateInstalled},
		},
	}
	response := do(t, newHandler(service), http.MethodGet, "/api/executors", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	var body HostListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.BinarySHA256 != "new-digest" {
		t.Fatalf("the list must carry the digest shipped by this build, got %q", body.BinarySHA256)
	}
	if body.Outdated != 1 {
		t.Fatalf("outdated count = %d, want 1", body.Outdated)
	}

	byName := map[string]HostResponse{}
	for _, item := range body.Items {
		byName[item.Name] = item
	}
	if !byName["stale"].Outdated {
		t.Fatal("a host carrying an older binary must be flagged")
	}
	if byName["fresh"].Outdated {
		t.Fatal("a host on the current binary must not be flagged")
	}
	if byName["never-installed"].Outdated {
		t.Fatal("a host with nothing installed has nothing to update")
	}
	if byName["installed-before-digests"].Outdated {
		t.Fatal("an unknown digest must not raise a false alarm")
	}
}

func stateService() *stubService {
	return &stubService{
		hosts:     []domainremotehost.Host{{ID: 3, Name: "gen-3", State: "installed"}},
		healthAll: []domainremotehost.Health{{HostID: 3, Reachable: true}},
		runs: []domainremotehost.Run{
			{ID: "run-1", HostID: 3, Status: domainremotehost.StatusRunning, LogTail: "step 1"},
			{ID: "run-0", HostID: 3, Status: domainremotehost.StatusSucceeded, LogTail: "done"},
		},
	}
}

func TestStateStreamCarriesHostsHealthAndRuns(t *testing.T) {
	server := httptest.NewServer(newHandler(stateService()))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/executors/state/stream", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	_, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var state StateResponse
	if err := json.Unmarshal(payload, &state); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if state.Hosts.Count != 1 || state.Hosts.Items[0].ID != 3 {
		t.Fatalf("hosts = %+v", state.Hosts)
	}
	if state.Health.Count != 1 || !state.Health.Items[0].Reachable {
		t.Fatalf("health = %+v", state.Health)
	}
	if state.Runs.Count != 2 || state.Runs.Items[0].ID != "run-1" || state.Runs.Items[0].LogTail != "" {
		t.Fatalf("runs = %+v", state.Runs)
	}
}

func TestStateRechecksHealthOnlyWhenRunsChangeOrKicked(t *testing.T) {
	service := stateService()
	handler := NewHandler(service, nil)
	ctx := context.Background()
	for range 3 {
		if _, err := handler.stateSnapshot(ctx); err != nil {
			t.Fatalf("snapshot: %v", err)
		}
	}
	if service.healthCalls != 1 {
		t.Fatalf("health checked %d times for an unchanged state", service.healthCalls)
	}
	service.runs[0].Status = domainremotehost.StatusSucceeded
	if _, err := handler.stateSnapshot(ctx); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if service.healthCalls != 2 {
		t.Fatalf("finished run did not recheck health: %d", service.healthCalls)
	}
	handler.kickState()
	if _, err := handler.stateSnapshot(ctx); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if service.healthCalls != 3 {
		t.Fatalf("kick did not recheck health: %d", service.healthCalls)
	}
}
