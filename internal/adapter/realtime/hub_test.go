package realtime

import (
	"reflect"
	"testing"
)

func TestHubPresence(t *testing.T) {
	hub := NewHub()

	if got := hub.OnlineIDs(); len(got) != 0 {
		t.Fatalf("expected no online ids, got %v", got)
	}
	if hub.IsOnline(1) {
		t.Fatalf("user 1 should be offline")
	}

	id1, _, online1 := hub.Subscribe(1)
	id1b, _, online1b := hub.Subscribe(1)
	id2, _, _ := hub.Subscribe(2)

	if !online1 {
		t.Fatalf("first session for user 1 should report becameOnline")
	}
	if online1b {
		t.Fatalf("second session for user 1 should not report becameOnline")
	}

	if !hub.IsOnline(1) || !hub.IsOnline(2) {
		t.Fatalf("users 1 and 2 should be online")
	}
	if got := hub.OnlineIDs(); !reflect.DeepEqual(got, []int64{1, 2}) {
		t.Fatalf("expected online ids [1 2], got %v", got)
	}

	if off := hub.Unsubscribe(1, id1); off {
		t.Fatalf("user 1 should stay online while one session remains")
	}
	if !hub.IsOnline(1) {
		t.Fatalf("user 1 should stay online while one session remains")
	}

	if off := hub.Unsubscribe(1, id1b); !off {
		t.Fatalf("closing user 1's last session should report becameOffline")
	}
	if hub.IsOnline(1) {
		t.Fatalf("user 1 should be offline after the last session closes")
	}
	if got := hub.OnlineIDs(); !reflect.DeepEqual(got, []int64{2}) {
		t.Fatalf("expected online ids [2], got %v", got)
	}

	hub.Unsubscribe(2, id2)
	if got := hub.OnlineIDs(); len(got) != 0 {
		t.Fatalf("expected no online ids after all unsubscribe, got %v", got)
	}
}

func TestHubSendCountsDeliveries(t *testing.T) {
	hub := NewHub()
	_, ch, _ := hub.Subscribe(7)

	if delivered := hub.Send(7, []byte("hi")); delivered != 1 {
		t.Fatalf("expected 1 delivery, got %d", delivered)
	}
	select {
	case msg := <-ch:
		if string(msg) != "hi" {
			t.Fatalf("unexpected payload %q", msg)
		}
	default:
		t.Fatalf("expected payload on channel")
	}

	if delivered := hub.Send(99, []byte("nobody")); delivered != 0 {
		t.Fatalf("expected 0 deliveries to offline user, got %d", delivered)
	}
}

func TestHubSendAllExceptSkipsSender(t *testing.T) {
	hub := NewHub()
	_, sender, _ := hub.Subscribe(1)
	_, first, _ := hub.Subscribe(2)
	_, second, _ := hub.Subscribe(2)
	_, third, _ := hub.Subscribe(3)

	users, sessions := hub.SendAllExcept(1, []byte("restart"))
	if users != 2 || sessions != 3 {
		t.Fatalf("expected 2 users and 3 sessions, got %d and %d", users, sessions)
	}
	for _, ch := range []<-chan []byte{first, second, third} {
		select {
		case msg := <-ch:
			if string(msg) != "restart" {
				t.Fatalf("unexpected payload %q", msg)
			}
		default:
			t.Fatalf("expected payload on channel")
		}
	}
	select {
	case msg := <-sender:
		t.Fatalf("sender should not receive its own broadcast, got %q", msg)
	default:
	}
}
