package chat

import (
	"context"
	"io"
	"net/http"
	"sync/atomic"

	"epsgen/internal/adapter/http/httpx"
	domainchat "epsgen/internal/domain/chat"
)

type Service interface {
	Ready(ctx context.Context) error
	Participants(ctx context.Context) ([]domainchat.Participant, error)
	Conversations(ctx context.Context) ([]domainchat.Conversation, error)
	History(ctx context.Context, partnerID int64, beforeID int64, limit int) ([]domainchat.Message, error)
	MarkRead(ctx context.Context, partnerID int64) error
	Send(ctx context.Context, recipientID int64, body string, attachments []int64) (domainchat.Message, int, error)
	Clear(ctx context.Context, partnerID int64) (int64, error)

	Upload(ctx context.Context, name string, content io.Reader) (domainchat.Attachment, error)
	Attachment(ctx context.Context, id int64) (domainchat.Attachment, io.ReadCloser, error)
	Preview(ctx context.Context, id int64) (domainchat.Attachment, io.ReadCloser, error)
	Cancel(ctx context.Context, id int64) error
}

type Handler struct {
	service        Service
	maxUploadBytes atomic.Int64
}

func NewHandler(service Service, maxUploadBytes int64) *Handler {
	handler := &Handler{service: service}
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
	mux.HandleFunc("GET /api/chat/users", h.users)
	mux.HandleFunc("GET /api/chat/conversations", h.conversations)
	mux.HandleFunc("GET /api/chat/messages", h.messages)
	mux.HandleFunc("POST /api/chat/messages", h.send)
	mux.HandleFunc("DELETE /api/chat/messages", h.clear)
	mux.HandleFunc("POST /api/chat/read", h.markRead)
	mux.HandleFunc("POST /api/chat/attachments", h.upload)
	mux.HandleFunc("GET /api/chat/attachments/{id}", h.download)
	mux.HandleFunc("GET /api/chat/attachments/{id}/preview", h.preview)
	mux.HandleFunc("DELETE /api/chat/attachments/{id}", h.cancel)
}

// @Summary List users available for chat
// @Description Returns every active user except the caller with a live online flag, so any authenticated user can start a conversation.
// @Tags chat
// @Produce json
// @Success 200 {object} UsersResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/chat/users [get]
func (h *Handler) users(w http.ResponseWriter, r *http.Request) {
	participants, err := h.service.Participants(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := userViews(participants)
	httpx.WriteJSON(w, http.StatusOK, UsersResponse{Items: items, Count: len(items)})
}

// @Summary List chat conversations for the current user
// @Description Each entry describes one dialog partner with the last message and the count of unread messages the partner sent.
// @Tags chat
// @Produce json
// @Success 200 {object} ConversationsResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/chat/conversations [get]
func (h *Handler) conversations(w http.ResponseWriter, r *http.Request) {
	conversations, err := h.service.Conversations(r.Context())
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := conversationViews(conversations)
	httpx.WriteJSON(w, http.StatusOK, ConversationsResponse{Items: items, Count: len(items)})
}

// @Summary Fetch the message history with another user
// @Description Returns messages exchanged with the user in query parameter "with", oldest first, and marks the partner's messages as read. Use "before" for older pages.
// @Tags chat
// @Produce json
// @Param with query int true "Partner user ID"
// @Param before query int false "Return messages with a smaller id (older page)"
// @Param limit query int false "Maximum number of messages (default 50)"
// @Success 200 {object} MessagesResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/chat/messages [get]
func (h *Handler) messages(w http.ResponseWriter, r *http.Request) {
	partnerID := httpx.QueryInt64(r, "with", 0)
	beforeID := httpx.QueryInt64(r, "before", 0)
	limit := httpx.QueryInt(r, "limit", 0)
	messages, err := h.service.History(r.Context(), partnerID, beforeID, limit)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	items := messageViews(messages)
	httpx.WriteJSON(w, http.StatusOK, MessagesResponse{With: partnerID, Items: items, Count: len(items)})
}

// @Summary Mark a conversation as read
// @Tags chat
// @Accept json
// @Produce json
// @Param with query int true "Partner user ID"
// @Success 200 {object} httpx.DeleteResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Router /api/chat/read [post]
func (h *Handler) markRead(w http.ResponseWriter, r *http.Request) {
	if err := h.service.MarkRead(r.Context(), httpx.QueryInt64(r, "with", 0)); err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, httpx.DeleteResponse{Deleted: true})
}

// @Summary Send a chat message to another user
// @Description Stores the message and delivers it in real time to every active session of the recipient (and the sender's other sessions). Attachments uploaded with POST /api/chat/attachments are linked to the message by their ids.
// @Tags chat
// @Accept json
// @Produce json
// @Param payload body SendMessageRequest true "Recipient, message text and attachment ids"
// @Success 200 {object} SendMessageResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/chat/messages [post]
func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	if err := h.service.Ready(r.Context()); err != nil {
		httpx.Write(w, err)
		return
	}
	var req SendMessageRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Write(w, err)
		return
	}
	message, delivered, err := h.service.Send(r.Context(), req.To, req.Body, req.Attachments)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, SendMessageResponse{Message: messageView(message), Delivered: delivered})
}

// @Summary Clear the conversation with another user
// @Description Permanently deletes every message exchanged with the user in query parameter "with" for both participants and notifies them over the notification stream.
// @Tags chat
// @Produce json
// @Param with query int true "Partner user ID"
// @Success 200 {object} ClearConversationResponse
// @Failure 400 {object} httpx.ErrorResponse
// @Failure 401 {object} httpx.ErrorResponse
// @Failure 404 {object} httpx.ErrorResponse
// @Router /api/chat/messages [delete]
func (h *Handler) clear(w http.ResponseWriter, r *http.Request) {
	partnerID := httpx.QueryInt64(r, "with", 0)
	deleted, err := h.service.Clear(r.Context(), partnerID)
	if err != nil {
		httpx.Write(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, ClearConversationResponse{With: partnerID, Deleted: deleted})
}
