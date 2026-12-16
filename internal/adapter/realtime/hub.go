package realtime

import (
	"sort"
	"sync"
)

type Hub struct {
	mu     sync.Mutex
	nextID int
	subs   map[int64]map[int]chan []byte
}

func NewHub() *Hub {
	return &Hub{subs: map[int64]map[int]chan []byte{}}
}

func (h *Hub) Subscribe(userID int64) (int, <-chan []byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.nextID
	h.nextID++
	ch := make(chan []byte, 16)
	conns := h.subs[userID]
	becameOnline := len(conns) == 0
	if conns == nil {
		conns = map[int]chan []byte{}
		h.subs[userID] = conns
	}
	conns[id] = ch
	return id, ch, becameOnline
}

func (h *Hub) Unsubscribe(userID int64, id int) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	conns := h.subs[userID]
	if conns == nil {
		return false
	}
	if ch, ok := conns[id]; ok {
		delete(conns, id)
		close(ch)
	}
	if len(conns) == 0 {
		delete(h.subs, userID)
		return true
	}
	return false
}

func (h *Hub) Broadcast(payload []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, conns := range h.subs {
		for _, ch := range conns {
			select {
			case ch <- payload:
			default:
			}
		}
	}
}

func (h *Hub) SendAllExcept(excludeUserID int64, payload []byte) (users, sessions int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for userID, conns := range h.subs {
		if userID == excludeUserID {
			continue
		}
		reached := false
		for _, ch := range conns {
			select {
			case ch <- payload:
				sessions++
				reached = true
			default:
			}
		}
		if reached {
			users++
		}
	}
	return users, sessions
}

func (h *Hub) OnlineIDs() []int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	ids := make([]int64, 0, len(h.subs))
	for userID, conns := range h.subs {
		if len(conns) > 0 {
			ids = append(ids, userID)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (h *Hub) IsOnline(userID int64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[userID]) > 0
}

func (h *Hub) Send(userID int64, payload []byte) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	conns := h.subs[userID]
	delivered := 0
	for _, ch := range conns {
		select {
		case ch <- payload:
			delivered++
		default:
		}
	}
	return delivered
}
