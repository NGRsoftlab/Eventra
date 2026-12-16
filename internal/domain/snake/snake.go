package snake

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"time"

	"epsgen/internal/domain"
)

const (
	Columns         = 70
	Rows            = 40
	InitialLength   = 4
	PointsPerFood   = 10
	MaxScore        = (Columns*Rows - InitialLength) * PointsPerFood
	LeaderboardSize = 10
	MaxRequestBytes = 1 << 20
	MaxTicks        = 250000
	MaxMoves        = 20000
	SessionTTL      = 12 * time.Hour
)

type Direction string

const (
	Up    Direction = "up"
	Down  Direction = "down"
	Left  Direction = "left"
	Right Direction = "right"
)

type Move struct {
	Tick      int
	Direction Direction
}

type Session struct {
	ID          string
	UserID      int64
	Seed        uint32
	CreatedAt   time.Time
	CompletedAt *time.Time
}

type Leader struct {
	UserID    int64
	Username  string
	Score     int
	Rank      int
	UpdatedAt time.Time
}

type Board struct {
	UserID    int64
	BestScore int
	Rank      int
	Leaders   []Leader
}

var (
	ErrInvalidReplay = domain.Invalid("invalid game replay")
	ErrSessionDone   = domain.New(domain.KindConflict, "snake_session_finished",
		"game session is already finished or expired")
	ErrNoAccount = domain.New(domain.KindUnavailable, "profile_unavailable",
		"scores require an authenticated account")
)

func NewSession(userID int64, now time.Time) (Session, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return Session{}, err
	}
	var seed [4]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return Session{}, err
	}
	return Session{
		ID:        hex.EncodeToString(id[:]),
		UserID:    userID,
		Seed:      binary.BigEndian.Uint32(seed[:]),
		CreatedAt: now.UTC(),
	}, nil
}

func Replay(seed uint32, ticks int, moves []Move) (int, error) {
	if ticks < 0 || ticks > MaxTicks || len(moves) > MaxMoves {
		return 0, ErrInvalidReplay
	}
	game := newGame(seed)
	moveIndex := 0
	for tick := 0; tick < ticks; tick++ {
		if moveIndex < len(moves) && moves[moveIndex].Tick == tick {
			if !game.turn(moves[moveIndex].Direction) {
				return 0, ErrInvalidReplay
			}
			moveIndex++
		}
		if moveIndex < len(moves) && moves[moveIndex].Tick <= tick {
			return 0, ErrInvalidReplay
		}
		if !game.step() {
			if tick != ticks-1 {
				return 0, ErrInvalidReplay
			}
			break
		}
	}
	if moveIndex != len(moves) {
		return 0, ErrInvalidReplay
	}
	return game.score, nil
}

type point struct {
	x int
	y int
}

type game struct {
	snake     []point
	occupied  map[point]struct{}
	direction Direction
	food      point
	random    uint32
	score     int
}

func newGame(seed uint32) *game {
	g := &game{direction: Right, random: seed, occupied: map[point]struct{}{}}
	center := point{x: Columns / 2, y: Rows / 2}
	for index := 0; index < InitialLength; index++ {
		segment := point{x: center.x - index, y: center.y}
		g.snake = append(g.snake, segment)
		g.occupied[segment] = struct{}{}
	}
	g.placeFood()
	return g
}

func (g *game) turn(direction Direction) bool {
	if !direction.valid() || opposite(g.direction, direction) {
		return false
	}
	g.direction = direction
	return true
}

func (g *game) step() bool {
	head := g.snake[0]
	next := head
	switch g.direction {
	case Up:
		next.y--
	case Down:
		next.y++
	case Left:
		next.x--
	case Right:
		next.x++
	}
	if next.x < 0 || next.x >= Columns || next.y < 0 || next.y >= Rows {
		return false
	}
	if _, collision := g.occupied[next]; collision {
		return false
	}
	g.snake = append([]point{next}, g.snake...)
	g.occupied[next] = struct{}{}
	if next == g.food {
		g.score += PointsPerFood
		g.placeFood()
	} else {
		tail := g.snake[len(g.snake)-1]
		g.snake = g.snake[:len(g.snake)-1]
		delete(g.occupied, tail)
	}
	return true
}

func (g *game) placeFood() {
	free := make([]point, 0, Columns*Rows-len(g.snake))
	for y := 0; y < Rows; y++ {
		for x := 0; x < Columns; x++ {
			candidate := point{x: x, y: y}
			if _, taken := g.occupied[candidate]; !taken {
				free = append(free, candidate)
			}
		}
	}
	if len(free) == 0 {
		return
	}
	g.random = 1664525*g.random + 1013904223
	g.food = free[int(g.random%uint32(len(free)))]
}

func (d Direction) valid() bool {
	return d == Up || d == Down || d == Left || d == Right
}

func opposite(current Direction, next Direction) bool {
	return current == Up && next == Down ||
		current == Down && next == Up ||
		current == Left && next == Right ||
		current == Right && next == Left
}
