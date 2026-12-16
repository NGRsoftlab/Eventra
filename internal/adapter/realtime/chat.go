package realtime

import (
	"encoding/json"
	"time"

	"epsgen/internal/domain/chat"
)

type chatStreamMessage struct {
	ID          int64                  `json:"id"`
	SenderID    int64                  `json:"sender_id"`
	SenderName  string                 `json:"sender_name"`
	RecipientID int64                  `json:"recipient_id"`
	Body        string                 `json:"body"`
	Attachments []chatStreamAttachment `json:"attachments"`
	CreatedAt   string                 `json:"created_at"`
}

type chatStreamAttachment struct {
	ID            int64  `json:"id"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	MIME          string `json:"mime"`
	Size          int64  `json:"size"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	HasPreview    bool   `json:"has_preview"`
	PreviewWidth  int    `json:"preview_width,omitempty"`
	PreviewHeight int    `json:"preview_height,omitempty"`
}

type chatStreamFrame struct {
	Type string            `json:"type"`
	Chat chatStreamMessage `json:"chat"`
}

type chatReadFrame struct {
	Type     string `json:"type"`
	ReaderID int64  `json:"reader_id"`
	ReadAt   string `json:"read_at,omitempty"`
}

type chatClearedFrame struct {
	Type      string `json:"type"`
	PartnerID int64  `json:"partner_id"`
	Deleted   int64  `json:"deleted"`
}

type ChatNotifier struct {
	hub *Hub
}

func NewChatNotifier(hub *Hub) *ChatNotifier {
	return &ChatNotifier{hub: hub}
}

func (n *ChatNotifier) Message(userID int64, event chat.MessageEvent) int {
	payload, err := json.Marshal(chatStreamFrame{
		Type: "chat_message",
		Chat: chatStreamMessage{
			ID:          event.Message.ID,
			SenderID:    event.Message.SenderID,
			SenderName:  event.SenderName,
			RecipientID: event.Message.RecipientID,
			Body:        event.Message.Body,
			Attachments: chatStreamAttachments(event.Message.Attachments),
			CreatedAt:   event.Message.CreatedAt.UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		return 0
	}
	return n.hub.Send(userID, payload)
}

func chatStreamAttachments(attachments []chat.Attachment) []chatStreamAttachment {
	items := make([]chatStreamAttachment, 0, len(attachments))
	for _, item := range attachments {
		items = append(items, chatStreamAttachment{
			ID:            item.ID,
			Kind:          item.Kind,
			Name:          item.Name,
			MIME:          item.MIME,
			Size:          item.Size,
			Width:         item.Width,
			Height:        item.Height,
			HasPreview:    item.PreviewDigest != "",
			PreviewWidth:  item.PreviewWidth,
			PreviewHeight: item.PreviewHeight,
		})
	}
	return items
}

func (n *ChatNotifier) Read(userID int64, event chat.ReadEvent) {
	readAt := ""
	if !event.ReadAt.IsZero() {
		readAt = event.ReadAt.UTC().Format(time.RFC3339)
	}
	payload, err := json.Marshal(chatReadFrame{Type: "chat_read", ReaderID: event.ReaderID, ReadAt: readAt})
	if err != nil {
		return
	}
	n.hub.Send(userID, payload)
}

func (n *ChatNotifier) Cleared(userID int64, event chat.ClearedEvent) {
	payload, err := json.Marshal(chatClearedFrame{
		Type:      "chat_cleared",
		PartnerID: event.PartnerID,
		Deleted:   event.Deleted,
	})
	if err != nil {
		return
	}
	n.hub.Send(userID, payload)
}

type Presence struct {
	hub *Hub
}

func NewPresence(hub *Hub) Presence {
	return Presence{hub: hub}
}

func (p Presence) Online(userID int64) bool {
	return p.hub.IsOnline(userID)
}
