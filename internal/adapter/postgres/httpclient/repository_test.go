package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"epsgen/internal/adapter/postgres/pgtest"
	"epsgen/internal/domain"
	domainhttp "epsgen/internal/domain/httpclient"
)

func testRepository(t *testing.T) (*Repository, int64, int64) {
	t.Helper()
	db := pgtest.DB(t)
	pgtest.Truncate(t, db, "http_history", "http_drafts", "http_draft_workspace", "http_variables", "http_saved_requests")
	owner := pgtest.User(t, db, "http-owner")
	stranger := pgtest.User(t, db, "http-stranger")
	return NewRepository(db, pgtest.PlainCipher{}), owner, stranger
}

func TestSavedRequestsAndVariables(t *testing.T) {
	repo, owner, stranger := testRepository(t)
	ctx := context.Background()

	if err := repo.Ready(); err != nil {
		t.Fatalf("ready: %v", err)
	}

	if err := repo.ReplaceRequests(ctx, owner, []domainhttp.SavedRequest{
		{ClientID: "a", Name: "получить статус", Payload: json.RawMessage(`{"method":"GET"}`)},
		{ClientID: "b", Name: "создать", Payload: json.RawMessage(`{"method":"POST"}`)},
	}); err != nil {
		t.Fatalf("replace requests: %v", err)
	}

	profile, err := repo.Profile(ctx, owner)
	if err != nil {
		t.Fatalf("profile: %v", err)
	}
	if len(profile.Requests) != 2 || profile.Requests[0].ClientID != "a" {
		t.Fatalf("saved requests = %+v", profile.Requests)
	}
	if string(profile.Requests[0].Payload) != `{"method":"GET"}` {
		t.Fatalf("payload did not survive the round trip: %s", profile.Requests[0].Payload)
	}
	if profile.Undecryptable != 0 {
		t.Fatalf("nothing should be undecryptable: %+v", profile)
	}

	if err := repo.ReplaceRequests(ctx, owner, []domainhttp.SavedRequest{
		{ClientID: "b", Name: "создать", Payload: json.RawMessage(`{"method":"PUT"}`)},
	}); err != nil {
		t.Fatalf("second replace: %v", err)
	}
	items, err := repo.ListRequests(ctx, owner)
	if err != nil {
		t.Fatalf("list requests: %v", err)
	}
	if len(items) != 1 || items[0].ClientID != "b" || string(items[0].Payload) != `{"method":"PUT"}` {
		t.Fatalf("requests after replace = %+v", items)
	}

	added, err := repo.AppendRequests(ctx, owner, []domainhttp.SavedRequest{
		{ClientID: "b", Name: "дубль", Payload: json.RawMessage(`{}`)},
		{ClientID: "c", Name: "новый", Payload: json.RawMessage(`{"method":"DELETE"}`)},
	})
	if err != nil {
		t.Fatalf("append requests: %v", err)
	}
	if added != 1 {
		t.Fatalf("an existing client_id must not be duplicated, added %d", added)
	}
	items, err = repo.ListRequests(ctx, owner)
	if err != nil {
		t.Fatalf("list after append: %v", err)
	}
	if len(items) != 2 || items[1].ClientID != "c" {
		t.Fatalf("requests after append = %+v", items)
	}

	if err := repo.ReplaceVariables(ctx, owner, []domainhttp.Variable{
		{Name: "token", Value: "secret", Enabled: true},
		{Name: "host", Value: "example.com"},
	}); err != nil {
		t.Fatalf("replace variables: %v", err)
	}
	profile, err = repo.Profile(ctx, owner)
	if err != nil {
		t.Fatalf("profile with variables: %v", err)
	}
	if len(profile.Variables) != 2 {
		t.Fatalf("variables = %+v", profile.Variables)
	}
	if profile.Variables[0].Name != "token" || profile.Variables[0].Value != "secret" || !profile.Variables[0].Enabled {
		t.Fatalf("first variable = %+v", profile.Variables[0])
	}
	if profile.Variables[1].Enabled {
		t.Fatalf("second variable should stay disabled: %+v", profile.Variables[1])
	}

	empty, err := repo.Profile(ctx, stranger)
	if err != nil {
		t.Fatalf("stranger profile: %v", err)
	}
	if len(empty.Requests) != 0 || len(empty.Variables) != 0 {
		t.Fatalf("profile leaked across owners: %+v", empty)
	}
}

func TestHistoryRoundTrip(t *testing.T) {
	repo, owner, stranger := testRepository(t)
	ctx := context.Background()
	sent := time.Now().UTC().Truncate(time.Millisecond)

	entry, err := repo.AppendHistory(ctx, owner, domainhttp.HistoryEntry{
		ClientID: "call-1",
		Summary:  json.RawMessage(`{"status":200}`),
		Request:  json.RawMessage(`{"url":"https://example.com"}`),
		Response: json.RawMessage(`{"body":"ok"}`),
		SentAt:   sent,
	}, 10)
	if err != nil {
		t.Fatalf("append history: %v", err)
	}
	if !entry.HasResponse || entry.ClientID != "call-1" {
		t.Fatalf("appended entry = %+v", entry)
	}

	loaded, err := repo.HistoryEntry(ctx, owner, "call-1")
	if err != nil {
		t.Fatalf("history entry: %v", err)
	}
	if string(loaded.Request) != `{"url":"https://example.com"}` || string(loaded.Response) != `{"body":"ok"}` {
		t.Fatalf("payloads did not survive the round trip: %+v", loaded)
	}
	if _, err := repo.HistoryEntry(ctx, stranger, "call-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("history leaked across owners: %v", err)
	}

	if _, err := repo.AppendHistory(ctx, owner, domainhttp.HistoryEntry{
		ClientID: "call-1",
		Summary:  json.RawMessage(`{"status":500}`),
		Request:  json.RawMessage(`{"url":"https://example.com"}`),
		SentAt:   sent.Add(time.Second),
	}, 10); err != nil {
		t.Fatalf("replace history entry: %v", err)
	}
	page, err := repo.History(ctx, owner, 10)
	if err != nil {
		t.Fatalf("history: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].HasResponse {
		t.Fatalf("history after replace = %+v", page.Items)
	}

	for index := 2; index <= 5; index++ {
		if _, err := repo.AppendHistory(ctx, owner, domainhttp.HistoryEntry{
			ClientID: "call-" + string(rune('0'+index)),
			Summary:  json.RawMessage(`{"status":200}`),
			Request:  json.RawMessage(`{}`),
			Response: json.RawMessage(`{"body":"ok"}`),
			SentAt:   sent.Add(time.Duration(index) * time.Second),
		}, 3); err != nil {
			t.Fatalf("append history %d: %v", index, err)
		}
	}
	page, err = repo.History(ctx, owner, 10)
	if err != nil {
		t.Fatalf("history after trimming: %v", err)
	}
	if len(page.Items) != 3 {
		t.Fatalf("keep limit is not enforced: %d entries", len(page.Items))
	}
	if page.Items[0].ClientID != "call-5" {
		t.Fatalf("newest entry must come first: %+v", page.Items)
	}

	stripped, err := repo.StripResponses(ctx, owner)
	if err != nil {
		t.Fatalf("strip responses: %v", err)
	}
	if stripped != 3 {
		t.Fatalf("expected three responses to be dropped, got %d", stripped)
	}
	page, err = repo.History(ctx, owner, 10)
	if err != nil {
		t.Fatalf("history after strip: %v", err)
	}
	for _, item := range page.Items {
		if item.HasResponse {
			t.Fatalf("response survived the strip: %+v", item)
		}
	}

	if err := repo.DeleteHistoryEntry(ctx, owner, "call-5"); err != nil {
		t.Fatalf("delete entry: %v", err)
	}
	if err := repo.DeleteHistoryEntry(ctx, owner, "call-5"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}

	pruned, err := repo.DeleteHistoryOlderThan(ctx, sent.Add(4*time.Second))
	if err != nil {
		t.Fatalf("prune history: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("expected one stale entry to go, got %d", pruned)
	}

	cleared, err := repo.ClearHistory(ctx, owner)
	if err != nil {
		t.Fatalf("clear history: %v", err)
	}
	if cleared != 1 {
		t.Fatalf("expected the last entry to be cleared, got %d", cleared)
	}
}

func TestDraftsRoundTrip(t *testing.T) {
	repo, owner, stranger := testRepository(t)
	ctx := context.Background()

	empty, err := repo.Drafts(ctx, owner)
	if err != nil {
		t.Fatalf("empty drafts: %v", err)
	}
	if len(empty.Workspace) != 0 || len(empty.Slots) != 0 {
		t.Fatalf("drafts should start empty: %+v", empty)
	}

	if err := repo.SaveDrafts(ctx, owner, domainhttp.Drafts{
		Workspace: json.RawMessage(`{"tab":1}`),
		Slots: []domainhttp.DraftSlot{
			{SlotKey: "slot-a", Payload: json.RawMessage(`{"url":"a"}`)},
			{SlotKey: "slot-b", Payload: json.RawMessage(`{"url":"b"}`)},
		},
	}); err != nil {
		t.Fatalf("save drafts: %v", err)
	}

	drafts, err := repo.Drafts(ctx, owner)
	if err != nil {
		t.Fatalf("drafts: %v", err)
	}
	if string(drafts.Workspace) != `{"tab":1}` || len(drafts.Slots) != 2 {
		t.Fatalf("drafts = %+v", drafts)
	}
	if drafts.Slots[0].SlotKey != "slot-a" || string(drafts.Slots[1].Payload) != `{"url":"b"}` {
		t.Fatalf("slots = %+v", drafts.Slots)
	}

	if err := repo.SaveDrafts(ctx, owner, domainhttp.Drafts{
		Workspace: json.RawMessage(`{"tab":2}`),
		Slots:     []domainhttp.DraftSlot{{SlotKey: "slot-a", Payload: json.RawMessage(`{"url":"a2"}`)}},
	}); err != nil {
		t.Fatalf("second save: %v", err)
	}
	drafts, err = repo.Drafts(ctx, owner)
	if err != nil {
		t.Fatalf("drafts after save: %v", err)
	}
	if string(drafts.Workspace) != `{"tab":2}` || len(drafts.Slots) != 1 {
		t.Fatalf("a save must replace the slots: %+v", drafts)
	}
	if string(drafts.Slots[0].Payload) != `{"url":"a2"}` {
		t.Fatalf("slot payload = %s", drafts.Slots[0].Payload)
	}

	if err := repo.DeleteDraftSlot(ctx, owner, "slot-a"); err != nil {
		t.Fatalf("delete slot: %v", err)
	}
	drafts, err = repo.Drafts(ctx, owner)
	if err != nil {
		t.Fatalf("drafts after delete: %v", err)
	}
	if len(drafts.Slots) != 0 {
		t.Fatalf("slot survived the delete: %+v", drafts.Slots)
	}

	theirs, err := repo.Drafts(ctx, stranger)
	if err != nil {
		t.Fatalf("stranger drafts: %v", err)
	}
	if len(theirs.Workspace) != 0 || len(theirs.Slots) != 0 {
		t.Fatalf("drafts leaked across owners: %+v", theirs)
	}
}
