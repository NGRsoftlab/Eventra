package snake

import (
	"errors"
	"testing"
	"time"
)

func TestReplayValidatesMovesAndCollision(t *testing.T) {
	if _, err := Replay(1, 1, []Move{{Tick: 0, Direction: Left}}); !errors.Is(err, ErrInvalidReplay) {
		t.Fatalf("reverse = %v", err)
	}
	if _, err := Replay(1, 2, []Move{{Tick: 1, Direction: Up}, {Tick: 0, Direction: Up}}); !errors.Is(err, ErrInvalidReplay) {
		t.Fatalf("unordered = %v", err)
	}
	if _, err := Replay(1, 1, []Move{{Tick: 1, Direction: Up}}); !errors.Is(err, ErrInvalidReplay) {
		t.Fatalf("move outside replay = %v", err)
	}
	if _, err := Replay(1, MaxTicks+1, nil); !errors.Is(err, ErrInvalidReplay) {
		t.Fatalf("too long = %v", err)
	}
	if _, err := Replay(1, 35, nil); err != nil {
		t.Fatalf("wall collision = %v", err)
	}
	if _, err := Replay(1, 36, nil); !errors.Is(err, ErrInvalidReplay) {
		t.Fatalf("moves after collision = %v", err)
	}
	score, err := Replay(1, 3, []Move{{Tick: 0, Direction: Up}, {Tick: 1, Direction: Left}})
	if err != nil || score != 0 {
		t.Fatalf("valid replay = %d, %v", score, err)
	}
}

func TestReplayCalculatesFoodScore(t *testing.T) {
	var seed uint32
	var ticks int
	for candidate := uint32(0); candidate < 1000; candidate++ {
		game := newGame(candidate)
		if game.food.y == Rows/2 && game.food.x > Columns/2 {
			seed = candidate
			ticks = game.food.x - Columns/2
			break
		}
	}
	if ticks == 0 {
		t.Fatal("no suitable seed")
	}
	score, err := Replay(seed, ticks, nil)
	if err != nil || score != PointsPerFood {
		t.Fatalf("food replay = %d, %v", score, err)
	}
}

func TestNewSession(t *testing.T) {
	now := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	first, err := NewSession(7, now)
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	second, err := NewSession(7, now)
	if err != nil {
		t.Fatalf("new second session: %v", err)
	}
	if len(first.ID) != 32 || first.ID == second.ID || first.UserID != 7 || !first.CreatedAt.Equal(now) {
		t.Fatalf("sessions = %+v %+v", first, second)
	}
}
