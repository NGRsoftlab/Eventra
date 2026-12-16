package sshclient

type byteRing struct {
	data  []byte
	size  int
	start int
	full  bool
}

func newByteRing(capacity int) *byteRing {
	return &byteRing{data: make([]byte, capacity)}
}

func (b *byteRing) Write(chunk []byte) {
	capacity := len(b.data)
	if capacity == 0 {
		return
	}
	if len(chunk) >= capacity {
		copy(b.data, chunk[len(chunk)-capacity:])
		b.start = 0
		b.size = capacity
		b.full = true
		return
	}
	writeAt := (b.start + b.size) % capacity
	written := copy(b.data[writeAt:], chunk)
	if written < len(chunk) {
		copy(b.data, chunk[written:])
	}
	if b.size+len(chunk) > capacity {
		overflow := b.size + len(chunk) - capacity
		b.start = (b.start + overflow) % capacity
		b.size = capacity
		b.full = true
	} else {
		b.size += len(chunk)
	}
}

func (b *byteRing) Snapshot() []byte {
	if b.size == 0 {
		return nil
	}
	out := make([]byte, b.size)
	capacity := len(b.data)
	first := copy(out, b.data[b.start:min(b.start+b.size, capacity)])
	if first < b.size {
		copy(out[first:], b.data[:b.size-first])
	}
	return out
}

func (b *byteRing) Truncated() bool {
	return b.full
}
