package chat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"epsgen/internal/domain"
	domainchat "epsgen/internal/domain/chat"
)

const testUploadLimit = 64

type stubService struct {
	ready           error
	participants    []domainchat.Participant
	conversations   []domainchat.Conversation
	messages        []domainchat.Message
	sent            domainchat.Message
	delivered       int
	err             error
	historyArgs     [3]int64
	markReadArg     int64
	sendBody        string
	sendRecipient   int64
	sendAttachments []int64
	clearArg        int64
	cleared         int64
	uploaded        domainchat.Attachment
	uploadName      string
	fileBody        string
	attachment      domainchat.Attachment
	cancelled       int64
}

func (s *stubService) Ready(context.Context) error {
	return s.ready
}

func (s *stubService) Participants(context.Context) ([]domainchat.Participant, error) {
	return s.participants, s.err
}

func (s *stubService) Conversations(context.Context) ([]domainchat.Conversation, error) {
	return s.conversations, s.err
}

func (s *stubService) History(_ context.Context, partnerID int64, beforeID int64, limit int) ([]domainchat.Message, error) {
	s.historyArgs = [3]int64{partnerID, beforeID, int64(limit)}
	return s.messages, s.err
}

func (s *stubService) MarkRead(_ context.Context, partnerID int64) error {
	s.markReadArg = partnerID
	return s.err
}

func (s *stubService) Send(_ context.Context, recipientID int64, body string, attachments []int64) (domainchat.Message, int, error) {
	s.sendRecipient = recipientID
	s.sendBody = body
	s.sendAttachments = attachments
	return s.sent, s.delivered, s.err
}

func (s *stubService) Clear(_ context.Context, partnerID int64) (int64, error) {
	s.clearArg = partnerID
	return s.cleared, s.err
}

func (s *stubService) Upload(_ context.Context, name string, content io.Reader) (domainchat.Attachment, error) {
	s.uploadName = name
	if content != nil {
		data, err := io.ReadAll(content)
		if err != nil {
			return domainchat.Attachment{}, err
		}
		s.fileBody = string(data)
	}
	if s.err != nil {
		return domainchat.Attachment{}, s.err
	}
	return s.uploaded, nil
}

func (s *stubService) Attachment(_ context.Context, id int64) (domainchat.Attachment, io.ReadCloser, error) {
	return s.open(id, false)
}

func (s *stubService) Preview(_ context.Context, id int64) (domainchat.Attachment, io.ReadCloser, error) {
	return s.open(id, true)
}

func (s *stubService) Cancel(_ context.Context, id int64) error {
	s.cancelled = id
	return s.err
}

func (s *stubService) open(id int64, preview bool) (domainchat.Attachment, io.ReadCloser, error) {
	if s.err != nil {
		return domainchat.Attachment{}, nil, s.err
	}
	item := s.attachment
	item.ID = id
	body := s.fileBody
	if body == "" {
		body = "payload"
	}
	if !preview {
		item.Size = int64(len(body))
		if item.Digest == "" {
			item.Digest = strings.Repeat("a", 64)
		}
		return item, io.NopCloser(strings.NewReader(body)), nil
	}
	if item.PreviewDigest == "" {
		item.PreviewDigest = strings.Repeat("b", 64)
	}
	item.PreviewMIME = "image/jpeg"
	item.PreviewSize = int64(len(body))
	return item, io.NopCloser(strings.NewReader(body)), nil
}

func serve(t *testing.T, service Service, method string, target string, body string) *httptest.ResponseRecorder {
	t.Helper()
	return serveWithLimit(t, service, method, target, body, testUploadLimit)
}

func serveWithLimit(t *testing.T, service Service, method string, target string, body string, limit int64) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(service, limit).Register(mux)
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func decode(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode body %q: %v", recorder.Body.String(), err)
	}
	return payload
}

func TestUsersResponseShape(t *testing.T) {
	service := &stubService{participants: []domainchat.Participant{{ID: 2, Username: "bob", Online: true}}}

	recorder := serve(t, service, http.MethodGet, "/api/chat/users", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	payload := decode(t, recorder)
	if payload["count"] != float64(1) {
		t.Fatalf("unexpected count: %v", payload["count"])
	}
	item := payload["items"].([]any)[0].(map[string]any)
	if item["id"] != float64(2) || item["username"] != "bob" || item["online"] != true {
		t.Fatalf("unexpected item: %+v", item)
	}
}

func TestMessagesPassesQueryAndFormatsItems(t *testing.T) {
	created := time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)
	readAt := created
	service := &stubService{messages: []domainchat.Message{
		{ID: 5, SenderID: 1, RecipientID: 2, Body: "привет", ReadAt: &readAt, CreatedAt: created},
	}}

	recorder := serve(t, service, http.MethodGet, "/api/chat/messages?with=2&before=9&limit=10", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if service.historyArgs != [3]int64{2, 9, 10} {
		t.Fatalf("unexpected history args: %+v", service.historyArgs)
	}
	payload := decode(t, recorder)
	if payload["with"] != float64(2) {
		t.Fatalf("unexpected with: %v", payload["with"])
	}
	item := payload["items"].([]any)[0].(map[string]any)
	if item["body"] != "привет" || item["read"] != true || item["created_at"] != "2026-08-12T10:00:00Z" {
		t.Fatalf("unexpected item: %+v", item)
	}
}

func TestSendChecksReadinessBeforeDecoding(t *testing.T) {
	service := &stubService{ready: domainchat.ErrEncryptionUnavailable}

	recorder := serve(t, service, http.MethodPost, "/api/chat/messages", "not json")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	payload := decode(t, recorder)
	detail := payload["error"].(map[string]any)
	if detail["code"] != "encryption_not_configured" {
		t.Fatalf("unexpected error payload: %+v", detail)
	}
}

func TestSendRejectsBrokenJSON(t *testing.T) {
	service := &stubService{}

	recorder := serve(t, service, http.MethodPost, "/api/chat/messages", "not json")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if detail := decode(t, recorder)["error"].(map[string]any); detail["code"] != "bad_request" {
		t.Fatalf("unexpected error payload: %+v", detail)
	}
}

func TestSendReturnsMessageAndDeliveries(t *testing.T) {
	created := time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)
	service := &stubService{
		sent:      domainchat.Message{ID: 7, SenderID: 1, RecipientID: 2, Body: "хай", CreatedAt: created},
		delivered: 2,
	}

	recorder := serve(t, service, http.MethodPost, "/api/chat/messages", `{"to":2,"body":"хай","attachments":[3,4]}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if service.sendRecipient != 2 || service.sendBody != "хай" {
		t.Fatalf("unexpected send args: %d %q", service.sendRecipient, service.sendBody)
	}
	if len(service.sendAttachments) != 2 || service.sendAttachments[0] != 3 || service.sendAttachments[1] != 4 {
		t.Fatalf("unexpected attachment ids: %+v", service.sendAttachments)
	}
	payload := decode(t, recorder)
	if payload["delivered"] != float64(2) {
		t.Fatalf("unexpected delivered: %v", payload["delivered"])
	}
	message := payload["message"].(map[string]any)
	if message["id"] != float64(7) || message["read"] != false {
		t.Fatalf("unexpected message: %+v", message)
	}
}

func TestMarkReadResponse(t *testing.T) {
	service := &stubService{}

	recorder := serve(t, service, http.MethodPost, "/api/chat/read?with=3", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if service.markReadArg != 3 {
		t.Fatalf("unexpected partner id %d", service.markReadArg)
	}
	if decode(t, recorder)["deleted"] != true {
		t.Fatalf("unexpected body %s", recorder.Body.String())
	}
}

func TestDomainErrorsMapToStatuses(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{domain.ErrUnauthorized, http.StatusUnauthorized, "unauthorized"},
		{domain.ErrNotFound, http.StatusNotFound, "not_found"},
		{domain.ErrUnavailable, http.StatusServiceUnavailable, "storage_not_configured"},
		{domainchat.ErrPartnerRequired, http.StatusBadRequest, "bad_request"},
	}
	for _, testCase := range cases {
		service := &stubService{err: testCase.err}
		recorder := serve(t, service, http.MethodGet, "/api/chat/messages?with=2", "")
		if recorder.Code != testCase.status {
			t.Fatalf("expected status %d for %v, got %d", testCase.status, testCase.err, recorder.Code)
		}
		detail := decode(t, recorder)["error"].(map[string]any)
		if detail["code"] != testCase.code {
			t.Fatalf("expected code %q, got %v", testCase.code, detail["code"])
		}
	}
}

func TestClearConversationResponse(t *testing.T) {
	service := &stubService{cleared: 12}

	recorder := serve(t, service, http.MethodDelete, "/api/chat/messages?with=3", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if service.clearArg != 3 {
		t.Fatalf("unexpected partner id %d", service.clearArg)
	}
	payload := decode(t, recorder)
	if payload["with"] != float64(3) || payload["deleted"] != float64(12) {
		t.Fatalf("unexpected body %s", recorder.Body.String())
	}
}

func TestClearConversationPropagatesDomainError(t *testing.T) {
	service := &stubService{err: domainchat.ErrPartnerRequired}

	recorder := serve(t, service, http.MethodDelete, "/api/chat/messages", "")
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if detail := decode(t, recorder)["error"].(map[string]any); detail["code"] != "bad_request" {
		t.Fatalf("unexpected error payload: %+v", detail)
	}
}

func TestUploadReturnsAttachmentAndKeepsName(t *testing.T) {
	created := time.Date(2026, 8, 12, 10, 0, 0, 0, time.UTC)
	service := &stubService{uploaded: domainchat.Attachment{
		ID: 11, Kind: domainchat.KindFile, Name: "report.txt", MIME: "text/plain", Size: 7, CreatedAt: created,
	}}

	recorder := serve(t, service, http.MethodPost, "/api/chat/attachments?name=report.txt", "payload")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d: %s", recorder.Code, recorder.Body.String())
	}
	if service.uploadName != "report.txt" || service.fileBody != "payload" {
		t.Fatalf("unexpected upload args: %q %q", service.uploadName, service.fileBody)
	}
	payload := decode(t, recorder)
	item := payload["attachment"].(map[string]any)
	if item["id"] != float64(11) || item["name"] != "report.txt" || item["kind"] != "file" {
		t.Fatalf("unexpected attachment view: %+v", item)
	}
}

func TestUploadRejectsBodyOverTheLimit(t *testing.T) {
	service := &stubService{}

	recorder := serveWithLimit(t, service, http.MethodPost, "/api/chat/attachments?name=big.bin", strings.Repeat("x", 200), 16)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("unexpected status %d: %s", recorder.Code, recorder.Body.String())
	}
	if detail := decode(t, recorder)["error"].(map[string]any); detail["code"] != "chat_attachment_too_large" {
		t.Fatalf("unexpected error payload: %+v", detail)
	}
}

func TestUploadReportsUnavailableStorage(t *testing.T) {
	service := &stubService{ready: domainchat.ErrEncryptionUnavailable}

	recorder := serve(t, service, http.MethodPost, "/api/chat/attachments?name=file.bin", "payload")
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
}

func TestDownloadStreamsWithCacheHeadersAndSupportsNotModified(t *testing.T) {
	service := &stubService{attachment: domainchat.Attachment{
		ID: 5, Kind: domainchat.KindFile, Name: "report.txt", MIME: "text/plain",
	}}

	recorder := serve(t, service, http.MethodGet, "/api/chat/attachments/5", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if recorder.Body.String() != "payload" {
		t.Fatalf("unexpected body %q", recorder.Body.String())
	}
	if recorder.Header().Get("Content-Type") != "text/plain" {
		t.Fatalf("unexpected content type %q", recorder.Header().Get("Content-Type"))
	}
	if recorder.Header().Get("Content-Length") != "7" {
		t.Fatalf("unexpected content length %q", recorder.Header().Get("Content-Length"))
	}
	tag := recorder.Header().Get("ETag")
	if tag == "" || !strings.Contains(recorder.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("missing cache or disposition headers: %+v", recorder.Header())
	}

	mux := http.NewServeMux()
	NewHandler(service, testUploadLimit).Register(mux)
	request := httptest.NewRequest(http.MethodGet, "/api/chat/attachments/5", nil)
	request.Header.Set("If-None-Match", tag)
	cached := httptest.NewRecorder()
	mux.ServeHTTP(cached, request)
	if cached.Code != http.StatusNotModified {
		t.Fatalf("unexpected cached status %d", cached.Code)
	}
}

func TestDownloadPreviewAndDeniedAccess(t *testing.T) {
	service := &stubService{attachment: domainchat.Attachment{ID: 5, Kind: domainchat.KindImage, Name: "shot.png", MIME: "image/png"}}

	recorder := serve(t, service, http.MethodGet, "/api/chat/attachments/5/preview", "")
	if recorder.Code != http.StatusOK || recorder.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("unexpected preview response %d %q", recorder.Code, recorder.Header().Get("Content-Type"))
	}

	denied := &stubService{err: domainchat.ErrAttachmentDenied}
	recorder = serve(t, denied, http.MethodGet, "/api/chat/attachments/5", "")
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("unexpected denied status %d", recorder.Code)
	}
	if detail := decode(t, recorder)["error"].(map[string]any); detail["code"] != "chat_attachment_forbidden" {
		t.Fatalf("unexpected error payload: %+v", detail)
	}
}

func TestCancelDropsPendingAttachment(t *testing.T) {
	service := &stubService{}

	recorder := serve(t, service, http.MethodDelete, "/api/chat/attachments/9", "")
	if recorder.Code != http.StatusOK {
		t.Fatalf("unexpected status %d", recorder.Code)
	}
	if service.cancelled != 9 {
		t.Fatalf("unexpected cancelled id %d", service.cancelled)
	}
	if decode(t, recorder)["deleted"] != true {
		t.Fatalf("unexpected body %s", recorder.Body.String())
	}
}
