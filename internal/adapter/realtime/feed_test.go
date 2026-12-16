package realtime

import (
	"bytes"
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func receiveFrame(t *testing.T, ch <-chan []byte) []byte {
	t.Helper()
	select {
	case payload, ok := <-ch:
		if !ok {
			t.Fatal("channel closed before a frame arrived")
		}
		return payload
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for a frame")
		return nil
	}
}

func drain(ch <-chan []byte) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func TestFeedFansOutOneBuildToAllSubscribers(t *testing.T) {
	var builds int64
	var mu sync.Mutex
	value := 1
	feed := NewFeed("test", func(context.Context) (any, error) {
		atomic.AddInt64(&builds, 1)
		mu.Lock()
		current := value
		mu.Unlock()
		return map[string]any{"updated_at": time.Now().Format(time.RFC3339Nano), "value": current}, nil
	})
	feed.interval = 15 * time.Millisecond

	first, ch1, _ := feed.Subscribe()
	second, ch2, _ := feed.Subscribe()
	defer feed.Unsubscribe(first)
	defer feed.Unsubscribe(second)

	receiveFrame(t, ch1)
	receiveFrame(t, ch2)
	drain(ch1)
	drain(ch2)

	select {
	case <-ch1:
		t.Fatal("expected dedup to suppress unchanged frames")
	case <-time.After(60 * time.Millisecond):
	}

	mu.Lock()
	value = 2
	mu.Unlock()
	payload1 := receiveFrame(t, ch1)
	payload2 := receiveFrame(t, ch2)
	if !bytes.Equal(payload1, payload2) {
		t.Fatalf("subscribers got different payloads:\n%s\n%s", payload1, payload2)
	}
	if !bytes.Contains(payload1, []byte(`"value":2`)) {
		t.Fatalf("payload missing changed value: %s", payload1)
	}

	feed.Unsubscribe(first)
	feed.Unsubscribe(second)
	time.Sleep(200 * time.Millisecond)
	before := atomic.LoadInt64(&builds)
	time.Sleep(200 * time.Millisecond)
	if after := atomic.LoadInt64(&builds); after != before {
		t.Fatalf("ticker kept building after last unsubscribe: %d -> %d", before, after)
	}
}

func TestFeedKickBuildsWithoutWaitingForTicker(t *testing.T) {
	var value atomic.Int64
	value.Store(1)
	feed := NewFeed("test", func(context.Context) (any, error) {
		return map[string]any{"value": value.Load()}, nil
	})
	feed.interval = time.Hour

	id, ch, _ := feed.Subscribe()
	defer feed.Unsubscribe(id)
	receiveFrame(t, ch)

	value.Store(2)
	feed.Kick()
	if payload := receiveFrame(t, ch); !bytes.Contains(payload, []byte(`"value":2`)) {
		t.Fatalf("payload missing kicked value: %s", payload)
	}
}

func TestOriginPatternsKeepHostsOnly(t *testing.T) {
	patterns := OriginPatterns([]string{"https://console.example.com", " ", "localhost:5173"})
	if len(patterns) != 2 || patterns[0] != "console.example.com" || patterns[1] != "localhost:5173" {
		t.Fatalf("patterns = %+v", patterns)
	}
	if all := OriginPatterns([]string{"*", "https://x"}); len(all) != 1 || all[0] != "*" {
		t.Fatalf("wildcard patterns = %+v", all)
	}
}
