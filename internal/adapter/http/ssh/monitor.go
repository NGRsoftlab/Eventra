package ssh

import (
	"context"
	"net/http"

	"epsgen/internal/adapter/http/httpx"
	domainssh "epsgen/internal/domain/ssh"
)

// @Summary Sample remote host metrics and the terminal's working directory
// @Description Runs a short probe over the session's connection: CPU, memory,
// @Description network rates, disk usage, uptime, logins and the current directory
// @Description of the interactive shell. Rates need two samples, so the first call
// @Description returns null for cpu_percent and the network fields. Repeated calls
// @Description within a second share one probe. supported is false on hosts without /proc.
// @Tags ssh
// @Produce json
// @Param session_id path string true "Session ID"
// @Success 200 {object} sshclient.Monitor
// @Failure 404 {object} httpx.ErrorResponse
// @Failure 409 {object} httpx.ErrorResponse
// @Failure 502 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/monitor [get]
func (h *Handler) monitorSession(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), domainssh.MonitorTimeout)
	defer cancel()
	monitor, err := session.Monitor(ctx)
	if err != nil {
		writeSFTPError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, monitor)
}
