package ssh

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	domainssh "epsgen/internal/domain/ssh"
	"epsgen/internal/safego"
	"epsgen/internal/sshclient"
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

// @Summary Attach a terminal to a live SSH session over WebSocket
// @Description Binary frames carry raw terminal bytes in both directions; text
// @Description frames carry JSON control messages such as {"type":"resize"}.
// @Tags ssh
// @Param session_id path string true "Session ID"
// @Success 101 {string} string "Switching Protocols"
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/ssh/sessions/{session_id}/attach [get]
func (h *Handler) attachSession(w http.ResponseWriter, r *http.Request) {
	session, ok := h.session(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("session_id"))

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.originPatterns})
	if err != nil {
		log.Printf("api: ssh attach upgrade failed session=%s: %v", id, err)
		return
	}
	conn.SetReadLimit(domainssh.TerminalFrame)
	defer func() { _ = conn.CloseNow() }()

	scrollback, truncated, output, cancel := session.Attach(domainssh.TerminalBuffer)
	defer cancel()

	ctx, stop := context.WithCancel(r.Context())
	defer stop()

	if truncated {
		writeTerminalEvent(ctx, conn, terminalEvent{
			Type:    "notice",
			Message: "показан только хвост вывода: начало сессии вытеснено из буфера",
		})
	}
	if len(scrollback) > 0 {
		if err := conn.Write(ctx, websocket.MessageBinary, scrollback); err != nil {
			return
		}
	}

	safego.Go("ssh terminal input", func() { pumpTerminalInput(ctx, stop, conn, session) })

	ping := time.NewTicker(domainssh.TerminalPing)
	defer ping.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-session.Done():
			info := session.Info()
			writeTerminalEvent(ctx, conn, terminalEvent{Type: "exit", Message: info.CloseReason})
			_ = conn.Close(websocket.StatusNormalClosure, "session ended")
			return
		case chunk, ok := <-output:
			if !ok {
				_ = conn.Close(websocket.StatusNormalClosure, "detached")
				return
			}
			if err := conn.Write(ctx, websocket.MessageBinary, chunk); err != nil {
				return
			}
		case <-ping.C:
			pingCtx, cancelPing := context.WithTimeout(ctx, domainssh.TerminalTimeout)
			err := conn.Ping(pingCtx)
			cancelPing()
			if err != nil {
				return
			}
		}
	}
}

func pumpTerminalInput(ctx context.Context, stop context.CancelFunc, conn *websocket.Conn, session *sshclient.Session) {
	defer stop()
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageBinary {
			if err := session.Write(data); err != nil {
				return
			}
			continue
		}
		var control terminalControl
		if err := json.Unmarshal(data, &control); err != nil {
			continue
		}
		switch control.Type {
		case "resize":
			if err := session.Resize(control.Cols, control.Rows); err != nil {
				return
			}
		case "ping":
		}
	}
}

func writeTerminalEvent(ctx context.Context, conn *websocket.Conn, event terminalEvent) {
	payload, err := json.Marshal(event)
	if err != nil {
		return
	}
	_ = conn.Write(ctx, websocket.MessageText, payload)
}
