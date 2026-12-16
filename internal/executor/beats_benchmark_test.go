package executor

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"epsgen/internal/config"
)

type loopbackBeatsReceiver struct {
	listener net.Listener

	acceptWG sync.WaitGroup
	connWG   sync.WaitGroup
	mu       sync.Mutex
	conns    map[net.Conn]struct{}

	connections atomic.Int64
	received    atomic.Uint64
}

func newLoopbackBeatsReceiver(b *testing.B) *loopbackBeatsReceiver {
	b.Helper()
	certificate := loopbackBeatsCertificate(b)
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{certificate}})
	if err != nil {
		b.Fatalf("tls.Listen() error = %v", err)
	}
	receiver := &loopbackBeatsReceiver{
		listener: listener,
		conns:    make(map[net.Conn]struct{}),
	}
	receiver.acceptWG.Add(1)
	go receiver.accept()
	return receiver
}

func (r *loopbackBeatsReceiver) accept() {
	defer r.acceptWG.Done()
	for {
		conn, err := r.listener.Accept()
		if err != nil {
			return
		}
		r.mu.Lock()
		r.conns[conn] = struct{}{}
		r.mu.Unlock()
		r.connections.Add(1)
		r.connWG.Add(1)
		go r.receive(conn)
	}
}

func (r *loopbackBeatsReceiver) receive(conn net.Conn) {
	defer r.connWG.Done()
	defer func() {
		r.mu.Lock()
		delete(r.conns, conn)
		r.mu.Unlock()
		_ = conn.Close()
	}()
	var window uint32
	var inWindow uint32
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
			sequence := binary.BigEndian.Uint32(frame[:4])
			length := binary.BigEndian.Uint32(frame[4:])
			if _, err := io.CopyN(io.Discard, conn, int64(length)); err != nil {
				return
			}
			r.received.Add(1)
			inWindow++
			if window > 0 && inWindow >= window {
				ack := []byte{'2', 'A', 0, 0, 0, 0}
				binary.BigEndian.PutUint32(ack[2:], sequence)
				if _, err := conn.Write(ack); err != nil {
					return
				}
				inWindow = 0
			}
		default:
			return
		}
	}
}

func (r *loopbackBeatsReceiver) close() {
	_ = r.listener.Close()
	r.acceptWG.Wait()
	r.mu.Lock()
	for conn := range r.conns {
		_ = conn.Close()
	}
	r.mu.Unlock()
	r.connWG.Wait()
}

func loopbackBeatsCertificate(b testing.TB) tls.Certificate {
	b.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		b.Fatalf("GenerateKey() error = %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		b.Fatalf("CreateCertificate() error = %v", err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func BenchmarkSenderPoolBeatsLoopback(b *testing.B) {
	for _, payloadSize := range []int{256, 1024, 4096, 16384, 65536} {
		payload := loopbackBeatsPayload(payloadSize)
		b.Run(fmt.Sprintf("payload-%d", payloadSize), func(b *testing.B) {
			for _, laneCount := range []int{1, 8, 16, 32, 64} {
				b.Run(fmt.Sprintf("lanes-%d", laneCount), func(b *testing.B) {
					benchmarkSenderPoolBeatsLoopback(b, laneCount, payload)
				})
			}
		})
	}
}

func benchmarkSenderPoolBeatsLoopback(b *testing.B, laneCount int, payload string) {
	receiver := newLoopbackBeatsReceiver(b)
	defer receiver.close()
	host, portText, err := net.SplitHostPort(receiver.listener.Addr().String())
	if err != nil {
		b.Fatalf("SplitHostPort() error = %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		b.Fatalf("Atoi() error = %v", err)
	}

	source := runnerTestSource("benchmark", "beats", "tcp", laneCount*1000, 0)
	source.Receiver.Host = host
	source.Receiver.Port = port
	base := config.TargetConfig{Protocol: "beats", Transport: "tcp"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var sent atomic.Uint64
	errCh := make(chan error, 1)
	pool := NewSenderPool(ctx, base, time.Second, RunnerHooks{
		Sent: func(count uint64) {
			sent.Add(count)
		},
		Error: func(err error, _ SourceConfig, _ int) {
			select {
			case errCh <- err:
			default:
			}
		},
	}, source)
	defer pool.Close()
	target, err := EffectiveTarget(base, source)
	if err != nil {
		b.Fatalf("EffectiveTarget() error = %v", err)
	}
	lanes := pool.lanesFor(target, source)
	lanes.mu.Lock()
	lanes.min = laneCount
	lanes.mu.Unlock()
	for {
		lanes.mu.Lock()
		count := lanes.count
		lanes.mu.Unlock()
		if count >= laneCount {
			break
		}
		pool.startLane(lanes)
	}

	b.SetBytes(int64(len(payload)))
	b.ResetTimer()
	for index := 0; index < b.N; index++ {
		task := newSendBatch(&source, target.SourcePort, []byte(payload))
		if err := enqueueLoopbackBeatsTask(ctx, pool, lanes, task, errCh); err != nil {
			task.release()
			b.Fatal(err)
		}
	}
	if err := waitLoopbackBeats(ctx, uint64(b.N), &sent, receiver, errCh); err != nil {
		b.Fatal(err)
	}
	b.StopTimer()
	elapsed := b.Elapsed().Seconds()
	if elapsed > 0 {
		b.ReportMetric(float64(b.N)/elapsed, "events/s")
		b.ReportMetric(float64(b.N*len(payload)*8)/elapsed/1e9, "payload-Gbit/s")
	}
	b.ReportMetric(float64(receiver.connections.Load()), "connections")
}

func enqueueLoopbackBeatsTask(ctx context.Context, pool *SenderPool, lanes *targetLanes, task *sendBatch, errCh <-chan error) error {
	for {
		err := pool.enqueueTo(lanes, task)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrQueueFull) {
			return err
		}
		select {
		case err := <-errCh:
			return err
		case <-ctx.Done():
			return ctx.Err()
		default:
			runtime.Gosched()
		}
	}
}

func waitLoopbackBeats(ctx context.Context, target uint64, sent *atomic.Uint64, receiver *loopbackBeatsReceiver, errCh <-chan error) error {
	ticker := time.NewTicker(100 * time.Microsecond)
	defer ticker.Stop()
	for sent.Load() < target || receiver.received.Load() < target {
		select {
		case err := <-errCh:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return nil
}

func loopbackBeatsPayload(size int) string {
	const prefix = `{"message":"`
	const suffix = `"}`
	if size < len(prefix)+len(suffix) {
		size = len(prefix) + len(suffix)
	}
	return prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
}
