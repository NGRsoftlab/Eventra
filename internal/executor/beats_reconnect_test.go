package executor

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/config"
)

type breakingBeatsReceiver struct {
	listener    net.Listener
	wg          sync.WaitGroup
	mu          sync.Mutex
	conns       []net.Conn
	connections atomic.Int64
	recovered   atomic.Int64
}

func newBreakingBeatsReceiver(t *testing.T) *breakingBeatsReceiver {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{loopbackBeatsCertificate(t)},
		MinVersion:   tls.VersionTLS13,
	})
	if err != nil {
		t.Fatalf("tls.Listen() error = %v", err)
	}
	receiver := &breakingBeatsReceiver{listener: listener}
	receiver.wg.Add(1)
	go receiver.accept()
	t.Cleanup(receiver.close)
	return receiver
}

func (r *breakingBeatsReceiver) accept() {
	defer r.wg.Done()
	for {
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns = append(r.conns, conn)
		r.mu.Unlock()
		broken := r.connections.Add(1) == 1
		r.wg.Add(1)
		go r.serve(conn.(*tls.Conn), broken)
	}
}

func (r *breakingBeatsReceiver) serve(conn *tls.Conn, broken bool) {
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
			if !broken {
				r.recovered.Add(1)
			}
			inWindow++
			if window == 0 || inWindow < window {
				continue
			}
			inWindow = 0
			if broken {
				if err := writeIgnoredRecords(conn.NetConn(), 32); err != nil {
					return
				}
				continue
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

func writeIgnoredRecords(conn net.Conn, count int) error {
	changeCipherSpec := []byte{0x14, 0x03, 0x03, 0x00, 0x01, 0x01}
	for range count {
		if _, err := conn.Write(changeCipherSpec); err != nil {
			return err
		}
	}
	return nil
}

func (r *breakingBeatsReceiver) close() {
	_ = r.listener.Close()
	r.mu.Lock()
	for _, conn := range r.conns {
		_ = conn.Close()
	}
	r.mu.Unlock()
	r.wg.Wait()
}

func TestLaneReplacesBeatsSenderAfterBrokenTLSConnection(t *testing.T) {
	receiver := newBreakingBeatsReceiver(t)
	host, portText, err := net.SplitHostPort(receiver.listener.Addr().String())
	if err != nil {
		t.Fatalf("SplitHostPort() error = %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("Atoi() error = %v", err)
	}

	source := runnerTestSource("beats", "beats", "tcp", 1000, 0)
	source.Receiver.Host = host
	source.Receiver.Port = port
	base := config.TargetConfig{Protocol: "beats", Transport: "tcp"}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var (
		errMu  sync.Mutex
		errMsg []string
	)
	pool := NewSenderPool(ctx, base, time.Second, RunnerHooks{
		Error: func(err error, _ SourceConfig, _ int) {
			errMu.Lock()
			errMsg = append(errMsg, err.Error())
			errMu.Unlock()
		},
	}, source)
	defer pool.Close()

	target, err := EffectiveTarget(base, source)
	if err != nil {
		t.Fatalf("EffectiveTarget() error = %v", err)
	}
	lanes := pool.lanesFor(target, source)
	lanes.mu.Lock()
	lanes.min, lanes.max = 1, 1
	started := lanes.count
	lanes.mu.Unlock()
	if started == 0 {
		pool.startLane(lanes)
	}

	payload := []byte(`{"message":"epsgen"}`)
	for receiver.recovered.Load() == 0 {
		task := newSendBatch(&source, target.SourcePort, payload)
		err := pool.enqueueTo(lanes, task)
		if err == nil {
			continue
		}
		task.release()
		if !errors.Is(err, ErrQueueFull) {
			t.Fatalf("enqueueTo() error = %v", err)
		}
		select {
		case <-ctx.Done():
			t.Fatalf("no events reached a new connection after the first one broke: connections=%d errors=%v",
				receiver.connections.Load(), firstErrors(&errMu, &errMsg))
		case <-time.After(time.Millisecond):
		}
	}

	if got := receiver.connections.Load(); got < 2 {
		t.Fatalf("connections = %d, want the lane to dial a new one", got)
	}
	errMu.Lock()
	defer errMu.Unlock()
	if len(errMsg) == 0 || !strings.Contains(errMsg[0], "tls:") {
		t.Fatalf("first error = %v, want the TLS failure of the broken connection", errMsg)
	}
}

func firstErrors(mu *sync.Mutex, messages *[]string) []string {
	mu.Lock()
	defer mu.Unlock()
	return append([]string(nil), (*messages)[:min(len(*messages), 3)]...)
}
