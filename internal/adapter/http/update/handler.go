package update

import (
	"context"
	"net/http"

	"epsgen/internal/adapter/http/httpx"
	domainupdate "epsgen/internal/domain/update"
	"epsgen/internal/hostupdate"
)

type Service interface {
	Status(ctx context.Context) (domainupdate.Status, error)
	Check(ctx context.Context) (domainupdate.CheckState, error)
	Snapshots(ctx context.Context) ([]hostupdate.Snapshot, error)
	Apply(ctx context.Context, password string) (hostupdate.Status, error)
	Restore(ctx context.Context, password, snapshotID string) (hostupdate.Status, error)
}

type Handler struct {
	service Service
}

func NewHandler(service Service) *Handler {
	return &Handler{service: service}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/updates", h.status)
	mux.HandleFunc("POST /api/updates/check", h.check)
	mux.HandleFunc("GET /api/settings/update/snapshots", h.snapshots)
	mux.HandleFunc("POST /api/settings/update/apply", h.apply)
	mux.HandleFunc("POST /api/settings/update/restore", h.restore)
}

type confirmRequest struct {
	Password string `json:"password"`
}

type restoreRequest struct {
	Password   string `json:"password"`
	SnapshotID string `json:"snapshot_id"`
}

type snapshotListResponse struct {
	Items []hostupdate.Snapshot `json:"items"`
}

// @Summary Read platform update status
// @Description Shows the current and available releases plus the persisted host updater operation. Admin role required.
// @Tags updates
// @Produce json
// @Success 200 {object} domainupdate.Status
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/updates [get]
func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	status, err := h.service.Status(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, status)
}

// @Summary Check the release feed now
// @Tags updates
// @Produce json
// @Success 200 {object} domainupdate.CheckState
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/updates/check [post]
func (h *Handler) check(w http.ResponseWriter, r *http.Request) {
	state, err := h.service.Check(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, state)
}

// @Summary List full installation snapshots
// @Description System administrator only. Returns snapshot id, version, reason, creation date and logical size.
// @Tags updates
// @Produce json
// @Success 200 {object} snapshotListResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/settings/update/snapshots [get]
func (h *Handler) snapshots(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.Snapshots(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, snapshotListResponse{Items: items})
}

// @Summary Start a platform update
// @Description System administrator only. Requires the current password. The host verifies the signed package and creates a full snapshot before installation.
// @Tags updates
// @Accept json
// @Produce json
// @Param payload body confirmRequest true "Current system administrator password"
// @Success 202 {object} hostupdate.Status
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/settings/update/apply [post]
func (h *Handler) apply(w http.ResponseWriter, r *http.Request) {
	var request confirmRequest
	if err := decodeRequest(w, r, &request); err != nil {
		httpx.Write(w, err)
		return
	}
	status, err := h.service.Apply(r.Context(), request.Password)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, status)
}

// @Summary Restore a full platform snapshot
// @Description System administrator only. Requires the current password and a snapshot created by epsgen snapshot.
// @Tags updates
// @Accept json
// @Produce json
// @Param payload body restoreRequest true "Snapshot and current password"
// @Success 202 {object} hostupdate.Status
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/settings/update/restore [post]
func (h *Handler) restore(w http.ResponseWriter, r *http.Request) {
	var request restoreRequest
	if err := decodeRequest(w, r, &request); err != nil {
		httpx.Write(w, err)
		return
	}
	status, err := h.service.Restore(r.Context(), request.Password, request.SnapshotID)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, status)
}

func decodeRequest(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := httpx.DecodeJSON(r, target); err != nil {
		return err
	}
	return nil
}
