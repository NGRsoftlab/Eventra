package logbuf

import "sync"

const (
	DefaultCapacity      = 1024
	DefaultSubscriberBuf = 256
)

type Buffer struct {
	mu          sync.Mutex
	data        []byte
	capacity    int
	subscribers map[*subscriber]struct{}
}

type subscriber struct {
	ch     chan string
	closed bool
}

func New(capacity int) *Buffer {
	if capacity <= 0 {
		capacity = DefaultCapacity
	}
	return &Buffer{
		capacity:    capacity,
		data:        make([]byte, 0, capacity),
		subscribers: map[*subscriber]struct{}{},
	}
}

func (b *Buffer) WriteLine(line string) {
	b.mu.Lock()
	b.data = append(b.data, line...)
	b.data = append(b.data, '\n')
	if len(b.data) > b.capacity {
		b.data = append(b.data[:0], b.data[len(b.data)-b.capacity:]...)
	}
	subs := make([]*subscriber, 0, len(b.subscribers))
	for sub := range b.subscribers {
		subs = append(subs, sub)
	}
	b.mu.Unlock()
	for _, sub := range subs {
		select {
		case sub.ch <- line:
		default:
		}
	}
}

func (b *Buffer) WriteBytes(line []byte) {
	b.WriteLine(string(line))
}

func (b *Buffer) WriteChunk(chunk []byte) {
	b.mu.Lock()
	b.data = append(b.data, chunk...)
	if len(b.data) > b.capacity {
		b.data = append(b.data[:0], b.data[len(b.data)-b.capacity:]...)
	}
	subs := make([]*subscriber, 0, len(b.subscribers))
	for sub := range b.subscribers {
		subs = append(subs, sub)
	}
	b.mu.Unlock()
	for _, sub := range subs {
		select {
		case sub.ch <- string(chunk):
		default:
		}
	}
}

func (b *Buffer) Tail(maxBytes int) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if maxBytes <= 0 || maxBytes >= len(b.data) {
		return string(b.data)
	}
	return string(b.data[len(b.data)-maxBytes:])
}

func (b *Buffer) Subscribe(bufferSize int) (<-chan string, func()) {
	if bufferSize <= 0 {
		bufferSize = DefaultSubscriberBuf
	}
	sub := &subscriber{ch: make(chan string, bufferSize)}
	b.mu.Lock()
	b.subscribers[sub] = struct{}{}
	b.mu.Unlock()
	return sub.ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subscribers[sub]; !ok {
			return
		}
		delete(b.subscribers, sub)
		if !sub.closed {
			sub.closed = true
			close(sub.ch)
		}
	}
}

func (b *Buffer) CloseSubscribers() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for sub := range b.subscribers {
		if !sub.closed {
			sub.closed = true
			close(sub.ch)
		}
		delete(b.subscribers, sub)
	}
}
