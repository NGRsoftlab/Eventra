package realtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"epsgen/internal/safego"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	failureLogInterval = time.Minute
	writeTimeout       = 10 * time.Second
	pingTimeout        = 10 * time.Second
	pingInterval       = 30 * time.Second
	readLimit          = 4 << 10
)

type Feed struct {
	name     string
	build    func(context.Context) (any, error)
	interval time.Duration
	kick     chan struct{}

	mu             sync.Mutex
	baseCtx        context.Context
	subs           map[int]chan []byte
	nextID         int
	last           []byte
	lastSig        string
	cancel         context.CancelFunc
	failures       int
	lastFailureLog time.Time
}

func NewFeed(name string, build func(context.Context) (any, error)) *Feed {
	return &Feed{
		name:     name,
		build:    build,
		interval: time.Second,
		kick:     make(chan struct{}, 1),
		subs:     map[int]chan []byte{},
	}
}

func (f *Feed) Kick() {
	select {
	case f.kick <- struct{}{}:
	default:
	}
}

func (f *Feed) Name() string {
	return f.name
}

func (f *Feed) SetBaseContext(ctx context.Context) {
	f.mu.Lock()
	f.baseCtx = ctx
	f.mu.Unlock()
}

func (f *Feed) Subscribe() (int, <-chan []byte, []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.nextID
	f.nextID++
	ch := make(chan []byte, 1)
	f.subs[id] = ch
	if f.cancel == nil {
		base := f.baseCtx
		if base == nil {
			base = context.Background()
		}
		ctx, cancel := context.WithCancel(base)
		f.cancel = cancel
		safego.Go("realtime feed", func() { f.run(ctx) })
	}
	return id, ch, f.last
}

func (f *Feed) Unsubscribe(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ch, ok := f.subs[id]; ok {
		delete(f.subs, id)
		close(ch)
	}
	if len(f.subs) == 0 && f.cancel != nil {
		f.cancel()
		f.cancel = nil
		f.lastSig = ""
		f.last = nil
	}
}

func (f *Feed) run(ctx context.Context) {
	f.tick(ctx)
	ticker := time.NewTicker(f.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			f.tick(ctx)
		case <-f.kick:
			f.tick(ctx)
		}
	}
}

func (f *Feed) tick(ctx context.Context) {
	state, err := f.build(ctx)
	if err != nil {
		f.noteFailure(ctx, err)
		return
	}
	payload, signature, err := MarshalSnapshot(state)
	if err != nil {
		f.noteFailure(ctx, fmt.Errorf("marshal snapshot: %w", err))
		return
	}
	f.noteSuccess()
	f.mu.Lock()
	defer f.mu.Unlock()
	if signature != "" && signature == f.lastSig {
		return
	}
	f.lastSig = signature
	f.last = payload
	for _, ch := range f.subs {
		pushLatest(ch, payload)
	}
}

func (f *Feed) noteFailure(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures++
	now := time.Now()
	if f.failures > 1 && now.Sub(f.lastFailureLog) < failureLogInterval {
		return
	}
	f.lastFailureLog = now
	log.Printf("api: snapshot feed %s failed %d time(s) in a row: %v", f.name, f.failures, err)
}

func (f *Feed) noteSuccess() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failures == 0 {
		return
	}
	log.Printf("api: snapshot feed %s recovered after %d failed build(s)", f.name, f.failures)
	f.failures = 0
}

func MarshalSnapshot(payload any) ([]byte, string, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return raw, "", nil
	}
	delete(object, "updated_at")
	delete(object, "generated_at")
	normalized, err := json.Marshal(object)
	if err != nil {
		return raw, "", nil
	}
	sum := sha256.Sum256(normalized)
	return raw, hex.EncodeToString(sum[:]), nil
}

func pushLatest(ch chan []byte, payload []byte) {
	select {
	case ch <- payload:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- payload:
	default:
	}
}

func ServeFeed(w http.ResponseWriter, r *http.Request, feed *Feed, originPatterns []string) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:  originPatterns,
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		log.Printf("api: snapshot feed %s upgrade failed: %v", feed.Name(), err)
		return
	}
	conn.SetReadLimit(readLimit)
	defer func() { _ = conn.CloseNow() }()

	ctx, stop := context.WithCancel(r.Context())
	defer stop()

	safego.Go("realtime feed reader", func() {
		defer stop()
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	})

	id, ch, last := feed.Subscribe()
	defer feed.Unsubscribe(id)

	writeFrame := func(payload []byte) error {
		writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
		defer cancel()
		return conn.Write(writeCtx, websocket.MessageText, payload)
	}

	if last != nil {
		if err := writeFrame(last); err != nil {
			return
		}
	}

	ping := time.NewTicker(pingInterval)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case payload, ok := <-ch:
			if !ok {
				_ = conn.Close(websocket.StatusNormalClosure, "feed closed")
				return
			}
			if err := writeFrame(payload); err != nil {
				return
			}
		case <-ping.C:
			pingCtx, cancelPing := context.WithTimeout(ctx, pingTimeout)
			err := conn.Ping(pingCtx)
			cancelPing()
			if err != nil {
				return
			}
		}
	}
}

func OriginPatterns(origins []string) []string {
	patterns := make([]string, 0, len(origins))
	for _, origin := range origins {
		origin = strings.TrimSpace(origin)
		if origin == "" {
			continue
		}
		if origin == "*" {
			return []string{"*"}
		}
		if parsed, err := url.Parse(origin); err == nil && parsed.Host != "" {
			patterns = append(patterns, parsed.Host)
			continue
		}
		patterns = append(patterns, origin)
	}
	return patterns
}
