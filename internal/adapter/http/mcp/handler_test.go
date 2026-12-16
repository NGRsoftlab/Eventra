package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"epsgen/internal/domain"
	domainauth "epsgen/internal/domain/auth"
	"epsgen/internal/domain/identity"
	domainloadjob "epsgen/internal/domain/loadjob"
	domainplaceholder "epsgen/internal/domain/placeholder"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/executor"
	loadjobusecase "epsgen/internal/usecase/loadjob"
	templateusecase "epsgen/internal/usecase/template"
)

type stubLoadJobs struct {
	views      map[int64]domainloadjob.View
	sentCfg    executor.Config
	sentIndex  int
	sentCount  int
	sentHostID int64
	started    []int64
	saved      domainloadjob.Job
	sendErr    error
}

func (s *stubLoadJobs) Summaries(context.Context) ([]domainloadjob.Summary, error) {
	return []domainloadjob.Summary{{ID: 1, Name: "syslog-load", State: domainloadjob.StateStopped}}, nil
}

func (s *stubLoadJobs) Get(_ context.Context, id int64) (domainloadjob.View, error) {
	view, ok := s.views[id]
	if !ok {
		return domainloadjob.View{}, domain.ErrNotFound
	}
	return view, nil
}

func (s *stubLoadJobs) Create(_ context.Context, job domainloadjob.Job) (domainloadjob.View, error) {
	s.saved = job
	return domainloadjob.View{ID: 7, Name: job.Name, State: job.State}, nil
}

func (s *stubLoadJobs) Save(_ context.Context, id int64, job domainloadjob.Job, _ bool) (domainloadjob.View, error) {
	s.saved = job
	return domainloadjob.View{ID: id, Name: job.Name}, nil
}

func (s *stubLoadJobs) Start(_ context.Context, id int64) (domainloadjob.View, error) {
	s.started = append(s.started, id)
	return domainloadjob.View{ID: id, State: domainloadjob.StateRunning, Running: true}, nil
}

func (s *stubLoadJobs) Restart(_ context.Context, id int64) (domainloadjob.View, error) {
	return domainloadjob.View{ID: id, Running: true}, nil
}

func (s *stubLoadJobs) Stop(_ context.Context, id int64) (domainloadjob.View, error) {
	return domainloadjob.View{ID: id, State: domainloadjob.StateStopped}, nil
}

func (s *stubLoadJobs) Preview(_ context.Context, cfg executor.Config, count int) ([]domainloadjob.PreviewPayload, error) {
	return []domainloadjob.PreviewPayload{{Payload: "draft:" + cfg.Sources[0].Receiver.Host}}, nil
}

func (s *stubLoadJobs) PreviewSaved(_ context.Context, id int64, count int) ([]domainloadjob.PreviewPayload, error) {
	return []domainloadjob.PreviewPayload{{Payload: "saved"}}, nil
}

func (s *stubLoadJobs) SendBatch(_ context.Context, cfg executor.Config, sourceIndex int, count int, hostID int64) (int, error) {
	s.sentCfg, s.sentIndex, s.sentCount, s.sentHostID = cfg, sourceIndex, count, hostID
	if s.sendErr != nil {
		return 0, s.sendErr
	}
	return count, nil
}

func (s *stubLoadJobs) Executors() []domainloadjob.ExecutorOption {
	return []domainloadjob.ExecutorOption{{ID: 0, Name: "built-in", Available: true}}
}

func (s *stubLoadJobs) Runs(context.Context, int64, int) ([]loadjobusecase.RunView, error) {
	return nil, nil
}

type stubTemplates struct{}

func (stubTemplates) List(_ context.Context, kind string, group string, limit int, offset int) (templateusecase.Page, error) {
	return templateusecase.Page{
		Items: []domaintemplate.Summary{{ID: 3, Name: "ssh-login", Group: group, Kind: kind}},
		Count: 1, Total: 1, Limit: limit, Offset: offset,
	}, nil
}

func (stubTemplates) Get(_ context.Context, id int64) (domaintemplate.Template, error) {
	return domaintemplate.Template{ID: id, Name: "ssh-login", Body: "login {user}"}, nil
}

func (stubTemplates) Create(_ context.Context, item domaintemplate.Template) (domaintemplate.Template, error) {
	if item.Name == "ssh-login" {
		return domaintemplate.Template{}, domaintemplate.NameConflict(item.Name)
	}
	item.ID = 11
	return item, nil
}

func (stubTemplates) Update(_ context.Context, id int64, item domaintemplate.Template) (domaintemplate.Template, error) {
	if id != 3 {
		return domaintemplate.Template{}, domain.ErrNotFound
	}
	item.ID = id
	return item, nil
}

func (stubTemplates) Preview(_ context.Context, body string, _ bool) (string, error) {
	return strings.ReplaceAll(body, "{user}", "alice"), nil
}

func (stubTemplates) PreviewSaved(context.Context, int64, bool) (string, error) {
	return "login alice", nil
}

type stubPlaceholders struct {
	saved   domainplaceholder.Rule
	savedID int64
}

func (*stubPlaceholders) List(context.Context, string) ([]domainplaceholder.Placeholder, error) {
	return []domainplaceholder.Placeholder{
		{Name: "user", Token: "{user}", Local: true},
		{ID: 2, Name: "tenant", Token: "{tenant}", Rule: json.RawMessage(`"lab"`)},
	}, nil
}

func (*stubPlaceholders) Preview(_ context.Context, rule domainplaceholder.Rule) (string, error) {
	return rule.Example(1), nil
}

func (s *stubPlaceholders) Create(_ context.Context, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error) {
	s.saved = rule
	rule.ID = 9
	return rule.Describe(), nil
}

func (s *stubPlaceholders) Update(_ context.Context, id int64, rule domainplaceholder.Rule) (domainplaceholder.Placeholder, error) {
	s.saved, s.savedID = rule, id
	rule.ID = id
	return rule.Describe(), nil
}

type policyAccess struct{}

func (policyAccess) Allow(user identity.User, path string) bool {
	return domainauth.AllowPath(user.Roles, path)
}

func newTestHandler(jobs *stubLoadJobs) http.Handler {
	return newTestHandlerWith(jobs, &stubPlaceholders{})
}

func newTestHandlerWith(jobs *stubLoadJobs, placeholders *stubPlaceholders) http.Handler {
	if jobs == nil {
		jobs = &stubLoadJobs{}
	}
	handler := NewHandler(jobs, stubTemplates{}, placeholders, policyAccess{}, Options{Version: "test"})
	mux := http.NewServeMux()
	handler.Register(mux)
	return mux
}

func asUser(r *http.Request, roles ...string) *http.Request {
	return r.WithContext(identity.WithActor(r.Context(), identity.Actor{
		User: identity.User{ID: 1, Username: "tester", Roles: roles, Active: true},
	}))
}

func post(t *testing.T, handler http.Handler, body string, roles ...string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	if len(roles) == 0 {
		roles = []string{domainauth.RoleOperator}
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, asUser(request, roles...))
	return recorder
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *RPCError       `json:"error"`
}

func decodeReply(t *testing.T, recorder *httptest.ResponseRecorder) rpcReply {
	t.Helper()
	var reply rpcReply
	if err := json.Unmarshal(recorder.Body.Bytes(), &reply); err != nil {
		t.Fatalf("decode reply %q: %v", recorder.Body.String(), err)
	}
	return reply
}

func callTool(t *testing.T, handler http.Handler, name string, arguments string, roles ...string) callToolResult {
	t.Helper()
	recorder := post(t, handler, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"`+name+`","arguments":`+arguments+`}}`, roles...)
	if recorder.Code != http.StatusOK {
		t.Fatalf("tools/call status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	reply := decodeReply(t, recorder)
	if reply.Error != nil {
		t.Fatalf("tools/call error = %+v", reply.Error)
	}
	var result callToolResult
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("decode tool result: %v", err)
	}
	return result
}

func TestInitializeNegotiatesProtocolVersion(t *testing.T) {
	handler := newTestHandler(nil)
	cases := map[string]string{
		"2025-06-18": "2025-06-18",
		"2025-03-26": "2025-03-26",
		"2099-01-01": latestProtocolVersion,
	}
	for requested, want := range cases {
		recorder := post(t, handler, `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"`+requested+`","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`)
		if recorder.Code != http.StatusOK {
			t.Fatalf("initialize status = %d", recorder.Code)
		}
		if got := recorder.Header().Get("Content-Type"); got != "application/json" {
			t.Fatalf("content type = %q", got)
		}
		if recorder.Header().Get("Mcp-Session-Id") != "" {
			t.Fatal("stateless server must not issue a session id")
		}
		reply := decodeReply(t, recorder)
		if string(reply.ID) != `"init"` {
			t.Fatalf("id = %s, want the request id echoed", reply.ID)
		}
		var result initializeResult
		if err := json.Unmarshal(reply.Result, &result); err != nil {
			t.Fatalf("decode initialize: %v", err)
		}
		if result.ProtocolVersion != want {
			t.Fatalf("requested %s, got %s, want %s", requested, result.ProtocolVersion, want)
		}
		if result.ServerInfo.Name != serverName || result.ServerInfo.Version != "test" {
			t.Fatalf("server info = %+v", result.ServerInfo)
		}
	}
}

func TestNotificationsAndRepliesAreAccepted(t *testing.T) {
	handler := newTestHandler(nil)
	for _, body := range []string{
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`,
		`{"jsonrpc":"2.0","id":9,"result":{}}`,
	} {
		recorder := post(t, handler, body)
		if recorder.Code != http.StatusAccepted || recorder.Body.Len() != 0 {
			t.Fatalf("%s: status = %d body = %q, want 202 without body", body, recorder.Code, recorder.Body.String())
		}
	}
}

func TestPingAndUnknownMethod(t *testing.T) {
	handler := newTestHandler(nil)
	reply := decodeReply(t, post(t, handler, `{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	if reply.Error != nil || string(reply.Result) != "{}" {
		t.Fatalf("ping reply = %+v result=%s", reply.Error, reply.Result)
	}
	reply = decodeReply(t, post(t, handler, `{"jsonrpc":"2.0","id":2,"method":"resources/list"}`))
	if reply.Error == nil || reply.Error.Code != codeMethodNotFound {
		t.Fatalf("resources/list error = %+v, want method not found", reply.Error)
	}
}

func TestMalformedMessages(t *testing.T) {
	handler := newTestHandler(nil)
	cases := []struct {
		body string
		code int
	}{
		{`{"jsonrpc":"2.0","id":1,`, codeParseError},
		{`{"jsonrpc":"1.0","id":1,"method":"ping"}`, codeInvalidRequest},
		{`{"jsonrpc":"2.0","id":null,"method":"ping"}`, codeInvalidRequest},
		{`{"jsonrpc":"2.0","id":{"x":1},"method":"ping"}`, codeInvalidRequest},
	}
	for _, item := range cases {
		recorder := post(t, handler, item.body)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s: status = %d, want 400", item.body, recorder.Code)
		}
		reply := decodeReply(t, recorder)
		if reply.Error == nil || reply.Error.Code != item.code {
			t.Fatalf("%s: error = %+v, want code %d", item.body, reply.Error, item.code)
		}
	}
}

func TestTransportRules(t *testing.T) {
	handler := newTestHandler(nil)

	get := httptest.NewRecorder()
	handler.ServeHTTP(get, asUser(httptest.NewRequest(http.MethodGet, "/api/mcp", nil), domainauth.RoleOperator))
	if get.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", get.Code)
	}

	wrongVersion := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	wrongVersion.Header.Set("Content-Type", "application/json")
	wrongVersion.Header.Set(protocolHeader, "1999-01-01")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, asUser(wrongVersion, domainauth.RoleOperator))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unsupported protocol header status = %d, want 400", recorder.Code)
	}

	foreign := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	foreign.Header.Set("Content-Type", "application/json")
	foreign.Header.Set("Origin", "https://evil.example")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, asUser(foreign, domainauth.RoleOperator))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("foreign origin status = %d, want 403", recorder.Code)
	}

	sameOrigin := httptest.NewRequest(http.MethodPost, "http://console.local/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	sameOrigin.Header.Set("Content-Type", "application/json")
	sameOrigin.Header.Set("Origin", "http://console.local")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, asUser(sameOrigin, domainauth.RoleOperator))
	if recorder.Code != http.StatusOK {
		t.Fatalf("same origin status = %d, want 200", recorder.Code)
	}

	plain := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	plain.Header.Set("Content-Type", "text/plain")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, asUser(plain, domainauth.RoleOperator))
	if recorder.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain status = %d, want 415", recorder.Code)
	}

	sseOnly := httptest.NewRequest(http.MethodPost, "/api/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	sseOnly.Header.Set("Content-Type", "application/json")
	sseOnly.Header.Set("Accept", "text/event-stream")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, asUser(sseOnly, domainauth.RoleOperator))
	if recorder.Code != http.StatusNotAcceptable {
		t.Fatalf("SSE-only accept status = %d, want 406", recorder.Code)
	}
}

func TestBatchAnswersOnlyRequests(t *testing.T) {
	handler := newTestHandler(nil)
	recorder := post(t, handler, `[{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"nope"}]`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("batch status = %d", recorder.Code)
	}
	var replies []rpcReply
	if err := json.Unmarshal(recorder.Body.Bytes(), &replies); err != nil {
		t.Fatalf("decode batch: %v", err)
	}
	if len(replies) != 2 || string(replies[0].ID) != "1" || replies[1].Error == nil {
		t.Fatalf("batch replies = %s", recorder.Body.String())
	}
}

func toolNames(t *testing.T, handler http.Handler, roles ...string) map[string]toolDescriptor {
	t.Helper()
	reply := decodeReply(t, post(t, handler, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, roles...))
	var result listToolsResult
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := map[string]toolDescriptor{}
	for _, item := range result.Tools {
		names[item.Name] = item
	}
	return names
}

func TestToolsFollowRoles(t *testing.T) {
	handler := newTestHandler(nil)
	operator := toolNames(t, handler, domainauth.RoleOperator)
	for _, name := range []string{"list_templates", "render_template", "create_template", "update_template",
		"create_placeholder", "update_placeholder", "preview_placeholder", "list_load_jobs", "start_load_job", "send_events"} {
		if _, ok := operator[name]; !ok {
			t.Fatalf("operator must see %s", name)
		}
	}
	for name, item := range operator {
		var schema map[string]any
		if err := json.Unmarshal(item.InputSchema, &schema); err != nil || schema["type"] != "object" {
			t.Fatalf("%s input schema is not an object schema: %v", name, err)
		}
	}
	if send := operator["send_events"]; send.Annotations.ReadOnlyHint || !send.Annotations.OpenWorldHint {
		t.Fatalf("send_events annotations = %+v", send.Annotations)
	}
	if list := operator["list_load_jobs"]; !list.Annotations.ReadOnlyHint || list.Annotations.DestructiveHint {
		t.Fatalf("list_load_jobs annotations = %+v", list.Annotations)
	}
	if ssh := toolNames(t, handler, domainauth.RoleSSH); len(ssh) != 0 {
		t.Fatalf("ssh role must see no tools, got %d", len(ssh))
	}
	reply := decodeReply(t, post(t, handler,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_load_jobs","arguments":{}}}`, domainauth.RoleSSH))
	if reply.Error == nil || reply.Error.Code != codeInvalidParams {
		t.Fatalf("hidden tool call error = %+v, want unknown tool", reply.Error)
	}
}

func TestCallToolReturnsStructuredContent(t *testing.T) {
	handler := newTestHandler(nil)
	result := callTool(t, handler, "render_template", `{"body":"login {user}"}`)
	if result.IsError {
		t.Fatalf("render_template failed: %+v", result.Content)
	}
	var rendered RenderedEvent
	if err := json.Unmarshal(result.StructuredContent, &rendered); err != nil || rendered.Rendered != "login alice" {
		t.Fatalf("structured content = %s", result.StructuredContent)
	}
	if len(result.Content) != 1 || result.Content[0].Type != "text" || result.Content[0].Text != string(result.StructuredContent) {
		t.Fatalf("text content must mirror structured content: %+v", result.Content)
	}
}

func TestToolErrorsAreResults(t *testing.T) {
	handler := newTestHandler(nil)
	cases := []struct {
		name string
		args string
		want string
	}{
		{"render_template", `{}`, "template_id or body is required"},
		{"render_template", `{"bodyy":"x"}`, "invalid arguments"},
		{"get_load_job", `{"id":404}`, "not_found"},
		{"send_events", `{"job_id":1,"config":{"sources":[]}}`, "either job_id or config"},
		{"send_events", `{"config":{"sources":[]},"count":21}`, "at most 20"},
	}
	for _, item := range cases {
		result := callTool(t, handler, item.name, item.args)
		if !result.IsError || len(result.Content) != 1 || !strings.Contains(result.Content[0].Text, item.want) {
			t.Fatalf("%s %s: result = %+v, want error containing %q", item.name, item.args, result, item.want)
		}
	}
}

func TestSendEventsFromSavedJobUsesItsGenerator(t *testing.T) {
	jobs := &stubLoadJobs{views: map[int64]domainloadjob.View{
		4: {ID: 4, Name: "pinned", ExecutorHostID: 2, Config: executor.Config{
			Sources: []executor.SourceConfig{
				{Type: "syslog", Receiver: executor.ReceiverConfig{Host: "10.0.0.1", Port: 514, Transport: "udp"}},
				{Type: "syslog", Receiver: executor.ReceiverConfig{Host: "10.0.0.2", Port: 514, Transport: "udp"}},
			},
		}},
	}}
	handler := newTestHandler(jobs)
	result := callTool(t, handler, "send_events", `{"job_id":4,"source_index":1,"count":3}`)
	if result.IsError {
		t.Fatalf("send_events failed: %+v", result.Content)
	}
	if jobs.sentHostID != 2 || jobs.sentIndex != 1 || jobs.sentCount != 3 || jobs.sentCfg.Name != "pinned" {
		t.Fatalf("sent host=%d index=%d count=%d name=%q", jobs.sentHostID, jobs.sentIndex, jobs.sentCount, jobs.sentCfg.Name)
	}
	result = callTool(t, handler, "send_events", `{"job_id":4,"executor_host_id":0}`)
	if result.IsError || jobs.sentHostID != 0 || jobs.sentCount != 1 {
		t.Fatalf("explicit built-in generator: host=%d count=%d result=%+v", jobs.sentHostID, jobs.sentCount, result)
	}
	result = callTool(t, handler, "send_events", `{"job_id":4,"source_index":5}`)
	if !result.IsError || !strings.Contains(result.Content[0].Text, "out of range") {
		t.Fatalf("out of range source: %+v", result)
	}
	jobs.sendErr = domain.New(domain.KindUpstream, "send_failed", "connection refused")
	result = callTool(t, handler, "send_events", `{"job_id":4}`)
	if !result.IsError || result.Content[0].Text != "send_failed: connection refused" {
		t.Fatalf("send failure: %+v", result)
	}
}

func TestCreateLoadJobValidatesConfig(t *testing.T) {
	jobs := &stubLoadJobs{}
	handler := newTestHandler(jobs)
	result := callTool(t, handler, "create_load_job",
		`{"name":"from-mcp","config":{"sources":[{"type":"syslog","receiver":{"host":"10.0.0.1","port":514,"transport":"udp"},"generation":{"eps":10,"template":{"name":"ssh-login"}}}]}}`)
	if result.IsError {
		t.Fatalf("create_load_job failed: %+v", result.Content)
	}
	if jobs.saved.Name != "from-mcp" || jobs.saved.State != domainloadjob.StateStopped || len(jobs.saved.Config) == 0 {
		t.Fatalf("saved job = %+v", jobs.saved)
	}
	result = callTool(t, handler, "create_load_job", `{"name":"broken","config":{"sources":[{"type":"beats","receiver":{"host":"10.0.0.1","port":5044,"transport":"udp"}}]}}`)
	if !result.IsError {
		t.Fatal("beats over udp must be rejected")
	}
}

func TestTemplateTools(t *testing.T) {
	handler := newTestHandler(nil)
	result := callTool(t, handler, "create_template",
		`{"name":" vpn-login ","group":"vpn","description":"VPN login","body":"login {user}"}`)
	if result.IsError {
		t.Fatalf("create_template failed: %+v", result.Content)
	}
	var created TemplateItem
	if err := json.Unmarshal(result.StructuredContent, &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Item.ID != 11 || created.Item.Name != "vpn-login" || created.Item.Group != "vpn" {
		t.Fatalf("created = %+v", created.Item)
	}
	result = callTool(t, handler, "update_template", `{"id":3,"name":"ssh-login","group":"ssh","body":"login {user} ok"}`)
	if result.IsError {
		t.Fatalf("update_template failed: %+v", result.Content)
	}
	cases := []struct {
		name string
		args string
		want string
	}{
		{"create_template", `{"name":"ssh-login","group":"ssh","body":"x"}`, "name_conflict"},
		{"create_template", `{"name":"x","body":"x"}`, "group is required"},
		{"create_template", `{"id":3,"name":"x","group":"g","body":"x"}`, "use update_template"},
		{"update_template", `{"name":"x","group":"g","body":"x"}`, "id is required"},
		{"update_template", `{"id":404,"name":"x","group":"g","body":"x"}`, "not_found"},
	}
	for _, item := range cases {
		result := callTool(t, handler, item.name, item.args)
		if !result.IsError || !strings.Contains(result.Content[0].Text, item.want) {
			t.Fatalf("%s %s: result = %+v, want error containing %q", item.name, item.args, result, item.want)
		}
	}
}

func TestPlaceholderTools(t *testing.T) {
	placeholders := &stubPlaceholders{}
	handler := newTestHandlerWith(nil, placeholders)

	result := callTool(t, handler, "list_placeholders", `{}`)
	var list PlaceholderList
	if err := json.Unmarshal(result.StructuredContent, &list); err != nil || list.Count != 2 {
		t.Fatalf("list = %s", result.StructuredContent)
	}
	if custom := list.Items[1]; custom.ID != 2 || string(custom.Rule) != `"lab"` {
		t.Fatalf("custom placeholder must expose id and rule: %+v", custom)
	}

	result = callTool(t, handler, "preview_placeholder", `{"name":"site","rule":["msk"]}`)
	var example PlaceholderExample
	if err := json.Unmarshal(result.StructuredContent, &example); err != nil || example.Example != "msk" {
		t.Fatalf("preview = %s %+v", result.StructuredContent, result.Content)
	}

	result = callTool(t, handler, "create_placeholder",
		`{"name":"site","description":" Площадка ","rule":{"type":"template","value":"dc-{rand.int:1:1}"}}`)
	if result.IsError {
		t.Fatalf("create_placeholder failed: %+v", result.Content)
	}
	var created PlaceholderItem
	if err := json.Unmarshal(result.StructuredContent, &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Item.ID != 9 || created.Item.Token != "{site}" || created.Item.Example != "dc-1" ||
		created.Item.Category != domainplaceholder.DefaultCategory || placeholders.saved.Description != "Площадка" {
		t.Fatalf("created = %+v saved = %+v", created.Item, placeholders.saved)
	}

	result = callTool(t, handler, "update_placeholder", `{"id":2,"name":"tenant","category":"Org","rule":"prod"}`)
	if result.IsError || placeholders.savedID != 2 || placeholders.saved.Category != "Org" {
		t.Fatalf("update_placeholder: result = %+v saved = %+v", result, placeholders.saved)
	}

	cases := []struct {
		name string
		args string
		want string
	}{
		{"create_placeholder", `{"name":"bad name","rule":"x"}`, "name must contain only"},
		{"create_placeholder", `{"name":"site"}`, "rule is required"},
		{"create_placeholder", `{"name":"site","rule":null}`, "rule is required"},
		{"create_placeholder", `{"name":"site","rule":{"type":"regex","value":"x"}}`, "unknown rule type"},
		{"create_placeholder", `{"name":"site","rule":{"type":"template","value":"{rand.nope:3}"}}`, "unsupported template token"},
		{"create_placeholder", `{"id":2,"name":"site","rule":"x"}`, "use update_placeholder"},
		{"update_placeholder", `{"name":"site","rule":"x"}`, "id is required"},
	}
	for _, item := range cases {
		result := callTool(t, handler, item.name, item.args)
		if !result.IsError || !strings.Contains(result.Content[0].Text, item.want) {
			t.Fatalf("%s %s: result = %+v, want error containing %q", item.name, item.args, result, item.want)
		}
	}
}
