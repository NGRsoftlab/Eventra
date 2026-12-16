package snake

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	domainsnake "epsgen/internal/domain/snake"
)

type stubService struct {
	board     domainsnake.Board
	session   domainsnake.Session
	sessionID string
	ticks     int
	moves     []domainsnake.Move
}

func (s *stubService) Get(context.Context) (domainsnake.Board, error) {
	return s.board, nil
}

func (s *stubService) Start(context.Context) (domainsnake.Session, error) {
	return s.session, nil
}

func (s *stubService) Submit(_ context.Context, sessionID string, ticks int, moves []domainsnake.Move) (domainsnake.Board, error) {
	s.sessionID = sessionID
	s.ticks = ticks
	s.moves = moves
	return s.board, nil
}

func serve(t *testing.T, service Service, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	NewHandler(service).Register(mux)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	return response
}

func TestSessionAndReplayRoutes(t *testing.T) {
	moment := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	service := &stubService{
		session: domainsnake.Session{ID: "session-id", Seed: 42},
		board: domainsnake.Board{UserID: 7, BestScore: 120, Rank: 1, Leaders: []domainsnake.Leader{{
			UserID: 7, Username: "alice", Score: 120, Rank: 1, UpdatedAt: moment,
		}}},
	}
	started := serve(t, service, httptest.NewRequest(http.MethodPost, "/api/profile/snake/session", nil))
	if started.Code != http.StatusOK {
		t.Fatalf("start status = %d, body = %s", started.Code, started.Body.String())
	}
	var session SessionResponse
	if err := json.Unmarshal(started.Body.Bytes(), &session); err != nil || session.SessionID != "session-id" || session.Seed != 42 {
		t.Fatalf("session = %+v, %v", session, err)
	}

	request := httptest.NewRequest(http.MethodPut, "/api/profile/snake", strings.NewReader(
		`{"session_id":"session-id","ticks":2,"moves":[{"tick":0,"direction":"up"}]}`))
	finished := serve(t, service, request)
	if finished.Code != http.StatusOK {
		t.Fatalf("submit status = %d, body = %s", finished.Code, finished.Body.String())
	}
	if service.sessionID != "session-id" || service.ticks != 2 || len(service.moves) != 1 ||
		service.moves[0].Direction != domainsnake.Up {
		t.Fatalf("replay = %q %d %+v", service.sessionID, service.ticks, service.moves)
	}
	var board BoardResponse
	if err := json.Unmarshal(finished.Body.Bytes(), &board); err != nil || board.BestScore != 120 ||
		len(board.Items) != 1 || board.Items[0].Username != "alice" {
		t.Fatalf("board = %+v, %v", board, err)
	}

	listed := serve(t, service, httptest.NewRequest(http.MethodGet, "/api/profile/snake", nil))
	if listed.Code != http.StatusOK {
		t.Fatalf("get status = %d", listed.Code)
	}
}

func TestSubmitRejectsMalformedJSON(t *testing.T) {
	service := &stubService{}
	request := httptest.NewRequest(http.MethodPut, "/api/profile/snake", strings.NewReader(`{"ticks":`))
	response := serve(t, service, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", response.Code)
	}
	if service.sessionID != "" {
		t.Fatal("service called for malformed request")
	}
}
