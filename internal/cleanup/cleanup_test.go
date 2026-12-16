package cleanup

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestStartPrunesImmediatelyAndRepeats(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := make(chan time.Duration, 4)
	Start(ctx, func() Policy {
		return Policy{TTL: time.Hour, Interval: 5 * time.Millisecond}
	}, func(_ context.Context, ttl time.Duration) {
		select {
		case calls <- ttl:
		default:
		}
	})

	for i := 0; i < 2; i++ {
		select {
		case ttl := <-calls:
			if ttl != time.Hour {
				t.Fatalf("unexpected ttl: %s", ttl)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("prune was not called")
		}
	}
}

func TestStartSkipsInvalidPolicy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	calls := 0
	Start(ctx, func() Policy {
		return Policy{}
	}, func(context.Context, time.Duration) {
		mu.Lock()
		calls++
		mu.Unlock()
	})

	time.Sleep(20 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls != 0 {
		t.Fatalf("prune ran %d time(s) for a disabled policy", calls)
	}
}

func TestStartRereadsPolicyOnEveryRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var mu sync.Mutex
	policy := Policy{TTL: time.Hour, Interval: 5 * time.Millisecond}

	calls := make(chan time.Duration, 8)
	Start(ctx, func() Policy {
		mu.Lock()
		defer mu.Unlock()
		return policy
	}, func(_ context.Context, ttl time.Duration) {
		select {
		case calls <- ttl:
		default:
		}
	})

	select {
	case <-calls:
	case <-time.After(2 * time.Second):
		t.Fatal("prune was not called")
	}

	mu.Lock()
	policy.TTL = 48 * time.Hour
	mu.Unlock()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case ttl := <-calls:
			if ttl == 48*time.Hour {
				return
			}
		case <-deadline:
			t.Fatal("prune kept using the previous ttl")
		}
	}
}
