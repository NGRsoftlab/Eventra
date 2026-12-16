package chat

import (
	"time"

	domainchat "epsgen/internal/domain/chat"
)

type AttachmentView struct {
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
	CreatedAt     string `json:"created_at"`
}

type MessageView struct {
	ID          int64            `json:"id"`
	SenderID    int64            `json:"sender_id"`
	RecipientID int64            `json:"recipient_id"`
	Body        string           `json:"body"`
	Attachments []AttachmentView `json:"attachments"`
	Read        bool             `json:"read"`
	ReadAt      string           `json:"read_at,omitempty"`
	CreatedAt   string           `json:"created_at"`
}

type ConversationView struct {
	PartnerID       int64  `json:"partner_id"`
	PartnerName     string `json:"partner_name"`
	PartnerOnline   bool   `json:"partner_online"`
	PartnerAvatarAt string `json:"partner_avatar_updated_at,omitempty"`
	LastMessageID   int64  `json:"last_message_id"`
	LastSenderID    int64  `json:"last_sender_id"`
	LastBody        string `json:"last_body"`
	LastAttachment  string `json:"last_attachment,omitempty"`
	LastCreatedAt   string `json:"last_created_at"`
	Unread          int    `json:"unread"`
}

type UserView struct {
	ID              int64  `json:"id"`
	Username        string `json:"username"`
	Online          bool   `json:"online"`
	AvatarUpdatedAt string `json:"avatar_updated_at,omitempty"`
}

type MessagesResponse struct {
	With  int64         `json:"with"`
	Items []MessageView `json:"items"`
	Count int           `json:"count"`
}

type ConversationsResponse struct {
	Items []ConversationView `json:"items"`
	Count int                `json:"count"`
}

type UsersResponse struct {
	Items []UserView `json:"items"`
	Count int        `json:"count"`
}

type SendMessageRequest struct {
	To          int64   `json:"to"`
	Body        string  `json:"body"`
	Attachments []int64 `json:"attachments"`
}

type ClearConversationResponse struct {
	With    int64 `json:"with"`
	Deleted int64 `json:"deleted"`
}

type SendMessageResponse struct {
	Message   MessageView `json:"message"`
	Delivered int         `json:"delivered"`
}

type AttachmentResponse struct {
	Attachment AttachmentView `json:"attachment"`
}

func messageView(message domainchat.Message) MessageView {
	return MessageView{
		ID:          message.ID,
		SenderID:    message.SenderID,
		RecipientID: message.RecipientID,
		Body:        message.Body,
		Attachments: attachmentViews(message.Attachments),
		Read:        message.Read(),
		ReadAt:      readAtView(message.ReadAt),
		CreatedAt:   message.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func attachmentView(item domainchat.Attachment) AttachmentView {
	return AttachmentView{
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
		CreatedAt:     item.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func attachmentViews(attachments []domainchat.Attachment) []AttachmentView {
	items := make([]AttachmentView, 0, len(attachments))
	for _, item := range attachments {
		items = append(items, attachmentView(item))
	}
	return items
}

func messageViews(messages []domainchat.Message) []MessageView {
	items := make([]MessageView, 0, len(messages))
	for _, message := range messages {
		items = append(items, messageView(message))
	}
	return items
}

func conversationViews(conversations []domainchat.Conversation) []ConversationView {
	items := make([]ConversationView, 0, len(conversations))
	for _, conversation := range conversations {
		items = append(items, ConversationView{
			PartnerID:       conversation.PartnerID,
			PartnerName:     conversation.PartnerName,
			PartnerOnline:   conversation.PartnerOnline,
			PartnerAvatarAt: optionalTime(conversation.PartnerAvatarAt),
			LastMessageID:   conversation.LastMessageID,
			LastSenderID:    conversation.LastSenderID,
			LastBody:        conversation.LastBody,
			LastAttachment:  conversation.LastAttachment,
			LastCreatedAt:   conversation.LastCreatedAt.UTC().Format(time.RFC3339),
			Unread:          conversation.Unread,
		})
	}
	return items
}

func userViews(participants []domainchat.Participant) []UserView {
	items := make([]UserView, 0, len(participants))
	for _, participant := range participants {
		items = append(items, UserView{
			ID:              participant.ID,
			Username:        participant.Username,
			Online:          participant.Online,
			AvatarUpdatedAt: optionalTime(participant.AvatarAt),
		})
	}
	return items
}

func readAtView(value *time.Time) string {
	if value == nil || value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

func optionalTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339Nano)
}
