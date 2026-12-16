package settings

import (
	"context"
	"net/http"

	"epsgen/internal/adapter/http/httpx"
	domainsettings "epsgen/internal/domain/settings"
)

type Service interface {
	Get(ctx context.Context) (domainsettings.Settings, error)
	Update(ctx context.Context, settings domainsettings.Settings) (domainsettings.Settings, error)
	Defaults() domainsettings.Settings
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings", h.get)
	mux.HandleFunc("PUT /api/settings", h.update)
}

// @Summary Read platform settings (admin only)
// @Description Retention windows, cleanup intervals, orchestration and SSH limits together with the built-in defaults.
// @Tags settings
// @Produce json
// @Success 200 {object} SettingsResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/settings [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	current, err := h.service.Get(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SettingsResponse{
		Settings: settingsView(current),
		Defaults: settingsView(h.service.Defaults()),
	})
}

// @Summary Update platform settings (admin only)
// @Description Fields left out of the payload keep their current value. Changes apply without a restart.
// @Tags settings
// @Accept json
// @Produce json
// @Param settings body SettingsView true "Platform settings"
// @Success 200 {object} SettingsResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/settings [put]
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	current, err := h.service.Get(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, domainsettings.MaxRequestBytes)
	request := settingsView(current)
	if err := httpx.DecodeJSON(r, &request); err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.Update(r.Context(), settingsFromView(request))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SettingsResponse{
		Settings: settingsView(updated),
		Defaults: settingsView(h.service.Defaults()),
	})
}
