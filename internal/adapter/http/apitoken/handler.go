package apitoken

import (
	"context"
	"net/http"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain/apitoken"
)

type Service interface {
	List(ctx context.Context) ([]apitoken.Token, error)
	Create(ctx context.Context, name string, ttlDays int) (apitoken.Issued, error)
	Delete(ctx context.Context, id int64) error
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/profile/tokens", h.list)
	mux.HandleFunc("POST /api/profile/tokens", h.create)
	mux.HandleFunc("DELETE /api/profile/tokens/{id}", h.delete)
}

// @Summary List access tokens of the current user
// @Description Tokens authenticate MCP clients with an Authorization: Bearer header. The secret is never returned again, only its hint.
// @Tags profile
// @Produce json
// @Success 200 {object} ListResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/profile/tokens [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.List(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	views := make([]TokenView, 0, len(items))
	for _, item := range items {
		views = append(views, tokenView(item))
	}
	httpx.WriteJSON(w, http.StatusOK, ListResponse{Items: views, Count: len(views), Limit: apitoken.MaxPerUser})
}

// @Summary Issue an access token for the current user
// @Description The secret is shown once in the response. expires_in_days 0 issues a token without expiry.
// @Tags profile
// @Accept json
// @Produce json
// @Param token body CreateRequest true "Token name and lifetime"
// @Success 200 {object} CreateResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/profile/tokens [post]
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, apitoken.MaxRequestBytes)
	var req CreateRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	issued, err := h.service.Create(r.Context(), req.Name, req.ExpiresInDays)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, CreateResponse{Item: tokenView(issued.Token), Token: issued.Secret})
}

// @Summary Revoke an access token of the current user
// @Tags profile
// @Produce json
// @Param id path int true "Token identifier"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/profile/tokens/{id} [delete]
func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.Delete(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}
