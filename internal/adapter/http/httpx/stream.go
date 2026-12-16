package httpx

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const StreamPingInterval = 15 * time.Second

type Stream struct {
	writer  http.ResponseWriter
	flusher http.Flusher
}

func NewStream(w http.ResponseWriter) (*Stream, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		WriteError(w, http.StatusInternalServerError, "internal_error", "streaming not supported")
		return nil, false
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	return &Stream{writer: w, flusher: flusher}, true
}

func (s *Stream) Event(event string, data string) bool {
	if s == nil {
		return false
	}
	if event != "" {
		if _, err := fmt.Fprintf(s.writer, "event: %s\n", event); err != nil {
			return false
		}
	}
	for _, line := range strings.Split(data, "\n") {
		if _, err := fmt.Fprintf(s.writer, "data: %s\n", line); err != nil {
			return false
		}
	}
	if _, err := io.WriteString(s.writer, "\n"); err != nil {
		return false
	}
	s.flusher.Flush()
	return true
}

func (s *Stream) Line(data string) bool {
	return s.Event("", data)
}

func (s *Stream) Ping() bool {
	if s == nil {
		return false
	}
	if _, err := io.WriteString(s.writer, ": ping\n\n"); err != nil {
		return false
	}
	s.flusher.Flush()
	return true
}
