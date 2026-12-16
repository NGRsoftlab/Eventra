package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainhttp "epsgen/internal/domain/httpclient"
	"epsgen/internal/domain/identity"
	"epsgen/internal/httpclient"
)

type memoryRepo struct {
	ready     error
	requests  map[int64][]domainhttp.SavedRequest
	variables map[int64][]domainhttp.Variable
	history   map[int64][]domainhttp.HistoryEntry
	drafts    map[int64]domainhttp.Drafts
	appended  []domainhttp.SavedRequest
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{
		requests:  map[int64][]domainhttp.SavedRequest{},
		variables: map[int64][]domainhttp.Variable{},
		history:   map[int64][]domainhttp.HistoryEntry{},
		drafts:    map[int64]domainhttp.Drafts{},
	}
}

func (m *memoryRepo) Ready() error { return m.ready }

func (m *memoryRepo) Profile(_ context.Context, owner int64) (domainhttp.Profile, error) {
	return domainhttp.Profile{Requests: m.requests[owner], Variables: m.variables[owner]}, nil
}

func (m *memoryRepo) ListRequests(_ context.Context, owner int64) ([]domainhttp.SavedRequest, error) {
	return m.requests[owner], nil
}

func (m *memoryRepo) ReplaceRequests(_ context.Context, owner int64, items []domainhttp.SavedRequest) error {
	m.requests[owner] = items
	return nil
}

func (m *memoryRepo) AppendRequests(_ context.Context, owner int64, items []domainhttp.SavedRequest) (int, error) {
	m.appended = items
	m.requests[owner] = append(m.requests[owner], items...)
	return len(items), nil
}

func (m *memoryRepo) ReplaceVariables(_ context.Context, owner int64, items []domainhttp.Variable) error {
	m.variables[owner] = items
	return nil
}

func (m *memoryRepo) History(_ context.Context, owner int64, _ int) (domainhttp.HistoryPage, error) {
	return domainhttp.HistoryPage{Items: m.history[owner]}, nil
}

func (m *memoryRepo) HistoryEntry(_ context.Context, owner int64, clientID string) (domainhttp.HistoryEntry, error) {
	for _, entry := range m.history[owner] {
		if entry.ClientID == clientID {
			return entry, nil
		}
	}
	return domainhttp.HistoryEntry{}, domain.ErrNotFound
}

func (m *memoryRepo) AppendHistory(_ context.Context, owner int64, entry domainhttp.HistoryEntry, keep int) (domainhttp.HistoryEntry, error) {
	items := append([]domainhttp.HistoryEntry{entry}, m.history[owner]...)
	if len(items) > keep {
		items = items[:keep]
	}
	m.history[owner] = items
	return entry, nil
}

func (m *memoryRepo) DeleteHistoryEntry(_ context.Context, owner int64, clientID string) error {
	kept := make([]domainhttp.HistoryEntry, 0, len(m.history[owner]))
	found := false
	for _, entry := range m.history[owner] {
		if entry.ClientID == clientID {
			found = true
			continue
		}
		kept = append(kept, entry)
	}
	m.history[owner] = kept
	if !found {
		return domain.ErrNotFound
	}
	return nil
}

func (m *memoryRepo) ClearHistory(_ context.Context, owner int64) (int64, error) {
	count := int64(len(m.history[owner]))
	delete(m.history, owner)
	return count, nil
}

func (m *memoryRepo) StripResponses(_ context.Context, owner int64) (int64, error) {
	stripped := int64(0)
	for index, entry := range m.history[owner] {
		if entry.HasResponse {
			entry.HasResponse = false
			entry.Response = nil
			m.history[owner][index] = entry
			stripped++
		}
	}
	return stripped, nil
}

func (m *memoryRepo) DeleteHistoryOlderThan(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func (m *memoryRepo) Drafts(_ context.Context, owner int64) (domainhttp.Drafts, error) {
	return m.drafts[owner], nil
}

func (m *memoryRepo) SaveDrafts(_ context.Context, owner int64, drafts domainhttp.Drafts) error {
	m.drafts[owner] = drafts
	return nil
}

func (m *memoryRepo) DeleteDraftSlot(_ context.Context, owner int64, slotKey string) error {
	drafts := m.drafts[owner]
	kept := make([]domainhttp.DraftSlot, 0, len(drafts.Slots))
	for _, slot := range drafts.Slots {
		if slot.SlotKey != slotKey {
			kept = append(kept, slot)
		}
	}
	drafts.Slots = kept
	m.drafts[owner] = drafts
	return nil
}

type fakeDirectory struct {
	users []identity.User
}

func (f fakeDirectory) List(context.Context) ([]identity.User, error) {
	return f.users, nil
}

func (f fakeDirectory) ByID(_ context.Context, id int64) (identity.User, error) {
	for _, user := range f.users {
		if user.ID == id {
			return user, nil
		}
	}
	return identity.User{}, domain.ErrNotFound
}

type fakeExchange struct {
	response *httpclient.Response
	err      error
	seen     httpclient.Request
}

func (f *fakeExchange) Normalize(request httpclient.Request) (httpclient.Request, error) {
	if strings.TrimSpace(request.URL) == "" {
		return httpclient.Request{}, errors.New("invalid request: url is required")
	}
	request.Method = strings.ToUpper(strings.TrimSpace(request.Method))
	if request.Method == "" {
		request.Method = "GET"
	}
	return request, nil
}

func (f *fakeExchange) Do(_ context.Context, request httpclient.Request) (*httpclient.Response, error) {
	f.seen = request
	return f.response, f.err
}

func newService() (*Service, *memoryRepo, *fakeExchange) {
	repo := newMemoryRepo()
	exchange := &fakeExchange{response: &httpclient.Response{Status: 200}}
	directory := fakeDirectory{users: []identity.User{
		{ID: 1, Username: "admin", Roles: []string{"admin"}, Active: true},
		{ID: 2, Username: "tester", Roles: []string{"postman"}, Active: true},
		{ID: 3, Username: "operator", Roles: []string{"operator"}, Active: true},
	}}
	return New(repo, directory, exchange, nil), repo, exchange
}

func ownerContext(id int64, username string) context.Context {
	return identity.WithActor(context.Background(), identity.Actor{
		User: identity.User{ID: id, Username: username, Roles: []string{"postman"}, Active: true},
	})
}

func TestProfileRequiresAuthenticatedOwner(t *testing.T) {
	service, _, _ := newService()

	if _, err := service.Profile(context.Background()); !errors.Is(err, domainhttp.ErrProfileUnavailable) {
		t.Fatalf("expected profile_unavailable, got %v", err)
	}
}

func TestProfileReportsMissingEncryption(t *testing.T) {
	service, repo, _ := newService()
	repo.ready = domainhttp.ErrEncryptionUnavailable

	_, err := service.Profile(ownerContext(1, "admin"))
	if !errors.Is(err, domainhttp.ErrEncryptionUnavailable) {
		t.Fatalf("expected encryption error, got %v", err)
	}
}

func TestSaveRequestsRejectsDuplicatesAndEmptyPayloads(t *testing.T) {
	service, _, _ := newService()
	ctx := ownerContext(1, "admin")

	_, err := service.SaveRequests(ctx, []domainhttp.SavedRequest{{ClientID: "a", Payload: json.RawMessage(`{}`)}, {ClientID: "a", Payload: json.RawMessage(`{}`)}})
	if err == nil || !strings.Contains(err.Error(), "duplicate client_id") {
		t.Fatalf("expected a duplicate error, got %v", err)
	}
	_, err = service.SaveRequests(ctx, []domainhttp.SavedRequest{{ClientID: "a"}})
	if err == nil || !strings.Contains(err.Error(), "empty payload") {
		t.Fatalf("expected an empty payload error, got %v", err)
	}
	_, err = service.SaveRequests(ctx, []domainhttp.SavedRequest{{Payload: json.RawMessage(`{}`)}})
	if err == nil || !strings.Contains(err.Error(), "client_id") {
		t.Fatalf("expected a client_id error, got %v", err)
	}
}

func TestProfileIsScopedToItsOwner(t *testing.T) {
	service, repo, _ := newService()

	if _, err := service.SaveRequests(ownerContext(1, "admin"), []domainhttp.SavedRequest{
		{ClientID: "admin-req", Payload: json.RawMessage(`{"url":"http://admin.test"}`)},
	}); err != nil {
		t.Fatalf("admin save: %v", err)
	}
	profile, err := service.Profile(ownerContext(2, "tester"))
	if err != nil {
		t.Fatalf("tester profile: %v", err)
	}
	if len(profile.Requests) != 0 {
		t.Fatalf("tester sees the admin's requests: %+v", profile.Requests)
	}
	if len(repo.requests[1]) != 1 {
		t.Fatalf("admin requests were not stored: %+v", repo.requests)
	}
}

func TestVariablesAreCappedAndTrimmed(t *testing.T) {
	service, repo, _ := newService()
	ctx := ownerContext(1, "admin")

	tooMany := make([]domainhttp.Variable, domainhttp.MaxVariables+1)
	if _, err := service.SaveVariables(ctx, tooMany); !errors.Is(err, domainhttp.ErrTooManyVariables) {
		t.Fatalf("expected a cap error, got %v", err)
	}
	if _, err := service.SaveVariables(ctx, []domainhttp.Variable{{Name: "  ", Value: "skip"}, {Name: " token ", Value: "secret", Enabled: true}}); err != nil {
		t.Fatalf("save variables: %v", err)
	}
	stored := repo.variables[1]
	if len(stored) != 1 || stored[0].Name != "token" || !stored[0].Enabled {
		t.Fatalf("variables = %+v", stored)
	}
}

func TestShareRules(t *testing.T) {
	service, repo, _ := newService()
	ctx := ownerContext(1, "admin")
	repo.requests[1] = []domainhttp.SavedRequest{{ClientID: "req-1", Name: "Ping", Payload: json.RawMessage(`{"url":"http://x"}`)}}

	if _, err := service.Share(ctx, 1, []string{"req-1"}); !errors.Is(err, domainhttp.ErrShareSelf) {
		t.Fatalf("self share: %v", err)
	}
	if _, err := service.Share(ctx, 2, nil); !errors.Is(err, domainhttp.ErrShareEmpty) {
		t.Fatalf("empty share: %v", err)
	}
	if _, err := service.Share(ctx, 3, []string{"req-1"}); !errors.Is(err, domainhttp.ErrShareRecipient) {
		t.Fatalf("operator recipient: %v", err)
	}
	if _, err := service.Share(ctx, 42, []string{"req-1"}); !errors.Is(err, domainhttp.ErrRecipientMissing) {
		t.Fatalf("unknown recipient: %v", err)
	}
	if _, err := service.Share(ctx, 2, []string{"missing"}); !errors.Is(err, domainhttp.ErrShareNothing) {
		t.Fatalf("unknown ids: %v", err)
	}

	result, err := service.Share(ctx, 2, []string{"req-1"})
	if err != nil {
		t.Fatalf("share: %v", err)
	}
	if result.Shared != 1 || result.Recipient != "tester" {
		t.Fatalf("share result = %+v", result)
	}
	copied := repo.appended[0]
	if copied.ClientID == "req-1" || !strings.HasPrefix(copied.ClientID, "shared-") {
		t.Fatalf("shared copy kept the original id: %+v", copied)
	}
	if copied.Name != "Ping (от admin)" {
		t.Fatalf("shared copy name = %q", copied.Name)
	}
}

func TestShareNameIsNotStacked(t *testing.T) {
	service, repo, _ := newService()
	ctx := ownerContext(1, "admin")
	repo.requests[1] = []domainhttp.SavedRequest{{ClientID: "req-1", Name: "Ping (от someone)", Payload: json.RawMessage(`{}`)}}

	if _, err := service.Share(ctx, 2, []string{"req-1"}); err != nil {
		t.Fatalf("share: %v", err)
	}
	if name := repo.appended[0].Name; name != "Ping (от admin)" {
		t.Fatalf("share name = %q", name)
	}
}

func TestHistoryValidation(t *testing.T) {
	service, _, _ := newService()
	ctx := ownerContext(1, "admin")

	if _, err := service.AppendHistory(ctx, domainhttp.HistoryEntry{}); !errors.Is(err, domainhttp.ErrClientIDRequired) {
		t.Fatalf("missing client id: %v", err)
	}
	if _, err := service.AppendHistory(ctx, domainhttp.HistoryEntry{ClientID: "h-1"}); !errors.Is(err, domainhttp.ErrSummaryRequired) {
		t.Fatalf("missing summary: %v", err)
	}
	if _, err := service.AppendHistory(ctx, domainhttp.HistoryEntry{ClientID: "h-1", Summary: json.RawMessage(`{}`)}); !errors.Is(err, domainhttp.ErrRequestRequired) {
		t.Fatalf("missing request: %v", err)
	}
	saved, err := service.AppendHistory(ctx, domainhttp.HistoryEntry{
		ClientID: "h-1",
		Summary:  json.RawMessage(`{"status":200}`),
		Request:  json.RawMessage(`{"url":"http://x"}`),
	})
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	if saved.SentAt.IsZero() {
		t.Fatal("sent_at was not defaulted")
	}
}

func TestHistoryKeepsTheOwnersCap(t *testing.T) {
	service, repo, _ := newService()
	ctx := ownerContext(1, "admin")

	for index := 0; index < domainhttp.HistoryLimit+10; index++ {
		if _, err := service.AppendHistory(ctx, domainhttp.HistoryEntry{
			ClientID: string(rune('a'+index%26)) + strings.Repeat("x", index),
			Summary:  json.RawMessage(`{}`),
			Request:  json.RawMessage(`{}`),
		}); err != nil {
			t.Fatalf("append %d: %v", index, err)
		}
	}
	if got := len(repo.history[1]); got != domainhttp.HistoryLimit {
		t.Fatalf("history size = %d, want %d", got, domainhttp.HistoryLimit)
	}
}

func TestDraftsValidation(t *testing.T) {
	service, repo, _ := newService()
	ctx := ownerContext(1, "admin")

	if err := service.SaveDrafts(ctx, domainhttp.Drafts{Slots: make([]domainhttp.DraftSlot, domainhttp.MaxDraftSlots+1)}); !errors.Is(err, domainhttp.ErrTooManySlots) {
		t.Fatalf("slot cap: %v", err)
	}
	if err := service.SaveDrafts(ctx, domainhttp.Drafts{Slots: []domainhttp.DraftSlot{{Payload: json.RawMessage(`{}`)}}}); err == nil {
		t.Fatal("expected a slot_key error")
	}
	if err := service.SaveDrafts(ctx, domainhttp.Drafts{Slots: []domainhttp.DraftSlot{{SlotKey: "tab-1"}}}); err == nil {
		t.Fatal("expected an empty payload error")
	}
	if err := service.SaveDrafts(ctx, domainhttp.Drafts{
		Workspace: json.RawMessage(`{"tabs":1}`),
		Slots:     []domainhttp.DraftSlot{{SlotKey: "tab-1", Payload: json.RawMessage(`{"url":"http://x"}`)}},
	}); err != nil {
		t.Fatalf("save drafts: %v", err)
	}
	if len(repo.drafts[1].Slots) != 1 {
		t.Fatalf("drafts = %+v", repo.drafts[1])
	}
}

func TestSendReportsTransportFailureAsResult(t *testing.T) {
	service, _, exchange := newService()
	exchange.err = errors.New("dial tcp: connection refused")

	result, err := service.Send(context.Background(), httpclient.Request{Method: "get", URL: "http://target"})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if result.Response != nil || result.Error == "" {
		t.Fatalf("result = %+v", result)
	}
	if result.Method != "GET" {
		t.Fatalf("method = %q", result.Method)
	}
}

func TestSendRejectsInvalidRequest(t *testing.T) {
	service, _, _ := newService()

	_, err := service.Send(context.Background(), httpclient.Request{Method: "GET"})
	if domain.KindOf(err) != domain.KindInvalid {
		t.Fatalf("expected an invalid request error, got %v", err)
	}
}

func TestSendReturnsUpstreamResponse(t *testing.T) {
	service, _, exchange := newService()
	exchange.response = &httpclient.Response{Status: 204, StatusText: "204 No Content"}

	result, err := service.Send(context.Background(), httpclient.Request{Method: "GET", URL: "http://target"})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if result.Response == nil || result.Response.Status != 204 {
		t.Fatalf("result = %+v", result)
	}
}
