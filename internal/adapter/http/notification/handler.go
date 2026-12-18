package notification

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/adapter/http/httpx"
	"epsgen/internal/adapter/realtime"
	"epsgen/internal/domain"
	"epsgen/internal/domain/audit"
	"epsgen/internal/domain/identity"
	domainnotification "epsgen/internal/domain/notification"
	"epsgen/internal/safego"
)

const (
	writeTimeout  = 10 * time.Second
	pingTimeout   = 10 * time.Second
	pingInterval  = 30 * time.Second
	readLimit     = 4 << 10
	maxMessageLen = 2000
)

type Message struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	From    string `json:"from"`
	SentAt  string `json:"sent_at"`
}

type SendRequest struct {
	Message string `json:"message"`
}

type BroadcastResponse struct {
	Users     int `json:"users"`
	Delivered int `json:"delivered"`
}

type presenceFrame struct {
	Type   string `json:"type"`
	UserID int64  `json:"user_id"`
	Online bool   `json:"online"`
}

type presenceSnapshot struct {
	Online    []int64 `json:"online"`
	UpdatedAt string  `json:"updated_at"`
}

type PersistentService interface {
	List(ctx context.Context, recipientID int64, limit int) (domainnotification.List, error)
	MarkRead(ctx context.Context, recipientID, id int64) (domainnotification.Notification, error)
}

type Handler struct {
	hub            *realtime.Hub
	audit          audit.Recorder
	persistent     PersistentService
	originPatterns []string
	presence       *realtime.Feed
}

func NewHandler(hub *realtime.Hub, persistent PersistentService, recorder audit.Recorder, originPatterns []string) *Handler {
	if recorder == nil {
		recorder = audit.NoopRecorder{}
	}
	handler := &Handler{hub: hub, persistent: persistent, audit: recorder, originPatterns: originPatterns}
	handler.presence = realtime.NewFeed("presence", func(context.Context) (any, error) {
		return presenceSnapshot{
			Online:    hub.OnlineIDs(),
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}, nil
	})
	return handler
}

func (h *Handler) Feeds() []*realtime.Feed {
	return []*realtime.Feed{h.presence}
}

func (h *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/notifications", h.list)
	mux.HandleFunc("POST /api/notifications/{id}/read", h.markRead)
	mux.HandleFunc("GET /api/notifications/stream", h.stream)
	mux.HandleFunc("GET /api/presence/stream", h.presenceStream)
	mux.HandleFunc("POST /api/users/broadcast", h.broadcast)
}

// @Summary List persistent notifications for the current user
// @Tags notifications
// @Produce json
// @Param limit query int false "Page size (default 50, max 200)"
// @Success 200 {object} domainnotification.List
// @Failure 503 {object} httpx.ErrorResponse
// @Router /api/notifications [get]
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	user, _ := identity.UserFrom(r.Context())
	items, err := h.persistent.List(r.Context(), user.ID, httpx.QueryInt(r, "limit", domainnotification.DefaultLimit))
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, items)
}

// @Summary Mark a persistent notification as read
// @Tags notifications
// @Produce json
// @Param id path int true "Notification ID"
// @Success 200 {object} domainnotification.Notification
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/notifications/{id}/read [post]
func (h *Handler) markRead(w http.ResponseWriter, r *http.Request) {
	user, _ := identity.UserFrom(r.Context())
	id, err := httpx.PathInt64(r, "id")
	if err != nil {
		httpx.Write(w, err)
		return
	}
	item, err := h.persistent.MarkRead(r.Context(), user.ID, id)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, item)
}

// @Summary Stream personal notifications over WebSocket
// @Description Each text frame carries a notification message delivered to the authenticated user, such as an announcement from an administrator.
// @Tags notifications
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/notifications/stream [get]
func (h *Handler) stream(w http.ResponseWriter, r *http.Request) {
	user, ok := identity.UserFrom(r.Context())
	if !ok {
		httpx.WriteUnauthorized(w)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: h.originPatterns})
	if err != nil {
		log.Printf("api: notification stream upgrade failed: %v", err)
		return
	}
	conn.SetReadLimit(readLimit)
	defer func() { _ = conn.CloseNow() }()

	ctx, stop := context.WithCancel(r.Context())
	defer stop()

	safego.Go("notification socket reader", func() {
		defer stop()
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	})

	id, ch, becameOnline := h.hub.Subscribe(user.ID)
	if becameOnline {
		h.broadcastPresence(user.ID, true)
	}
	defer func() {
		if h.hub.Unsubscribe(user.ID, id) {
			h.broadcastPresence(user.ID, false)
		}
	}()

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case payload, ok := <-ch:
			if !ok {
				_ = conn.Close(websocket.StatusNormalClosure, "closed")
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := conn.Write(writeCtx, websocket.MessageText, payload)
			cancel()
			if err != nil {
				return
			}
		case <-ping.C:
			pingCtx, cancelPing := context.WithTimeout(ctx, pingTimeout)
			err := conn.Ping(pingCtx)
			cancelPing()
			if err != nil {
				return
			}
		}
	}
}

// @Summary Stream online-user presence over WebSocket (admin only)
// @Description Each text frame carries the set of user IDs that currently hold an open notification stream. Unchanged snapshots are suppressed and keep-alive pings are sent periodically.
// @Tags users
// @Success 101 {string} string "Switching Protocols"
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/presence/stream [get]
func (h *Handler) presenceStream(w http.ResponseWriter, r *http.Request) {
	realtime.ServeFeed(w, r, h.presence, h.originPatterns)
}

// @Summary Send a notification to every online user (admin only)
// @Description Delivers the same real-time notification to every active session of every online user except the sender. Messages are not stored: users who are offline will not receive it.
// @Tags users
// @Accept json
// @Produce json
// @Param payload body SendRequest true "Message text"
// @Success 200 {object} BroadcastResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 403 {object} httpx.ErrorResponse
// @Router /api/users/broadcast [post]
func (h *Handler) broadcast(w http.ResponseWriter, r *http.Request) {
	message, err := readMessage(r)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	actor, _ := identity.UserFrom(r.Context())
	payload, err := encodeMessage("admin_broadcast", message, actor.Username)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	users, delivered := h.hub.SendAllExcept(actor.ID, payload)
	h.audit.Record(r.Context(), audit.Event{
		Action:     "user.message.broadcast",
		EntityType: "user",
		Details:    map[string]any{"users": users, "delivered": delivered},
	})
	httpx.WriteJSON(w, http.StatusOK, BroadcastResponse{Users: users, Delivered: delivered})
}

func readMessage(r *http.Request) (string, error) {
	var req SendRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		return "", err
	}
	message := strings.TrimSpace(req.Message)
	if message == "" {
		return "", domain.Invalid("message is required")
	}
	if len([]rune(message)) > maxMessageLen {
		message = string([]rune(message)[:maxMessageLen])
	}
	return message, nil
}

func encodeMessage(kind, message, from string) ([]byte, error) {
	payload, err := json.Marshal(Message{
		Type:    kind,
		Message: message,
		From:    from,
		SentAt:  time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return nil, domain.Internal(err)
	}
	return payload, nil
}

func (h *Handler) broadcastPresence(userID int64, online bool) {
	payload, err := json.Marshal(presenceFrame{Type: "presence", UserID: userID, Online: online})
	if err != nil {
		return
	}
	h.hub.Broadcast(payload)
}
