package uplink

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/safego"
)

const (
	DefaultWriteTimeout    = 10 * time.Second
	DefaultPingInterval    = 10 * time.Second
	criticalQueue          = 256
	streamQueue            = 64
	inboundQueue           = 256
	maxAssembling          = 16
	maxAssemblyBytes       = 256 << 20
	maxGlobalAssemblyBytes = 1 << 30
	maxConcurrentHandlers  = 64
)

type HandlerFunc func(ctx context.Context, payload json.RawMessage) (any, error)

type handler struct {
	fn         HandlerFunc
	concurrent bool
}

type outFrame struct {
	kind websocket.MessageType
	data []byte
}

type assemblyBudget struct {
	bytes atomic.Int64
}

var processAssemblyBudget assemblyBudget

func (b *assemblyBudget) reserve(size int) bool {
	for {
		current := b.bytes.Load()
		if current+int64(size) > maxGlobalAssemblyBytes {
			return false
		}
		if b.bytes.CompareAndSwap(current, current+int64(size)) {
			return true
		}
	}
}

type Peer struct {
	conn         *websocket.Conn
	writeTimeout time.Duration

	ctx    context.Context
	cancel context.CancelCauseFunc

	critical chan outFrame
	stream   chan outFrame
	data     chan outFrame
	inbound  chan Envelope

	mu       sync.Mutex
	handlers map[string]handler
	pending  map[uint64]chan Envelope
	started  bool

	nextID     atomic.Uint64
	nextStream atomic.Uint32
	lastRead   atomic.Int64

	assembling      map[uint32]*bytes.Buffer
	assemblyBytes   int
	assemblyMu      sync.Mutex
	assemblyBudget  *assemblyBudget
	concurrentSlots chan struct{}
	outboundStreams chan struct{}
	closeOnce       sync.Once
}

type Call struct {
	peer  *Peer
	id    uint64
	reply chan Envelope
}

func NewPeer(conn *websocket.Conn) *Peer {
	ctx, cancel := context.WithCancelCause(context.Background())
	conn.SetReadLimit(MaxFrameBytes + headerBytes)
	peer := &Peer{
		conn:            conn,
		writeTimeout:    DefaultWriteTimeout,
		ctx:             ctx,
		cancel:          cancel,
		critical:        make(chan outFrame, criticalQueue),
		stream:          make(chan outFrame, streamQueue),
		data:            make(chan outFrame),
		inbound:         make(chan Envelope, inboundQueue),
		handlers:        map[string]handler{},
		pending:         map[uint64]chan Envelope{},
		assembling:      map[uint32]*bytes.Buffer{},
		assemblyBudget:  &processAssemblyBudget,
		concurrentSlots: make(chan struct{}, maxConcurrentHandlers),
		outboundStreams: make(chan struct{}, maxAssembling),
	}
	peer.lastRead.Store(time.Now().UnixNano())
	return peer
}

func (p *Peer) Handle(typ string, fn HandlerFunc) {
	p.register(typ, handler{fn: fn})
}

func (p *Peer) HandleConcurrent(typ string, fn HandlerFunc) {
	p.register(typ, handler{fn: fn, concurrent: true})
}

func (p *Peer) register(typ string, h handler) {
	p.mu.Lock()
	p.handlers[typ] = h
	p.mu.Unlock()
}

func (p *Peer) Run(ctx context.Context) error {
	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return errors.New("uplink peer is already running")
	}
	p.started = true
	p.mu.Unlock()

	stop := context.AfterFunc(ctx, func() { p.Close("context done") })
	defer stop()
	safego.Go("uplink peer writer", p.writeLoop)
	safego.Go("uplink peer dispatcher", p.dispatchLoop)
	p.readLoop()
	return p.Err()
}

func (p *Peer) KeepAlive(interval time.Duration) {
	if interval <= 0 {
		interval = DefaultPingInterval
	}
	safego.Go("uplink peer keepalive", func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-p.ctx.Done():
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(p.ctx, interval)
				err := p.conn.Ping(ctx)
				cancel()
				if err != nil && p.ctx.Err() == nil {
					p.fail(fmt.Errorf("ping: %w", err))
					return
				}
			}
		}
	})
}

func (p *Peer) Done() <-chan struct{} {
	return p.ctx.Done()
}

func (p *Peer) Err() error {
	return context.Cause(p.ctx)
}

func (p *Peer) LastRead() time.Time {
	return time.Unix(0, p.lastRead.Load())
}

func (p *Peer) Close(reason string) {
	p.closeOnce.Do(func() {
		p.cancel(fmt.Errorf("%w: %s", ErrClosed, reason))
		_ = p.conn.Close(websocket.StatusNormalClosure, truncate(reason, 120))
		p.releaseAssemblies()
		p.failPending()
	})
}

func (p *Peer) fail(err error) {
	p.closeOnce.Do(func() {
		p.cancel(fmt.Errorf("%w: %v", ErrClosed, err))
		_ = p.conn.CloseNow()
		p.releaseAssemblies()
		p.failPending()
	})
}

func (p *Peer) failPending() {
	p.mu.Lock()
	pending := p.pending
	p.pending = map[uint64]chan Envelope{}
	p.mu.Unlock()
	for _, reply := range pending {
		close(reply)
	}
}

func (p *Peer) Notify(ctx context.Context, typ string, payload any) error {
	return p.notify(ctx, typ, payload, p.critical)
}

func (p *Peer) NotifyStream(ctx context.Context, typ string, payload any) error {
	return p.notify(ctx, typ, payload, p.stream)
}

func (p *Peer) notify(ctx context.Context, typ string, payload any, queue chan outFrame) error {
	raw, err := Marshal(typ, 0, payload)
	if err != nil {
		return err
	}
	return p.send(ctx, raw, queue)
}

func (p *Peer) Request(ctx context.Context, typ string, payload any) (*Call, error) {
	id := p.nextID.Add(1)
	raw, err := Marshal(typ, id, payload)
	if err != nil {
		return nil, err
	}
	reply := make(chan Envelope, 1)
	p.mu.Lock()
	if p.ctx.Err() != nil {
		p.mu.Unlock()
		return nil, p.Err()
	}
	p.pending[id] = reply
	p.mu.Unlock()
	if err := p.send(ctx, raw, p.critical); err != nil {
		p.forget(id)
		return nil, err
	}
	return &Call{peer: p, id: id, reply: reply}, nil
}

func (p *Peer) Call(ctx context.Context, typ string, payload any, out any) error {
	call, err := p.Request(ctx, typ, payload)
	if err != nil {
		return err
	}
	return call.Wait(ctx, out)
}

func (c *Call) Wait(ctx context.Context, out any) error {
	select {
	case envelope, ok := <-c.reply:
		if !ok {
			return c.peer.Err()
		}
		if envelope.Err != nil {
			return envelope.Err
		}
		return Decode(envelope.Payload, out)
	case <-ctx.Done():
		c.peer.forget(c.id)
		return ctx.Err()
	}
}

func (p *Peer) forget(id uint64) {
	p.mu.Lock()
	delete(p.pending, id)
	p.mu.Unlock()
}

func (p *Peer) send(ctx context.Context, raw []byte, queue chan outFrame) error {
	if len(raw) > InlineBytes {
		return p.sendStream(ctx, flagEnvelope, raw)
	}
	select {
	case queue <- outFrame{kind: websocket.MessageText, data: raw}:
		return nil
	case <-p.ctx.Done():
		return p.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Peer) sendStream(ctx context.Context, flags byte, payload []byte) error {
	if len(payload) > MaxMessageBytes {
		return fmt.Errorf("uplink message of %d bytes exceeds %d", len(payload), MaxMessageBytes)
	}
	select {
	case p.outboundStreams <- struct{}{}:
		defer func() { <-p.outboundStreams }()
	case <-p.ctx.Done():
		return p.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
	stream := p.nextStream.Add(1)
	for offset := 0; ; offset += ChunkBytes {
		end := min(offset+ChunkBytes, len(payload))
		chunkFlags := flags
		if end == len(payload) {
			chunkFlags |= flagEnd
		}
		frame := append(chunkHeader(stream, chunkFlags), payload[offset:end]...)
		select {
		case p.data <- outFrame{kind: websocket.MessageBinary, data: frame}:
		case <-p.ctx.Done():
			return p.Err()
		case <-ctx.Done():
			p.abortStream(stream)
			return ctx.Err()
		}
		if end == len(payload) {
			return nil
		}
	}
}

func (p *Peer) abortStream(stream uint32) {
	ctx, cancel := context.WithTimeout(context.Background(), p.writeTimeout)
	defer cancel()
	select {
	case p.critical <- outFrame{kind: websocket.MessageBinary, data: chunkHeader(stream, flagAbort|flagEnd)}:
	case <-p.ctx.Done():
	case <-ctx.Done():
	}
}

func (p *Peer) writeLoop() {
	for {
		frame, ok := p.nextFrame()
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(p.ctx, p.writeTimeout)
		err := p.conn.Write(ctx, frame.kind, frame.data)
		cancel()
		if err != nil {
			p.fail(fmt.Errorf("write: %w", err))
			return
		}
	}
}

func (p *Peer) nextFrame() (outFrame, bool) {
	select {
	case frame := <-p.critical:
		return frame, true
	default:
	}
	select {
	case frame := <-p.critical:
		return frame, true
	case frame := <-p.stream:
		return frame, true
	case frame := <-p.data:
		return frame, true
	case <-p.ctx.Done():
		return outFrame{}, false
	}
}

func (p *Peer) readLoop() {
	for {
		kind, data, err := p.conn.Read(p.ctx)
		if err != nil {
			p.fail(fmt.Errorf("read: %w", err))
			return
		}
		p.lastRead.Store(time.Now().UnixNano())
		switch kind {
		case websocket.MessageText:
			var envelope Envelope
			if err := json.Unmarshal(data, &envelope); err != nil {
				p.fail(fmt.Errorf("decode frame: %w", err))
				return
			}
			if err := p.route(envelope); err != nil {
				p.fail(err)
				return
			}
		case websocket.MessageBinary:
			if err := p.chunk(data); err != nil {
				p.fail(err)
				return
			}
		}
	}
}

func (p *Peer) chunk(frame []byte) error {
	p.assemblyMu.Lock()
	defer p.assemblyMu.Unlock()
	stream, flags, data, err := parseChunk(frame)
	if err != nil {
		return err
	}
	if flags&^(flagEnd|flagAbort|flagEnvelope) != 0 {
		return fmt.Errorf("binary stream %d has unknown flags %#x", stream, flags)
	}
	if flags&flagAbort != 0 {
		p.dropAssembly(stream)
		return nil
	}
	if flags&flagEnvelope == 0 {
		return fmt.Errorf("binary stream %d carries no envelope", stream)
	}
	buffer, ok := p.assembling[stream]
	if !ok {
		if len(p.assembling) >= maxAssembling {
			return fmt.Errorf("too many streams in flight: %d", len(p.assembling))
		}
		buffer = &bytes.Buffer{}
	}
	if buffer.Len()+len(data) > MaxMessageBytes {
		return fmt.Errorf("stream %d exceeds %d bytes", stream, MaxMessageBytes)
	}
	if p.assemblyBytes+len(data) > maxAssemblyBytes {
		return fmt.Errorf("buffered streams exceed %d bytes", maxAssemblyBytes)
	}
	if p.assemblyBudget != nil && !p.assemblyBudget.reserve(len(data)) {
		return fmt.Errorf("process buffered streams exceed %d bytes", maxGlobalAssemblyBytes)
	}
	if !ok {
		p.assembling[stream] = buffer
	}
	buffer.Write(data)
	p.assemblyBytes += len(data)
	if flags&flagEnd == 0 {
		return nil
	}
	var envelope Envelope
	if err := json.Unmarshal(buffer.Bytes(), &envelope); err != nil {
		p.dropAssembly(stream)
		return fmt.Errorf("decode stream %d: %w", stream, err)
	}
	p.dropAssembly(stream)
	return p.route(envelope)
}

func (p *Peer) dropAssembly(stream uint32) {
	buffer, ok := p.assembling[stream]
	if !ok {
		return
	}
	size := buffer.Len()
	p.assemblyBytes -= size
	if p.assemblyBytes < 0 {
		p.assemblyBytes = 0
	}
	if p.assemblyBudget != nil {
		p.assemblyBudget.bytes.Add(-int64(size))
	}
	delete(p.assembling, stream)
}

func (p *Peer) releaseAssemblies() {
	p.assemblyMu.Lock()
	defer p.assemblyMu.Unlock()
	for stream := range p.assembling {
		p.dropAssembly(stream)
	}
}

func (p *Peer) route(envelope Envelope) error {
	if envelope.Re != 0 {
		p.mu.Lock()
		reply, ok := p.pending[envelope.Re]
		delete(p.pending, envelope.Re)
		p.mu.Unlock()
		if ok {
			reply <- envelope
		}
		return nil
	}
	select {
	case p.inbound <- envelope:
		return nil
	case <-p.ctx.Done():
		return p.Err()
	default:
		return fmt.Errorf("uplink inbound queue is full")
	}
}

func (p *Peer) dispatchLoop() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case envelope := <-p.inbound:
			p.mu.Lock()
			h, ok := p.handlers[envelope.Type]
			p.mu.Unlock()
			if !ok {
				p.reply(envelope, nil, &Error{Code: CodeUnsupported, Message: "unsupported frame " + envelope.Type})
				continue
			}
			if h.concurrent {
				select {
				case p.concurrentSlots <- struct{}{}:
					safego.Go("uplink peer handler "+envelope.Type, func() {
						defer func() { <-p.concurrentSlots }()
						p.serve(h, envelope)
					})
				case <-p.ctx.Done():
					return
				}
				continue
			}
			p.serve(h, envelope)
		}
	}
}

func (p *Peer) serve(h handler, envelope Envelope) {
	var result any
	var err error
	safego.RunWith("uplink peer handler "+envelope.Type, func() {
		result, err = h.fn(p.ctx, envelope.Payload)
	}, func(panicErr error) {
		err = panicErr
	})
	if err != nil {
		var remote *Error
		if !errors.As(err, &remote) {
			remote = &Error{Code: CodeInternal, Message: err.Error()}
		}
		p.reply(envelope, nil, remote)
		return
	}
	p.reply(envelope, result, nil)
}

func (p *Peer) reply(request Envelope, result any, failure *Error) {
	if request.ID == 0 {
		return
	}
	envelope := Envelope{Re: request.ID, Err: failure}
	if failure == nil && result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			envelope.Err = &Error{Code: CodeInternal, Message: "encode reply: " + err.Error()}
		} else {
			envelope.Payload = raw
		}
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(p.ctx, p.writeTimeout)
	defer cancel()
	_ = p.send(ctx, raw, p.critical)
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}
