package script

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/adapter/http/httpx"
	domainscript "epsgen/internal/domain/script"
	"epsgen/internal/safego"
)

type terminalControl struct {
	Type string `json:"type"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

type terminalEvent struct {
	Type    string `json:"type"`
	Message string `json:"message,omitempty"`
}

// @Summary Attach a terminal to a running script over WebSocket
// @Tags scripts
// @Param run_id path string true "Run ID"
// @Success 101 {string} string "Switching Protocols"
// @Router /api/script-runs/{run_id}/attach [get]
func (h *Handler) attachRun(w http.ResponseWriter, r *http.Request) {
	runID := strings.TrimSpace(r.PathValue("run_id"))
	if runID == "" {
		httpx.Write(w, domainscript.ErrRunRequired)
		return
	}
	if _, err := h.service.GetRun(r.Context(), runID); err != nil {
		httpx.Write(w, err)
		return
	}
	attachment := h.service.Attach(runID, domainscript.TerminalBuffer)
	if !attachment.Found {
		httpx.Write(w, domainscript.ErrTerminalGone)
		return
	}
	defer attachment.Cancel()

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.originPatterns})
	if err != nil {
		log.Printf("api: script attach upgrade failed run=%s: %v", runID, err)
		return
	}
	conn.SetReadLimit(domainscript.TerminalFrame)
	defer func() { _ = conn.CloseNow() }()

	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	if attachment.Truncated {
		writeTerminalEvent(ctx, conn, terminalEvent{Type: "notice", Message: "показан только хвост вывода"})
	}
	if len(attachment.Scrollback) > 0 {
		if err := conn.Write(ctx, websocket.MessageBinary, attachment.Scrollback); err != nil {
			return
		}
	}
	safego.Go("script terminal input", func() { h.pumpTerminalInput(ctx, stop, conn, runID) })

	ping := time.NewTicker(domainscript.TerminalPing)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-attachment.Done:
			status := "finished"
			if current, ok := h.service.RunnerStatus(runID); ok {
				status = current.Status
			}
			writeTerminalEvent(ctx, conn, terminalEvent{Type: "exit", Message: status})
			_ = conn.Close(websocket.StatusNormalClosure, "run ended")
			return
		case chunk, ok := <-attachment.Output:
			if !ok {
				status := "finished"
				if current, found := h.service.RunnerStatus(runID); found {
					status = current.Status
				}
				writeTerminalEvent(ctx, conn, terminalEvent{Type: "exit", Message: status})
				_ = conn.Close(websocket.StatusNormalClosure, "run ended")
				return
			}
			if err := conn.Write(ctx, websocket.MessageBinary, chunk); err != nil {
				return
			}
		case <-ping.C:
			pingCtx, cancel := context.WithTimeout(ctx, domainscript.TerminalTimeout)
			err := conn.Ping(pingCtx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

func (h *Handler) pumpTerminalInput(ctx context.Context, stop context.CancelFunc, conn *websocket.Conn, runID string) {
	defer stop()
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageBinary {
			if err := h.service.Write(runID, data); err != nil {
				return
			}
			continue
		}
		var control terminalControl
		if json.Unmarshal(data, &control) != nil {
			continue
		}
		if control.Type == "resize" {
			_ = h.service.Resize(runID, control.Cols, control.Rows)
		}
	}
}

func writeTerminalEvent(ctx context.Context, conn *websocket.Conn, event terminalEvent) {
	payload, err := json.Marshal(event)
	if err == nil {
		_ = conn.Write(ctx, websocket.MessageText, payload)
	}
}
