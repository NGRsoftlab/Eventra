package template

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/render"
	templateusecase "epsgen/internal/usecase/template"
)

type memoryRepo struct {
	items  map[int64]domaintemplate.Template
	nextID int64
}

func newMemoryRepo(items ...domaintemplate.Template) *memoryRepo {
	repo := &memoryRepo{items: map[int64]domaintemplate.Template{}, nextID: 1}
	for _, item := range items {
		if item.ID == 0 {
			item.ID = repo.nextID
		}
		if item.ID >= repo.nextID {
			repo.nextID = item.ID + 1
		}
		repo.items[item.ID] = item
	}
	return repo
}

func (m *memoryRepo) List(context.Context) ([]domaintemplate.Template, error) {
	items := make([]domaintemplate.Template, 0, len(m.items))
	for _, item := range m.items {
		items = append(items, item)
	}
	return items, nil
}

func (m *memoryRepo) Summaries(context.Context) ([]domaintemplate.Summary, error) {
	items := make([]domaintemplate.Summary, 0, len(m.items))
	for _, item := range m.items {
		items = append(items, domaintemplate.Summary{
			ID:          item.ID,
			Name:        item.Name,
			Group:       item.Group,
			Kind:        item.Kind,
			Description: item.Description,
			CreatedAt:   item.CreatedAt,
			UpdatedAt:   item.UpdatedAt,
		})
	}
	return items, nil
}

func (m *memoryRepo) ByName(_ context.Context, name string) (domaintemplate.Template, error) {
	for _, item := range m.items {
		if item.Name == name {
			return item, nil
		}
	}
	return domaintemplate.Template{}, domain.ErrNotFound
}

func (m *memoryRepo) ByID(_ context.Context, id int64) (domaintemplate.Template, error) {
	item, ok := m.items[id]
	if !ok {
		return domaintemplate.Template{}, domain.ErrNotFound
	}
	return item, nil
}

func (m *memoryRepo) Insert(_ context.Context, item domaintemplate.Template) (domaintemplate.Template, error) {
	for _, existing := range m.items {
		if existing.Name == item.Name {
			return domaintemplate.Template{}, domain.ErrAlreadyExists
		}
	}
	if item.Kind == "" {
		item.Kind = domaintemplate.KindEvent
	}
	item.ID = m.nextID
	m.nextID++
	m.items[item.ID] = item
	return item, nil
}

func (m *memoryRepo) Update(_ context.Context, id int64, item domaintemplate.Template) (domaintemplate.Template, error) {
	existing, ok := m.items[id]
	if !ok {
		return domaintemplate.Template{}, domain.ErrNotFound
	}
	if item.Kind == "" {
		item.Kind = existing.Kind
	}
	item.ID = id
	m.items[id] = item
	return item, nil
}

func (m *memoryRepo) Delete(_ context.Context, id int64) error {
	if _, ok := m.items[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.items, id)
	return nil
}

type emptyOverrides struct{}

func (emptyOverrides) Compiled(context.Context) (render.CompiledOverrides, error) {
	return render.CompiledOverrides{}, nil
}

func newHandler(repo *memoryRepo) http.Handler {
	mux := http.NewServeMux()
	NewHandler(templateusecase.New(repo, emptyOverrides{}, nil)).Register(mux)
	return mux
}

func serve(handler http.Handler, method string, target string, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestTemplateListOmitsBodyAndGetReturnsIt(t *testing.T) {
	handler := newHandler(newMemoryRepo(domaintemplate.Template{
		ID:          42,
		Name:        "named_json",
		Group:       "json",
		Description: "JSON-событие с именем хоста",
		Body:        `{"message":"named-template","host":"{hostname}"}`,
	}))

	list := serve(handler, http.MethodGet, "/api/templates/list", "")
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d, body=%s", list.Code, list.Body.String())
	}
	if strings.Contains(list.Body.String(), "named-template") {
		t.Fatalf("template list leaked body: %s", list.Body.String())
	}
	var listed ListResponse
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].ID != 42 || listed.Total != 1 {
		t.Fatalf("list response = %+v", listed)
	}

	get := serve(handler, http.MethodGet, "/api/templates/42", "")
	if get.Code != http.StatusOK {
		t.Fatalf("get status = %d, body=%s", get.Code, get.Body.String())
	}
	var item ItemResponse
	if err := json.Unmarshal(get.Body.Bytes(), &item); err != nil {
		t.Fatalf("decode get: %v", err)
	}
	if item.Item.Body == "" || item.Item.Name != "named_json" {
		t.Fatalf("get response = %+v", item)
	}
}

func TestTemplatePreviewRendersSavedBody(t *testing.T) {
	handler := newHandler(newMemoryRepo(domaintemplate.Template{
		ID:    42,
		Name:  "named_json",
		Group: "json",
		Body:  `{"message":"named-template","host":"{hostname}"}`,
	}))

	preview := serve(handler, http.MethodPost, "/api/templates/42/preview", `{"json":true}`)
	if preview.Code != http.StatusOK {
		t.Fatalf("preview status = %d, body=%s", preview.Code, preview.Body.String())
	}
	var response PreviewResponse
	if err := json.Unmarshal(preview.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	if !strings.Contains(response.Rendered, "named-template") {
		t.Fatalf("preview response = %+v", response)
	}
}

func TestTemplateIDMustBeNumeric(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	recorder := serve(handler, http.MethodGet, "/api/templates/named_json", "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestTemplateCreateValidatesPayload(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	missingGroup := serve(handler, http.MethodPost, "/api/templates", `{"name":"a","body":"x"}`)
	if missingGroup.Code != http.StatusBadRequest {
		t.Fatalf("missing group status = %d", missingGroup.Code)
	}
	created := serve(handler, http.MethodPost, "/api/templates", `{"name":"a","group":"g","body":"x"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body=%s", created.Code, created.Body.String())
	}
}

func TestTemplateListFiltersByGroup(t *testing.T) {
	handler := newHandler(newMemoryRepo(
		domaintemplate.Template{ID: 1, Name: "a", Group: "json", Description: "первый", Body: "x"},
		domaintemplate.Template{ID: 2, Name: "b", Group: "syslog", Body: "y"},
	))

	filtered := serve(handler, http.MethodGet, "/api/templates/list?group=syslog", "")
	var listed ListResponse
	if err := json.Unmarshal(filtered.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Count != 1 || listed.Items[0].Name != "b" {
		t.Fatalf("filtered list = %+v", listed)
	}

	all := serve(handler, http.MethodGet, "/api/templates/list", "")
	if err := json.Unmarshal(all.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if listed.Count != 2 {
		t.Fatalf("unfiltered list = %+v", listed)
	}
}

func TestTemplateDescriptionSurvivesSaveAndLimitsLength(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	created := serve(handler, http.MethodPost, "/api/templates", `{"name":"a","group":"g","description":"  событие входа  ","body":"x"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body=%s", created.Code, created.Body.String())
	}
	var item ItemResponse
	if err := json.Unmarshal(created.Body.Bytes(), &item); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if item.Item.Description != "событие входа" {
		t.Fatalf("description = %q, want trimmed", item.Item.Description)
	}

	long := strings.Repeat("я", domaintemplate.MaxDescriptionLength+1)
	rejected := serve(handler, http.MethodPost, "/api/templates", `{"name":"b","group":"g","description":"`+long+`","body":"x"}`)
	if rejected.Code != http.StatusBadRequest {
		t.Fatalf("oversized description status = %d, body=%s", rejected.Code, rejected.Body.String())
	}
}

func TestTemplateKindFiltersAndSurvivesUpdate(t *testing.T) {
	handler := newHandler(newMemoryRepo(domaintemplate.Template{ID: 1, Name: "a", Group: "g", Kind: domaintemplate.KindEvent, Body: "x"}))

	created := serve(handler, http.MethodPost, "/api/templates", `{"name":"pop3","group":"mail","kind":"traffic","body":"@app: raw\n>>>\nUSER x"}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body=%s", created.Code, created.Body.String())
	}
	var item ItemResponse
	if err := json.Unmarshal(created.Body.Bytes(), &item); err != nil || item.Item.Kind != "traffic" {
		t.Fatalf("created = %+v, %v", item, err)
	}

	for kind, want := range map[string]string{"traffic": "pop3", "event": "a"} {
		var listed ListResponse
		if err := json.Unmarshal(serve(handler, http.MethodGet, "/api/templates/list?kind="+kind, "").Body.Bytes(), &listed); err != nil {
			t.Fatalf("decode list: %v", err)
		}
		if listed.Count != 1 || listed.Items[0].Name != want || listed.Items[0].Kind != kind {
			t.Fatalf("kind=%s list = %+v", kind, listed)
		}
	}

	saved := serve(handler, http.MethodPut, "/api/templates/2", `{"name":"pop3","group":"mail","body":"@app: raw"}`)
	if err := json.Unmarshal(saved.Body.Bytes(), &item); err != nil || item.Item.Kind != "traffic" {
		t.Fatalf("update without kind must keep it: %s", saved.Body.String())
	}
	if rejected := serve(handler, http.MethodPost, "/api/templates", `{"name":"b","group":"g","kind":"icap","body":"x"}`); rejected.Code != http.StatusBadRequest {
		t.Fatalf("unknown kind status = %d", rejected.Code)
	}
}

func TestTemplatePCAPBuildsOneSession(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	response := serve(handler, http.MethodPost, "/api/templates/draft/pcap", `{"body":"@app: dns\n@dns.qname: exfil.example.ru\n"}`)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/vnd.tcpdump.pcap" {
		t.Fatalf("pcap status = %d, type = %q, body=%s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
	data := response.Body.Bytes()
	if !bytes.HasPrefix(data, []byte{0xd4, 0xc3, 0xb2, 0xa1}) || !bytes.Contains(data, []byte("\x05exfil\x07example\x02ru")) {
		t.Fatalf("pcap = %x", data)
	}

	for _, body := range []string{`{"body":""}`, `{"body":"@proto: icmp\nx"}`} {
		if rejected := serve(handler, http.MethodPost, "/api/templates/draft/pcap", body); rejected.Code != http.StatusBadRequest {
			t.Fatalf("pcap(%s) status = %d, body=%s", body, rejected.Code, rejected.Body.String())
		}
	}
}

func TestTemplateImportPCAPSplitsSessions(t *testing.T) {
	handler := newHandler(newMemoryRepo())
	capture := serve(handler, http.MethodPost, "/api/templates/draft/pcap", `{"body":"@app: raw\n@client: 10.1.1.1:40000\n@server: 10.2.2.2:110\n<<<\n+OK ready\n>>>\nUSER ivanov\n"}`)
	if capture.Code != http.StatusOK {
		t.Fatalf("pcap status = %d, body=%s", capture.Code, capture.Body.String())
	}

	response := serve(handler, http.MethodPost, "/api/templates/import/pcap", capture.Body.String())
	if response.Code != http.StatusOK {
		t.Fatalf("import status = %d, body=%s", response.Code, response.Body.String())
	}
	var imported PCAPImportResponse
	if err := json.Unmarshal(response.Body.Bytes(), &imported); err != nil {
		t.Fatalf("decode import: %v", err)
	}
	if len(imported.Flows) != 1 || imported.Packets == 0 || imported.Flows[0].StartedAt == nil {
		t.Fatalf("import = %+v", imported)
	}
	flow := imported.Flows[0]
	if flow.Client != "10.1.1.1:40000" || flow.Server != "10.2.2.2:110" || !strings.HasSuffix(flow.Body, "<<<\n+OK ready\n>>>\nUSER ivanov\n") {
		t.Fatalf("flow = %+v", flow)
	}

	for _, body := range []string{"", "not a capture at all"} {
		rejected := serve(handler, http.MethodPost, "/api/templates/import/pcap", body)
		if rejected.Code != http.StatusBadRequest || !strings.Contains(rejected.Body.String(), "pcap_") {
			t.Fatalf("import(%q) status = %d, body=%s", body, rejected.Code, rejected.Body.String())
		}
	}
}
