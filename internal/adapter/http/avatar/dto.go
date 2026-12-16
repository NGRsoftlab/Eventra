package avatar

import (
	"encoding/base64"
	"time"

	domainavatar "epsgen/internal/domain/avatar"
)

type AvatarResponse struct {
	UserID    int64  `json:"user_id"`
	Image     string `json:"image"`
	UpdatedAt string `json:"avatar_updated_at"`
}

type DeletedResponse struct {
	Deleted bool `json:"deleted"`
}

func avatarResponse(item domainavatar.Avatar) AvatarResponse {
	return AvatarResponse{
		UserID:    item.UserID,
		Image:     dataURL(item),
		UpdatedAt: item.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func dataURL(item domainavatar.Avatar) string {
	if item.Empty() {
		return ""
	}
	return "data:" + item.MIME + ";base64," + base64.StdEncoding.EncodeToString(item.Image)
}
