package snake

import (
	"time"

	domainsnake "epsgen/internal/domain/snake"
)

type LeaderView struct {
	UserID    int64     `json:"user_id"`
	Username  string    `json:"username"`
	Score     int       `json:"score"`
	Rank      int       `json:"rank"`
	UpdatedAt time.Time `json:"updated_at"`
}

type BoardResponse struct {
	UserID    int64        `json:"user_id"`
	BestScore int          `json:"best_score"`
	Rank      int          `json:"rank"`
	Items     []LeaderView `json:"items"`
}

type SessionResponse struct {
	SessionID string `json:"session_id"`
	Seed      uint32 `json:"seed"`
}

type MoveRequest struct {
	Tick      int                   `json:"tick"`
	Direction domainsnake.Direction `json:"direction"`
}

type SubmitRequest struct {
	SessionID string        `json:"session_id"`
	Ticks     int           `json:"ticks"`
	Moves     []MoveRequest `json:"moves"`
}

func boardResponse(board domainsnake.Board) BoardResponse {
	items := make([]LeaderView, 0, len(board.Leaders))
	for _, leader := range board.Leaders {
		items = append(items, LeaderView{
			UserID:    leader.UserID,
			Username:  leader.Username,
			Score:     leader.Score,
			Rank:      leader.Rank,
			UpdatedAt: leader.UpdatedAt,
		})
	}
	return BoardResponse{UserID: board.UserID, BestScore: board.BestScore, Rank: board.Rank, Items: items}
}
