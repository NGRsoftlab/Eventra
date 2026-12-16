package ldap

import (
	"context"
	"net/http"

	"epsgen/internal/adapter/http/httpx"
	domainldap "epsgen/internal/domain/ldap"
)

type Service interface {
	Get(ctx context.Context) (domainldap.Settings, error)
	Update(ctx context.Context, settings domainldap.Settings) (domainldap.Settings, error)
	Test(ctx context.Context, settings domainldap.Settings) (domainldap.ProbeResult, error)
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/settings/ldap", h.get)
	mux.HandleFunc("PUT /api/settings/ldap", h.update)
	mux.HandleFunc("POST /api/settings/ldap/test", h.test)
}

// @Summary Read LDAP sign-in settings (system administrator only)
// @Description The bind password is never returned, only the has_bind_password flag.
// @Tags settings
// @Produce json
// @Success 200 {object} SettingsResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/settings/ldap [get]
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	current, err := h.service.Get(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SettingsResponse{
		Settings: settingsView(current),
		Defaults: settingsView(domainldap.Defaults()),
	})
}

// @Summary Update LDAP sign-in settings (system administrator only)
// @Description Fields left out of the payload keep their current value. An empty bind_password keeps the stored one. Changes apply without a restart.
// @Tags settings
// @Accept json
// @Produce json
// @Param settings body SettingsRequest true "LDAP settings"
// @Success 200 {object} SettingsResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/settings/ldap [put]
func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	next, err := h.decode(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.Update(r.Context(), next)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SettingsResponse{
		Settings: settingsView(updated),
		Defaults: settingsView(domainldap.Defaults()),
	})
}

// @Summary Check the LDAP connection (system administrator only)
// @Description Dials the configured servers, binds with the service account and counts a few entries under the user base. Settings are not saved.
// @Tags settings
// @Accept json
// @Produce json
// @Param settings body SettingsRequest true "LDAP settings to probe"
// @Success 200 {object} ProbeResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/settings/ldap/test [post]
func (h *Handler) test(w http.ResponseWriter, r *http.Request) {
	candidate, err := h.decode(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	result, err := h.service.Test(r.Context(), candidate)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, probeResponse(result))
}

func (h *Handler) decode(w http.ResponseWriter, r *http.Request) (domainldap.Settings, error) {
	current, err := h.service.Get(r.Context())
	if err != nil {
		return domainldap.Settings{}, err
	}
	r.Body = http.MaxBytesReader(w, r.Body, domainldap.MaxRequestBytes)
	request := settingsRequest(current)
	if err := httpx.DecodeJSON(r, &request); err != nil {
		return domainldap.Settings{}, err
	}
	return settingsFromRequest(request)
}
