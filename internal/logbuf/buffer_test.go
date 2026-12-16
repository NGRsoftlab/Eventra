package logbuf

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestTailWithinCapacity(t *testing.T) {
	buf := New(64)
	buf.WriteLine("hello")
	buf.WriteBytes([]byte("world"))
	got := buf.Tail(0)
	want := "hello\nworld\n"
	if got != want {
		t.Fatalf("tail = %q, want %q", got, want)
	}
}

func TestTailEvictsOldData(t *testing.T) {
	buf := New(10)
	buf.WriteLine("aaaa")
	buf.WriteLine("bbbb")
	buf.WriteLine("cccc")
	got := buf.Tail(0)
	if len(got) > 10 {
		t.Fatalf("tail length = %d, want ≤ 10", len(got))
	}
	if !strings.HasSuffix(got, "cccc\n") {
		t.Fatalf("tail = %q, want suffix \"cccc\\n\"", got)
	}
	if strings.Contains(got, "aaaa") {
		t.Fatalf("oldest line should have been evicted: %q", got)
	}
}

func TestTailStaysBoundedAcrossManyWrites(t *testing.T) {
	buf := New(32)
	for i := 0; i < 1000; i++ {
		buf.WriteLine("0123456789")
	}
	if got := len(buf.Tail(0)); got > 32 {
		t.Fatalf("tail length = %d, want ≤ 32", got)
	}
}

func TestSubscribeReceivesLiveLines(t *testing.T) {
	buf := New(1024)
	lines, cancel := buf.Subscribe(8)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(1)
	received := make([]string, 0, 3)
	go func() {
		defer wg.Done()
		timeout := time.After(time.Second)
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					return
				}
				received = append(received, line)
				if len(received) == 3 {
					return
				}
			case <-timeout:
				t.Errorf("timed out waiting for lines, got %d", len(received))
				return
			}
		}
	}()

	buf.WriteLine("line-1")
	buf.WriteLine("line-2")
	buf.WriteLine("line-3")
	wg.Wait()

	if got := strings.Join(received, ","); got != "line-1,line-2,line-3" {
		t.Fatalf("received = %q", got)
	}
}

func TestSubscribeDoesNotBlockOnSlowConsumer(t *testing.T) {
	buf := New(1024)
	_, cancel := buf.Subscribe(1)
	defer cancel()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			buf.WriteLine("spam")
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("WriteLine blocked on slow subscriber")
	}
}

func TestCloseSubscribersUnblocks(t *testing.T) {
	buf := New(1024)
	lines, _ := buf.Subscribe(0)
	buf.CloseSubscribers()
	if _, ok := <-lines; ok {
		t.Fatal("expected channel to be closed")
	}
}

func TestCancelAfterCloseSubscribersIsSafe(t *testing.T) {
	buf := New(1024)
	_, cancel := buf.Subscribe(4)
	buf.CloseSubscribers()
	cancel()
	cancel()
}
