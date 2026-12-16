package snake

import (
	"context"
	"net/http"

	"epsgen/internal/adapter/http/httpx"
	domainsnake "epsgen/internal/domain/snake"
)

type Service interface {
	Get(ctx context.Context) (domainsnake.Board, error)
	Start(ctx context.Context) (domainsnake.Session, error)
	Submit(ctx context.Context, sessionID string, ticks int, moves []domainsnake.Move) (domainsnake.Board, error)
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/profile/snake", h.get)
	mux.HandleFunc("POST /api/profile/snake/session", h.start)
	mux.HandleFunc("PUT /api/profile/snake", h.submit)
}

// @Summary Read the current user's best score and leaderboard
// @Tags profile
// @Produce json
// @Success 200 {object} BoardResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/profile/snake [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	board, err := h.service.Get(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, boardResponse(board))
}

// @Summary Start a verifiable game session
// @Tags profile
// @Produce json
// @Success 200 {object} SessionResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/profile/snake/session [post]
func (h *Handler) start(w http.ResponseWriter, r *http.Request) {
	session, err := h.service.Start(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SessionResponse{SessionID: session.ID, Seed: session.Seed})
}

// @Summary Finish a game session
// @Description The server replays the direction changes with the session seed and calculates the score itself.
// @Tags profile
// @Accept json
// @Produce json
// @Param replay body SubmitRequest true "Game replay"
// @Success 200 {object} BoardResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/profile/snake [put]
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainsnake.MaxRequestBytes)
	var req SubmitRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	moves := make([]domainsnake.Move, 0, len(req.Moves))
	for _, move := range req.Moves {
		moves = append(moves, domainsnake.Move{Tick: move.Tick, Direction: move.Direction})
	}
	board, err := h.service.Submit(r.Context(), req.SessionID, req.Ticks, moves)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, boardResponse(board))
}
