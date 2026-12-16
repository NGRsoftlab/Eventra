package ssh

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/domain"
	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/sshclient"
	sshusecase "epsgen/internal/usecase/ssh"
)

type Service interface {
	Hosts(ctx context.Context) ([]domainssh.Host, error)
	CreateHost(ctx context.Context, host domainssh.Host) (domainssh.Host, error)
	UpdateHost(ctx context.Context, id int64, host domainssh.Host) (domainssh.Host, error)
	DeleteHost(ctx context.Context, id int64) error
	TestHost(ctx context.Context, id int64) (sshusecase.TestResult, error)
	KnownHosts(ctx context.Context) ([]domainssh.KnownHost, error)
	DeleteKnownHost(ctx context.Context, id int64) error
	OpenSession(ctx context.Context, hostID int64, cols int, rows int) (sshclient.SessionInfo, error)
	Sessions(ctx context.Context) ([]sshclient.SessionInfo, error)
	Session(ctx context.Context, id string) (*sshclient.Session, error)
	CloseSession(ctx context.Context, id string) error
	RecordFileAction(ctx context.Context, action string, session *sshclient.Session, details map[string]any)
	RecordFileFailure(ctx context.Context, action string, session *sshclient.Session, err error, details map[string]any)
}

type Handler struct {
	service        Service
	originPatterns []string
	maxUploadBytes atomic.Int64
}

func NewHandler(service Service, originPatterns []string, maxUploadBytes int64) *Handler {
	handler := &Handler{service: service, originPatterns: originPatterns}
	handler.SetMaxUploadBytes(maxUploadBytes)
	return handler
}

func (h *Handler) SetMaxUploadBytes(limit int64) {
	if limit < 0 {
		limit = 0
	}
	h.maxUploadBytes.Store(limit)
}

func (h *Handler) MaxUploadBytes() int64 {
	return h.maxUploadBytes.Load()
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ssh/hosts", h.listHosts)
	mux.HandleFunc("POST /api/ssh/hosts", h.createHost)
	mux.HandleFunc("PUT /api/ssh/hosts/{id}", h.saveHost)
	mux.HandleFunc("DELETE /api/ssh/hosts/{id}", h.deleteHost)
	mux.HandleFunc("POST /api/ssh/hosts/{id}/test", h.testHost)
	mux.HandleFunc("GET /api/ssh/known-hosts", h.listKnownHosts)
	mux.HandleFunc("DELETE /api/ssh/known-hosts/{id}", h.deleteKnownHost)
	mux.HandleFunc("GET /api/ssh/sessions", h.listSessions)
	mux.HandleFunc("POST /api/ssh/sessions", h.openSession)
	mux.HandleFunc("DELETE /api/ssh/sessions/{session_id}", h.closeSession)
	mux.HandleFunc("GET /api/ssh/sessions/{session_id}/attach", h.attachSession)
	mux.HandleFunc("GET /api/ssh/sessions/{session_id}/files", h.listFiles)
	mux.HandleFunc("POST /api/ssh/sessions/{session_id}/files/mkdir", h.makeDirectory)
	mux.HandleFunc("POST /api/ssh/sessions/{session_id}/files/rename", h.renameFile)
	mux.HandleFunc("POST /api/ssh/sessions/{session_id}/files/delete", h.deleteFile)
	mux.HandleFunc("POST /api/ssh/sessions/{session_id}/files/chmod", h.chmodFile)
	mux.HandleFunc("GET /api/ssh/sessions/{session_id}/files/content", h.readFileContent)
	mux.HandleFunc("PUT /api/ssh/sessions/{session_id}/files/content", h.writeFileContent)
	mux.HandleFunc("GET /api/ssh/sessions/{session_id}/monitor", h.monitorSession)
	mux.HandleFunc("GET /api/ssh/sessions/{session_id}/download", h.downloadFile)
	mux.HandleFunc("GET /api/ssh/sessions/{session_id}/download-archive", h.downloadDirectory)
	mux.HandleFunc("POST /api/ssh/sessions/{session_id}/upload", h.uploadFile)
}

// @Summary List the current user's saved SSH hosts
// @Description Passwords are stored encrypted and are never returned.
// @Tags ssh
// @Produce json
// @Success 200 {object} HostsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/ssh/hosts [get]
func (h *Handler) listHosts(w http.ResponseWriter, r *http.Request) {
	hosts, err := h.service.Hosts(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]HostResponse, 0, len(hosts))
	for _, host := range hosts {
		items = append(items, hostResponse(host))
	}
	httpx.WriteJSON(w, http.StatusOK, HostsResponse{Items: items, Count: len(items)})
}

// @Summary Create an SSH host
// @Tags ssh
// @Accept json
// @Produce json
// @Param host body HostRequest true "Host payload"
// @Success 200 {object} HostResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/ssh/hosts [post]
func (h *Handler) createHost(w http.ResponseWriter, r *http.Request) {
	host, err := readHost(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	created, err := h.service.CreateHost(r.Context(), host)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, hostResponse(created))
}

// @Summary Update an SSH host
// @Description Leaving password out of the payload keeps the stored one.
// @Tags ssh
// @Accept json
// @Produce json
// @Param id path int true "Host ID"
// @Param host body HostRequest true "Host payload"
// @Success 200 {object} HostResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Router /api/ssh/hosts/{id} [put]
func (h *Handler) saveHost(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	host, err := readHost(w, r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	updated, err := h.service.UpdateHost(r.Context(), id, host)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, hostResponse(updated))
}

// @Summary Delete an SSH host
// @Tags ssh
// @Produce json
// @Param id path int true "Host ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/ssh/hosts/{id} [delete]
func (h *Handler) deleteHost(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.DeleteHost(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Check that a saved SSH host accepts the stored credentials
// @Description Opens a connection and closes it immediately. On first contact
// @Description the host key is pinned; afterwards a changed key is refused.
// @Tags ssh
// @Produce json
// @Param id path int true "Host ID"
// @Success 200 {object} TestResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/ssh/hosts/{id}/test [post]
func (h *Handler) testHost(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	result, err := h.service.TestHost(r.Context(), id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, TestResponse{
		OK:            true,
		Fingerprint:   result.Fingerprint,
		KeyType:       result.KeyType,
		ServerVersion: result.ServerVersion,
		Pinned:        result.Pinned,
	})
}

// @Summary List pinned SSH host keys
// @Description Host keys are pinned per user: only the caller's own pins are returned.
// @Tags ssh
// @Produce json
// @Success 200 {object} KnownHostsResponse
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/ssh/known-hosts [get]
func (h *Handler) listKnownHosts(w http.ResponseWriter, r *http.Request) {
	hosts, err := h.service.KnownHosts(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := make([]KnownHostResponse, 0, len(hosts))
	for _, host := range hosts {
		items = append(items, knownHostResponse(host))
	}
	httpx.WriteJSON(w, http.StatusOK, KnownHostsResponse{Items: items, Count: len(items)})
}

// @Summary Forget a pinned SSH host key
// @Description Un-pinning is what lets a changed key be accepted. Pins are per
// @Description user, so callers can only forget their own keys; the next
// @Description connection pins whatever it is offered.
// @Tags ssh
// @Produce json
// @Param id path int true "Known host ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/ssh/known-hosts/{id} [delete]
func (h *Handler) deleteKnownHost(w http.ResponseWriter, r *http.Request) {
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	if err := h.service.DeleteKnownHost(r.Context(), id); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Open a live SSH session against a saved host
// @Description The session outlives the request, so the terminal WebSocket can
// @Description attach and reattach to it. Connection problems are reported here
// @Description as ordinary HTTP errors rather than inside the socket.
// @Tags ssh
// @Accept json
// @Produce json
// @Param payload body OpenSessionRequest true "Host and initial window size"
// @Success 200 {object} sshclient.SessionInfo
// @Failure 403 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 429 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions [post]
func (h *Handler) openSession(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, domainssh.MaxOpenBytes)
	var req OpenSessionRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	info, err := h.service.OpenSession(r.Context(), req.HostID, req.Cols, req.Rows)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, info)
}

// @Summary List the current user's live SSH sessions
// @Tags ssh
// @Produce json
// @Success 200 {object} SessionsResponse
// @Router /api/ssh/sessions [get]
func (h *Handler) listSessions(w http.ResponseWriter, r *http.Request) {
	items, err := h.service.Sessions(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SessionsResponse{Items: items, Count: len(items)})
}

// @Summary Close a live SSH session
// @Tags ssh
// @Produce json
// @Param session_id path string true "Session ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id} [delete]
func (h *Handler) closeSession(w http.ResponseWriter, r *http.Request) {
	if err := h.service.CloseSession(r.Context(), strings.TrimSpace(r.PathValue("session_id"))); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

func (h *Handler) session(w http.ResponseWriter, r *http.Request) (*sshclient.Session, bool) {
	session, err := h.service.Session(r.Context(), strings.TrimSpace(r.PathValue("session_id")))
	if err != nil {
		httpx.Write(w, err)
		return nil, false
	}
	return session, true
}

func writeSFTPError(w http.ResponseWriter, err error) {
	message := err.Error()
	switch {
	case strings.Contains(message, sshclient.ErrSessionClosed.Error()):
		httpx.WriteError(w, http.StatusConflict, "ssh_session_closed", message)
	case strings.Contains(message, "permission denied"):
		httpx.WriteError(w, http.StatusForbidden, "ssh_permission_denied", message)
	case strings.Contains(message, "file does not exist"), strings.Contains(message, "no such file"):
		httpx.WriteError(w, http.StatusNotFound, "ssh_path_not_found", message)
	default:
		httpx.WriteError(w, http.StatusBadGateway, "ssh_sftp_error", message)
	}
}

func decodeFilesBody(w http.ResponseWriter, r *http.Request, target any) error {
	r.Body = http.MaxBytesReader(w, r.Body, domainssh.MaxFilesBytes)
	return httpx.DecodeJSON(r, target)
}

func readHost(w http.ResponseWriter, r *http.Request) (domainssh.Host, error) {
	r.Body = http.MaxBytesReader(w, r.Body, domainssh.MaxHostBytes)
	var req HostRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return domainssh.Host{}, err
	}
	return domainssh.New(domainssh.Host{
		Name:     req.Name,
		Host:     req.Host,
		Port:     req.Port,
		Username: req.Username,
		Password: req.Password,
	})
}

var _ = domain.ErrNotFound
var _ = time.Second
