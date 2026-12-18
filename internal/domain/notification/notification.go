package notification

import "time"

const (
	TypeUpdateAvailable = "update_available"
	DefaultLimit        = 50
	MaxLimit            = 200
)

type Notification struct {
	ID          int64          `json:"id"`
	RecipientID int64          `json:"-"`
	Type        string         `json:"type"`
	Title       string         `json:"title"`
	Message     string         `json:"message"`
	Data        map[string]any `json:"data,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
	ReadAt      *time.Time     `json:"read_at,omitempty"`
}

type List struct {
	Items  []Notification `json:"items"`
	Unread int            `json:"unread"`
}
