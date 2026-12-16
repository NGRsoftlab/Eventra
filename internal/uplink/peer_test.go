package uplink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func connect(t *testing.T, register func(server *Peer)) *Peer {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		peer := NewPeer(conn)
		register(peer)
		_ = peer.Run(context.Background())
	}))
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	client := NewPeer(conn)
	go func() { _ = client.Run(context.Background()) }()
	t.Cleanup(func() { client.Close("test done") })
	return client
}

func echo(_ context.Context, payload json.RawMessage) (any, error) {
	var value string
	if err := Decode(payload, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func callTimeout(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestCallReturnsReply(t *testing.T) {
	client := connect(t, func(server *Peer) { server.Handle("echo", echo) })
	var got string
	if err := client.Call(callTimeout(t), "echo", "hello", &got); err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if got != "hello" {
		t.Fatalf("reply = %q, want hello", got)
	}
}

func TestCallCarriesRemoteError(t *testing.T) {
	client := connect(t, func(server *Peer) {
		server.Handle("fail", func(context.Context, json.RawMessage) (any, error) {
			return nil, &Error{Code: "lease_stale", Message: "nonce is stale"}
		})
	})
	err := client.Call(callTimeout(t), "fail", nil, nil)
	var remote *Error
	if !errors.As(err, &remote) || remote.Code != "lease_stale" || remote.Message != "nonce is stale" {
		t.Fatalf("Call() error = %v, want the remote lease_stale error", err)
	}
}

func TestUnknownFrameIsUnsupported(t *testing.T) {
	client := connect(t, func(*Peer) {})
	err := client.Call(callTimeout(t), "nope", nil, nil)
	var remote *Error
	if !errors.As(err, &remote) || remote.Code != CodeUnsupported {
		t.Fatalf("Call() error = %v, want %s", err, CodeUnsupported)
	}
}

func TestLargeMessageTravelsAsStream(t *testing.T) {
	client := connect(t, func(server *Peer) { server.Handle("echo", echo) })
	payload := strings.Repeat("x", 3*MaxFrameBytes)
	var got string
	if err := client.Call(callTimeout(t), "echo", payload, &got); err != nil {
		t.Fatalf("Call() error = %v", err)
	}
	if got != payload {
		t.Fatalf("reply has %d bytes, want %d", len(got), len(payload))
	}
}

func TestControlFramesOvertakeBulkData(t *testing.T) {
	var (
		order []string
		mu    sync.Mutex
	)
	record := func(name string) HandlerFunc {
		return func(context.Context, json.RawMessage) (any, error) {
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			return nil, nil
		}
	}
	client := connect(t, func(server *Peer) {
		server.HandleConcurrent("bulk", record("bulk"))
		server.HandleConcurrent("lease", record("lease"))
	})
	ctx := callTimeout(t)
	bulkDone := make(chan error, 1)
	go func() { bulkDone <- client.Call(ctx, "bulk", strings.Repeat("y", 64<<20), nil) }()
	deadline := time.Now().Add(5 * time.Second)
	for client.nextStream.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("bulk message never started streaming")
		}
		time.Sleep(time.Millisecond)
	}
	if err := client.Call(ctx, "lease", nil, nil); err != nil {
		t.Fatalf("lease Call() error = %v", err)
	}
	if err := <-bulkDone; err != nil {
		t.Fatalf("bulk Call() error = %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || order[0] != "lease" {
		t.Fatalf("handled %v, the lease must not wait behind 64 MiB of data", order)
	}
}

func TestCloseFailsPendingCalls(t *testing.T) {
	var entered atomic.Bool
	client := connect(t, func(server *Peer) {
		server.HandleConcurrent("hang", func(ctx context.Context, _ json.RawMessage) (any, error) {
			entered.Store(true)
			<-ctx.Done()
			return nil, ctx.Err()
		})
	})
	done := make(chan error, 1)
	go func() { done <- client.Call(context.Background(), "hang", nil, nil) }()
	deadline := time.Now().Add(5 * time.Second)
	for !entered.Load() {
		if time.Now().After(deadline) {
			t.Fatal("the remote handler never started")
		}
		time.Sleep(time.Millisecond)
	}
	client.Close("console shuts down")
	select {
	case err := <-done:
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("Call() error = %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending call was not released by Close")
	}
}

func TestNotifyKeepsOrderWithRequests(t *testing.T) {
	var (
		seen []string
		mu   sync.Mutex
	)
	client := connect(t, func(server *Peer) {
		for _, name := range []string{"start", "lease"} {
			server.Handle(name, func(_ context.Context, payload json.RawMessage) (any, error) {
				var value string
				_ = Decode(payload, &value)
				mu.Lock()
				seen = append(seen, value)
				mu.Unlock()
				return nil, nil
			})
		}
	})
	ctx := callTimeout(t)
	var calls []*Call
	for i := 0; i < 50; i++ {
		typ := "start"
		if i%2 == 1 {
			typ = "lease"
		}
		call, err := client.Request(ctx, typ, string(rune('a'+i%26))+typ)
		if err != nil {
			t.Fatalf("Request() error = %v", err)
		}
		calls = append(calls, call)
	}
	for _, call := range calls {
		if err := call.Wait(ctx, nil); err != nil {
			t.Fatalf("Wait() error = %v", err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for i, value := range seen {
		want := string(rune('a'+i%26)) + map[bool]string{false: "start", true: "lease"}[i%2 == 1]
		if value != want {
			t.Fatalf("frame %d handled as %q, want %q: ordered handlers must see frames in send order", i, value, want)
		}
	}
}

func TestCriticalFramesOvertakeStreamingNotifications(t *testing.T) {
	peer := &Peer{
		ctx:      context.Background(),
		critical: make(chan outFrame, 1),
		stream:   make(chan outFrame, 1),
		data:     make(chan outFrame),
	}
	peer.stream <- outFrame{data: []byte("log")}
	peer.critical <- outFrame{data: []byte("lease")}
	frame, ok := peer.nextFrame()
	if !ok || string(frame.data) != "lease" {
		t.Fatalf("nextFrame() = %q, %t; want the critical lease frame", frame.data, ok)
	}
	frame, ok = peer.nextFrame()
	if !ok || string(frame.data) != "log" {
		t.Fatalf("nextFrame() = %q, %t; want the queued log after the lease", frame.data, ok)
	}
}

func TestInboundOverflowDoesNotBlockReplies(t *testing.T) {
	peer := &Peer{
		ctx:     context.Background(),
		inbound: make(chan Envelope, inboundQueue),
		pending: map[uint64]chan Envelope{},
	}
	for index := 0; index < inboundQueue; index++ {
		if err := peer.route(Envelope{Type: "event"}); err != nil {
			t.Fatalf("route(%d) error = %v", index, err)
		}
	}
	if err := peer.route(Envelope{Type: "overflow"}); err == nil {
		t.Fatal("route() error = nil, want an explicit overload failure")
	}
	reply := make(chan Envelope, 1)
	peer.pending[1] = reply
	if err := peer.route(Envelope{Re: 1}); err != nil {
		t.Fatalf("route(reply) error = %v", err)
	}
	if envelope := <-reply; envelope.Re != 1 {
		t.Fatalf("reply = %+v, want Re=1", envelope)
	}
}

func TestAssemblyBudgetAndAbort(t *testing.T) {
	peer := &Peer{assembling: map[uint32]*bytes.Buffer{}}
	peer.assemblyBytes = maxAssemblyBytes - 1
	frame := append(chunkHeader(1, flagEnvelope), 0, 0)
	if err := peer.chunk(frame); err == nil {
		t.Fatal("chunk() error = nil, want the aggregate assembly limit")
	}

	buffer := bytes.NewBufferString("partial")
	peer = &Peer{assembling: map[uint32]*bytes.Buffer{7: buffer}, assemblyBytes: buffer.Len()}
	if err := peer.chunk(chunkHeader(7, flagAbort|flagEnd)); err != nil {
		t.Fatalf("abort chunk() error = %v", err)
	}
	if peer.assemblyBytes != 0 || len(peer.assembling) != 0 {
		t.Fatalf("abort left %d bytes in %d streams", peer.assemblyBytes, len(peer.assembling))
	}
}

func TestHandlerPanicReturnsErrorAndKeepsPeerAlive(t *testing.T) {
	client := connect(t, func(server *Peer) {
		server.Handle("panic", func(context.Context, json.RawMessage) (any, error) { panic("boom") })
		server.Handle("echo", echo)
	})
	err := client.Call(callTimeout(t), "panic", nil, nil)
	var remote *Error
	if !errors.As(err, &remote) || remote.Code != CodeInternal {
		t.Fatalf("panic Call() error = %v, want %s", err, CodeInternal)
	}
	var got string
	if err := client.Call(callTimeout(t), "echo", "alive", &got); err != nil || got != "alive" {
		t.Fatalf("echo after panic = %q, %v", got, err)
	}
}

func TestConcurrentLargeMessages(t *testing.T) {
	client := connect(t, func(server *Peer) { server.HandleConcurrent("echo", echo) })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	payload := strings.Repeat("x", InlineBytes+ChunkBytes)
	const calls = 20
	errs := make(chan error, calls)
	for index := 0; index < calls; index++ {
		go func() { errs <- client.Call(ctx, "echo", payload, nil) }()
	}
	for index := 0; index < calls; index++ {
		if err := <-errs; err != nil {
			t.Fatalf("concurrent Call() error = %v", err)
		}
	}
}

func TestParseIdentity(t *testing.T) {
	cases := []struct {
		name   string
		role   string
		hostID int64
		ok     bool
	}{
		{"epsgen-generator", RoleGenerator, 0, true},
		{"epsgen-generator-7", RoleGenerator, 7, true},
		{"epsgen-script-runner", RoleScriptRunner, 0, true},
		{"epsgen-script-runner-12", RoleScriptRunner, 12, true},
		{"epsgen-generator-0", "", 0, false},
		{"epsgen-generator-x", "", 0, false},
		{"epsgen-platform", "", 0, false},
	}
	for _, tc := range cases {
		role, hostID, ok := ParseIdentity(tc.name)
		if role != tc.role || hostID != tc.hostID || ok != tc.ok {
			t.Errorf("ParseIdentity(%q) = %q, %d, %t; want %q, %d, %t", tc.name, role, hostID, ok, tc.role, tc.hostID, tc.ok)
		}
		if tc.ok && Identity(role, hostID) != tc.name {
			t.Errorf("Identity(%q, %d) = %q, want %q", role, hostID, Identity(role, hostID), tc.name)
		}
	}
}
