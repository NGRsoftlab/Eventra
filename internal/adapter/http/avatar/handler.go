package avatar

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain"
	domainavatar "epsgen/internal/domain/avatar"
)

type Service interface {
	Upload(ctx context.Context, data []byte) (domainavatar.Avatar, error)
	Remove(ctx context.Context) error
	ByUserID(ctx context.Context, userID int64) (domainavatar.Avatar, error)
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/avatars/{id}", h.get)
	mux.HandleFunc("PUT /api/profile/avatar", h.upload)
	mux.HandleFunc("DELETE /api/profile/avatar", h.remove)
}

// @Summary Read the avatar of a user
// @Tags profile
// @Produce jpeg
// @Param id path int true "User identifier"
// @Success 200 {string} binary "Avatar image"
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/avatars/{id} [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, err := h.service.ByUserID(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	tag := `"` + strconv.FormatInt(item.UpdatedAt.UnixNano(), 10) + `"`
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", item.MIME)
	w.Header().Set("Content-Length", strconv.Itoa(len(item.Image)))
	_, _ = w.Write(item.Image)
}

// @Summary Replace the avatar of the current user
// @Tags profile
// @Accept png
// @Produce json
// @Param image body string true "Raw PNG, JPEG or GIF image"
// @Success 200 {object} AvatarResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/profile/avatar [put]
func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, domainavatar.MaxUploadBytes)
	data, err := io.ReadAll(body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.Write(w, domainavatar.ErrImageTooLarge)
			return
		}
		httpx.Write(w, domain.Invalid("cannot read the image body"))
		return
	}
	stored, err := h.service.Upload(r.Context(), data)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, avatarResponse(stored))
}

// @Summary Drop the avatar of the current user
// @Tags profile
// @Produce json
// @Success 200 {object} DeletedResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/profile/avatar [delete]
func (h *Handler) remove(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Remove(r.Context()); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, DeletedResponse{Deleted: true})
}
