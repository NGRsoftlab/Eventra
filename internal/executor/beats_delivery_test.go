package executor

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/config"
)

type windowedBeatsReceiver struct {
	listener  net.Listener
	wg        sync.WaitGroup
	mu        sync.Mutex
	conns     []net.Conn
	delivered atomic.Int64
	windows   chan uint32
	hold      chan struct{}
}

func newWindowedBeatsReceiver(t *testing.T) *windowedBeatsReceiver {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{loopbackBeatsCertificate(t)}})
	if err != nil {
		t.Fatalf("tls.Listen() error = %v", err)
	}
	receiver := &windowedBeatsReceiver{listener: listener, windows: make(chan uint32, 1024)}
	receiver.wg.Add(1)
	go receiver.accept()
	t.Cleanup(receiver.close)
	return receiver
}

func (r *windowedBeatsReceiver) accept() {
	defer r.wg.Done()
	for {
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns = append(r.conns, conn)
		r.mu.Unlock()
		r.wg.Add(1)
		go r.serve(conn)
	}
}

func (r *windowedBeatsReceiver) serve(conn net.Conn) {
	defer r.wg.Done()
	defer conn.Close()
	var window, inWindow uint32
	header := make([]byte, 2)
	for {
		if _, err := io.ReadFull(conn, header); err != nil {
			return
		}
		switch header[1] {
		case 'W':
			frame := make([]byte, 4)
			if _, err := io.ReadFull(conn, frame); err != nil {
				return
			}
			window = binary.BigEndian.Uint32(frame)
			inWindow = 0
		case 'J':
			frame := make([]byte, 8)
			if _, err := io.ReadFull(conn, frame); err != nil {
				return
			}
			if _, err := io.CopyN(io.Discard, conn, int64(binary.BigEndian.Uint32(frame[4:]))); err != nil {
				return
			}
			inWindow++
			if window == 0 || inWindow < window {
				continue
			}
			r.delivered.Add(int64(window))
			r.windows <- window
			r.mu.Lock()
			hold := r.hold
			r.mu.Unlock()
			if hold != nil {
				<-hold
			}
			ack := []byte{'2', 'A', 0, 0, 0, 0}
			binary.BigEndian.PutUint32(ack[2:], binary.BigEndian.Uint32(frame[:4]))
			if _, err := conn.Write(ack); err != nil {
				return
			}
		default:
			return
		}
	}
}

func (r *windowedBeatsReceiver) close() {
	_ = r.listener.Close()
	r.mu.Lock()
	for _, conn := range r.conns {
		_ = conn.Close()
	}
	r.mu.Unlock()
	r.wg.Wait()
}

func (r *windowedBeatsReceiver) nextWindow(t *testing.T) uint32 {
	t.Helper()
	select {
	case window := <-r.windows:
		return window
	case <-time.After(5 * time.Second):
		t.Fatalf("receiver got no complete window, delivered=%d", r.delivered.Load())
		return 0
	}
}

type beatsDeliveryHarness struct {
	pool   *SenderPool
	lanes  *targetLanes
	source SourceConfig
	port   int
	sent   atomic.Int64
}

func newBeatsDeliveryHarness(t *testing.T, receiver *windowedBeatsReceiver) *beatsDeliveryHarness {
	t.Helper()
	host, portText, err := net.SplitHostPort(receiver.listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort() error = %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("Atoi() error = %v", err)
	}
	h := &beatsDeliveryHarness{source: runnerTestSource("beats", "beats", "tcp", 1, 0)}
	h.source.Receiver.Host = host
	h.source.Receiver.Port = port
	base := config.TargetConfig{Protocol: "beats", Transport: "tcp"}
	h.pool = NewSenderPool(context.Background(), base, time.Second, RunnerHooks{
		Sent: func(count uint64) { h.sent.Add(int64(count)) },
		Error: func(err error, _ SourceConfig, _ int) {
			t.Errorf("send error: %v", err)
		},
	}, h.source)
	target, err := EffectiveTarget(base, h.source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	h.port = target.SourcePort
	h.lanes = h.pool.lanesFor(target, h.source)
	h.lanes.mu.Lock()
	h.lanes.min, h.lanes.max = 1, 1
	started := h.lanes.count
	h.lanes.mu.Unlock()
	if started == 0 {
		h.pool.startLane(h.lanes)
	}
	return h
}

func (h *beatsDeliveryHarness) enqueue(t *testing.T, events int) {
	t.Helper()
	task := newSendBatch(&h.source, h.port, nil)
	for i := 0; i < events; i++ {
		task.appendPayload([]byte(`{"message":"epsgen"}`))
	}
	if err := h.pool.enqueueTo(h.lanes, task); err != nil {
		task.release()
		t.Fatalf("enqueueTo() error = %v", err)
	}
}

func TestLaneDeliversSmallBeatsBatchesWithoutWaitingForFullWindow(t *testing.T) {
	receiver := newWindowedBeatsReceiver(t)
	h := newBeatsDeliveryHarness(t, receiver)

	for _, events := range []int{1, 3, 1} {
		h.enqueue(t, events)
		if window := receiver.nextWindow(t); window != uint32(events) {
			t.Fatalf("window = %d, want %d", window, events)
		}
	}
	h.pool.Close()

	if got := receiver.delivered.Load(); got != 5 {
		t.Fatalf("delivered = %d, want 5", got)
	}
	if got := h.sent.Load(); got != receiver.delivered.Load() {
		t.Fatalf("sent = %d, delivered = %d", got, receiver.delivered.Load())
	}
}

func TestLaneCoalescesQueuedBeatsBatchesWhileWaitingForAck(t *testing.T) {
	receiver := newWindowedBeatsReceiver(t)
	hold := make(chan struct{})
	receiver.hold = hold
	h := newBeatsDeliveryHarness(t, receiver)

	h.enqueue(t, 1)
	if window := receiver.nextWindow(t); window != 1 {
		t.Fatalf("first window = %d, want 1", window)
	}
	for i := 0; i < 10; i++ {
		h.enqueue(t, 2)
	}
	receiver.mu.Lock()
	receiver.hold = nil
	receiver.mu.Unlock()
	close(hold)

	if window := receiver.nextWindow(t); window != 20 {
		t.Fatalf("coalesced window = %d, want 20", window)
	}
	h.pool.Close()
	if got := h.sent.Load(); got != 21 {
		t.Fatalf("sent = %d, want 21", got)
	}
}
