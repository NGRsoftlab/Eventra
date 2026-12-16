package script

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domainremotehost "epsgen/internal/domain/remotehost"
	domainscript "epsgen/internal/domain/script"

	"github.com/coder/websocket"
)

type stubService struct {
	active           []domainscript.Run
	file             domainscript.File
	created          domainscript.Script
	uploaded         []domainscript.File
	deletedDirectory string
	renamedFrom      string
	renamedTo        string
}

func (s *stubService) List(context.Context) ([]domainscript.Script, error) { return nil, nil }
func (s *stubService) Get(context.Context, int64) (domainscript.Script, error) {
	return domainscript.Script{}, nil
}
func (s *stubService) Create(_ context.Context, item domainscript.Script) (domainscript.Script, error) {
	s.created = item
	return item, nil
}
func (s *stubService) Update(_ context.Context, _ int64, item domainscript.Script) (domainscript.Script, error) {
	return item, nil
}
func (s *stubService) Delete(context.Context, int64) error { return nil }
func (s *stubService) File(context.Context, int64, string) (domainscript.File, error) {
	return s.file, nil
}
func (s *stubService) PutFiles(_ context.Context, id int64, files []domainscript.File) (domainscript.Script, error) {
	s.uploaded = files
	return domainscript.Script{ID: id, Name: "demo", Files: files}, nil
}
func (s *stubService) DeleteFile(context.Context, int64, string) (domainscript.Script, error) {
	return domainscript.Script{}, nil
}
func (s *stubService) RenameFile(context.Context, int64, string, string) (domainscript.Script, error) {
	return domainscript.Script{}, nil
}
func (s *stubService) DeleteDirectory(_ context.Context, id int64, path string) (domainscript.Script, error) {
	s.deletedDirectory = path
	return domainscript.Script{ID: id}, nil
}
func (s *stubService) RenameDirectory(_ context.Context, id int64, oldPath, newPath string) (domainscript.Script, error) {
	s.renamedFrom = oldPath
	s.renamedTo = newPath
	return domainscript.Script{ID: id}, nil
}
func (s *stubService) ListRuns(context.Context, int64, int) ([]domainscript.Run, error) {
	return nil, nil
}
func (s *stubService) Start(context.Context, int64) (domainscript.Run, error) {
	return domainscript.Run{}, nil
}
func (s *stubService) Stop(context.Context, string) (domainscript.Run, error) {
	return domainscript.Run{}, nil
}
func (s *stubService) GetRun(context.Context, string) (domainscript.Run, error) {
	return domainscript.Run{}, nil
}
func (s *stubService) ActiveRuns(context.Context) ([]domainscript.Run, error) {
	return s.active, nil
}
func (s *stubService) Subscribe(context.Context, string, int) (domainscript.Run, domainscript.Subscription, error) {
	return domainscript.Run{}, domainscript.Subscription{}, nil
}
func (s *stubService) RunnerStatus(string) (domainscript.RunStatus, bool) {
	return domainscript.RunStatus{}, false
}
func (s *stubService) Attach(string, int) domainscript.TerminalAttachment {
	return domainscript.TerminalAttachment{Cancel: func() {}}
}
func (s *stubService) Write(string, []byte) error    { return nil }
func (s *stubService) Resize(string, int, int) error { return nil }

type stubRunnerCatalog struct {
	hosts []domainremotehost.Host
}

func (s stubRunnerCatalog) List(context.Context) ([]domainremotehost.Host, error) {
	return s.hosts, nil
}

func TestRunnerListContainsLocalAndInstalledHosts(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(&stubService{}, nil, stubRunnerCatalog{hosts: []domainremotehost.Host{
		domainremotehost.Local(),
		{ID: 7, Name: "runner-1", ScriptRunnerState: domainremotehost.StateInstalled},
		{ID: 8, Name: "not-installed", ScriptRunnerState: domainremotehost.StateNew},
	}}).Register(mux)

	response := httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/scripts/runners", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var body RunnerListResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Count != 2 || !body.Items[0].Local || body.Items[1].ID != 7 {
		t.Fatalf("body = %+v", body)
	}
}

func TestCreateAcceptsLaunchParameters(t *testing.T) {
	service := &stubService{}
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)
	request := httptest.NewRequest(http.MethodPost, "/api/scripts", bytes.NewBufferString(`{
		"name":"launch-params",
		"entrypoint":"main.py",
		"files":[{"name":"main.py","content":"print('ok')"}],
		"environment":[{"enabled":true,"name":"PORT","value":"8443"}],
		"arguments":"--title \"hello world\""
	}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body = %s", response.Code, response.Body.String())
	}
	if len(service.created.Environment) != 1 || service.created.Environment[0].Name != "PORT" || service.created.Arguments == "" {
		t.Fatalf("launch parameters = %+v %q", service.created.Environment, service.created.Arguments)
	}
}

func TestUploadAndDownloadBinaryFile(t *testing.T) {
	service := &stubService{file: domainscript.File{Name: "certs/client.crt", Content: []byte{0, 1, 2, 255}}}
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file:certs%2Fclient.crt", "client.crt")
	if err != nil {
		t.Fatalf("create multipart: %v", err)
	}
	if _, err := part.Write(service.file.Content); err != nil {
		t.Fatalf("write multipart: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/api/scripts/7/files", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("upload status = %d, body = %s", response.Code, response.Body.String())
	}
	if len(service.uploaded) != 1 || service.uploaded[0].Name != "certs/client.crt" || !bytes.Equal(service.uploaded[0].Content, service.file.Content) {
		t.Fatalf("uploaded = %+v", service.uploaded)
	}

	response = httptest.NewRecorder()
	mux.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/scripts/7/files/certs%2Fclient.crt", nil))
	if response.Code != http.StatusOK || !bytes.Equal(response.Body.Bytes(), service.file.Content) {
		t.Fatalf("download status = %d, body = %v", response.Code, response.Body.Bytes())
	}
}

func TestDirectoryOperations(t *testing.T) {
	service := &stubService{}
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)

	rename := httptest.NewRequest(http.MethodPost, "/api/scripts/7/directories/rename", bytes.NewBufferString(`{"path":"src","new_path":"app"}`))
	rename.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, rename)
	if response.Code != http.StatusOK || service.renamedFrom != "src" || service.renamedTo != "app" {
		t.Fatalf("rename status = %d, paths = %q -> %q", response.Code, service.renamedFrom, service.renamedTo)
	}

	remove := httptest.NewRequest(http.MethodPost, "/api/scripts/7/directories/delete", bytes.NewBufferString(`{"path":"app/lib"}`))
	remove.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	mux.ServeHTTP(response, remove)
	if response.Code != http.StatusOK || service.deletedDirectory != "app/lib" {
		t.Fatalf("delete status = %d, path = %q", response.Code, service.deletedDirectory)
	}
}

func TestActiveRunsStreamOmitsLogTail(t *testing.T) {
	service := &stubService{active: []domainscript.Run{{
		ID: "run-1", ScriptID: 4, ScriptName: "collect", Status: domainscript.StatusRunning, LogTail: "line",
	}}}
	mux := http.NewServeMux()
	NewHandler(service, nil).Register(mux)
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/api/script-runs/active/stream", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	_, payload, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	var frame RunListResponse
	if err := json.Unmarshal(payload, &frame); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if frame.Count != 1 || frame.Items[0].ID != "run-1" || frame.Items[0].ScriptID != 4 || frame.Items[0].LogTail != "" {
		t.Fatalf("frame = %+v", frame)
	}
}
