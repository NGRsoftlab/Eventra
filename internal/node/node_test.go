package node

import (
	"testing"
	"time"
)

func TestRetryDelayStaysWithinBackoff(t *testing.T) {
	for _, backoff := range []time.Duration{time.Millisecond, minBackoff, maxBackoff} {
		for attempt := 0; attempt < 100; attempt++ {
			delay := retryDelay(backoff)
			if delay < backoff/2 || delay > backoff {
				t.Fatalf("retryDelay(%s) = %s, want [%s, %s]", backoff, delay, backoff/2, backoff)
			}
		}
	}
	if delay := retryDelay(0); delay != 0 {
		t.Fatalf("retryDelay(0) = %s", delay)
	}
}
