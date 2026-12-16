package apitoken

import (
	"time"

	"epsgen/internal/domain/apitoken"
)

type TokenView struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	Hint       string     `json:"hint"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

type ListResponse struct {
	Items []TokenView `json:"items"`
	Count int         `json:"count"`
	Limit int         `json:"limit"`
}

type CreateRequest struct {
	Name          string `json:"name"`
	ExpiresInDays int    `json:"expires_in_days"`
}

type CreateResponse struct {
	Item  TokenView `json:"item"`
	Token string    `json:"token"`
}

func tokenView(item apitoken.Token) TokenView {
	return TokenView{
		ID:         item.ID,
		Name:       item.Name,
		Hint:       item.Hint,
		ExpiresAt:  item.ExpiresAt,
		LastUsedAt: item.LastUsedAt,
		CreatedAt:  item.CreatedAt,
	}
}
