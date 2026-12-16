package placeholder

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainplaceholder "epsgen/internal/domain/placeholder"
	placeholderusecase "epsgen/internal/usecase/placeholder"
)

type memoryRepo struct {
	mu        sync.Mutex
	rules     map[int64]domainplaceholder.Rule
	nextID    int64
	delay     time.Duration
	listCalls atomic.Int32
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{rules: map[int64]domainplaceholder.Rule{}, nextID: 1}
}

func (m *memoryRepo) List(context.Context) ([]domainplaceholder.Rule, error) {
	m.listCalls.Add(1)
	if m.delay > 0 {
		time.Sleep(m.delay)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	items := make([]domainplaceholder.Rule, 0, len(m.rules))
	for _, item := range m.rules {
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, nil
}

func (m *memoryRepo) Insert(_ context.Context, rule domainplaceholder.Rule) (domainplaceholder.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, item := range m.rules {
		if item.Name == rule.Name {
			return domainplaceholder.Rule{}, domain.ErrAlreadyExists
		}
	}
	now := time.Now().UTC()
	rule.ID = m.nextID
	m.nextID++
	rule.CreatedAt = now
	rule.UpdatedAt = now
	m.rules[rule.ID] = rule
	return rule, nil
}

func (m *memoryRepo) Update(_ context.Context, id int64, rule domainplaceholder.Rule) (domainplaceholder.Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.rules[id]
	if !ok {
		return domainplaceholder.Rule{}, domain.ErrNotFound
	}
	rule.ID = id
	rule.CreatedAt = current.CreatedAt
	rule.UpdatedAt = time.Now().UTC()
	m.rules[id] = rule
	return rule, nil
}

func (m *memoryRepo) Delete(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rules[id]; !ok {
		return domain.ErrNotFound
	}
	delete(m.rules, id)
	return nil
}

func newHandler(repo *memoryRepo) http.Handler {
	mux := http.NewServeMux()
	NewHandler(placeholderusecase.New(repo, nil)).Register(mux)
	return mux
}

func serve(handler http.Handler, method string, target string, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestPlaceholdersIncludeLocalFlag(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	recorder := serve(handler, http.MethodGet, "/api/placeholders", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var response ListResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if response.Count == 0 {
		t.Fatal("expected non-empty placeholders list")
	}
	local := false
	for _, item := range response.Items {
		if item.Local {
			local = true
			break
		}
	}
	if !local {
		t.Fatal("expected at least one local placeholder")
	}
}

func TestPlaceholderRuleCRUD(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	create := serve(handler, http.MethodPost, "/api/placeholders",
		`{"name":"autotest_string","category":"Custom","description":"autotest","rule":{"type":"template","value":"AUTOTEST_{rand.alnum:8}&FA&F"}}`)
	if create.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body=%s", create.Code, create.Body.String())
	}
	var created Record
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if created.ID <= 0 || created.Local {
		t.Fatalf("create response = %+v", created)
	}

	list := serve(handler, http.MethodGet, "/api/placeholders", "")
	var listed ListResponse
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	found := false
	for _, item := range listed.Items {
		if item.Name != "autotest_string" {
			continue
		}
		found = true
		if item.Local {
			t.Fatalf("expected user placeholder to be local=false: %+v", item)
		}
	}
	if !found {
		t.Fatal("created placeholder not found in list")
	}

	update := serve(handler, http.MethodPut, fmt.Sprintf("/api/placeholders/%d", created.ID),
		`{"name":"autotest_string","category":"Custom","description":"autotest updated","rule":{"type":"template","value":"AUTOTEST_{rand.alnum:6}"}}`)
	if update.Code != http.StatusOK {
		t.Fatalf("update status = %d, body=%s", update.Code, update.Body.String())
	}
	var updated Record
	if err := json.Unmarshal(update.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update: %v", err)
	}
	if updated.Description != "autotest updated" {
		t.Fatalf("update response = %+v", updated)
	}

	remove := serve(handler, http.MethodDelete, fmt.Sprintf("/api/placeholders/%d", created.ID), "")
	if remove.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body=%s", remove.Code, remove.Body.String())
	}
}

func TestPlaceholderRulePreview(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	recorder := serve(handler, http.MethodPost, "/api/placeholders/preview",
		`{"name":"autotest_string","category":"Custom","description":"preview","rule":{"type":"template","value":"AUTOTEST_{rand.alnum:8}&FA&F"}}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	var response PreviewResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !strings.HasPrefix(response.Example, "AUTOTEST_") || !strings.HasSuffix(response.Example, "&FA&F") {
		t.Fatalf("example = %q", response.Example)
	}
}

func TestPlaceholderRuleRejectsUnknownGenerator(t *testing.T) {
	handler := newHandler(newMemoryRepo())

	recorder := serve(handler, http.MethodPost, "/api/placeholders",
		`{"name":"autotest_string","rule":{"type":"template","value":"AUTOTEST_{rand.unknown:6}"}}`)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
}
