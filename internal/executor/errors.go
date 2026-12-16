package executor

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	errorSampleCap  = 20
	errorSummaryCap = 200
)

var (
	tcpConnErrorPattern = regexp.MustCompile(`^(write|read) tcp [^ ]+: (.+)$`)
	tcpDialErrorPattern = regexp.MustCompile(`^dial tcp [^ ]+: (.+)$`)
)

func errorSummaryMessage(message string) string {
	if match := tcpConnErrorPattern.FindStringSubmatch(message); len(match) == 3 {
		return match[1] + " tcp: " + match[2]
	}
	if match := tcpDialErrorPattern.FindStringSubmatch(message); len(match) == 2 {
		return "dial tcp: " + match[1]
	}
	return message
}

func sourceIdentityKey(source ErrorSource) string {
	typ := strings.TrimSpace(source.Type)
	if name := strings.TrimSpace(source.Name); name != "" {
		return name + "\x1f" + typ
	}
	endpoint := ""
	if strings.TrimSpace(source.Receiver.Host) != "" {
		endpoint = strings.TrimSpace(source.Receiver.Host) + ":" + strconv.Itoa(source.Receiver.Port)
	}
	return typ + "\x1f" + endpoint
}

func summaryKey(source ErrorSource, message string) string {
	return sourceIdentityKey(source) + "\x1e" + message
}

type errorTracker struct {
	mu        sync.Mutex
	total     uint64
	lastError string
	samples   []ErrorSample
	summary   map[string]*ErrorSummary
	logAt     map[string]time.Time
}

type recordOutcome struct {
	Total     uint64
	Count     uint64
	ShouldLog bool
	Message   string
}

func (t *errorTracker) Record(err error, source SourceConfig, payloadBytes int) recordOutcome {
	if err == nil {
		return recordOutcome{}
	}
	message := err.Error()
	summaryMessage := errorSummaryMessage(message)
	now := time.Now().UTC()
	compact := ErrorSourceOf(source)
	key := summaryKey(compact, summaryMessage)

	t.mu.Lock()
	defer t.mu.Unlock()
	t.total++
	t.lastError = message
	if t.summary == nil {
		t.summary = map[string]*ErrorSummary{}
	}
	if t.logAt == nil {
		t.logAt = map[string]time.Time{}
	}
	summary := t.summary[key]
	if summary == nil {
		summary = &ErrorSummary{Message: summaryMessage, FirstSeen: now}
		t.summary[key] = summary
	}
	summary.Count++
	summary.LastSeen = now
	summary.LastSource = compact
	summary.LastPayloadBytes = payloadBytes
	if payloadBytes > summary.MaxPayloadBytes {
		summary.MaxPayloadBytes = payloadBytes
	}
	count := summary.Count

	t.samples = append(t.samples, ErrorSample{
		Timestamp:    now,
		Message:      message,
		Source:       compact,
		PayloadBytes: payloadBytes,
	})
	if len(t.samples) > errorSampleCap {
		copy(t.samples, t.samples[len(t.samples)-errorSampleCap:])
		t.samples = t.samples[:errorSampleCap]
	}

	shouldLog := false

	if count == 1 || count%1000 == 0 || now.Sub(t.logAt[key]) >= 30*time.Second {
		t.logAt[key] = now
		shouldLog = true
	}
	return recordOutcome{Total: t.total, Count: count, ShouldLog: shouldLog, Message: message}
}

func (t *errorTracker) Total() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}

func (t *errorTracker) LastError() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastError
}

func (t *errorTracker) SnapshotSamples() []ErrorSample {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.samples) == 0 {
		return nil
	}
	out := make([]ErrorSample, len(t.samples))
	copy(out, t.samples)
	return out
}

func MergeErrorSamples(groups ...[]ErrorSample) []ErrorSample {
	total := 0
	for _, g := range groups {
		total += len(g)
	}
	if total == 0 {
		return nil
	}
	merged := make([]ErrorSample, 0, total)
	for _, g := range groups {
		merged = append(merged, g...)
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].Timestamp.After(merged[j].Timestamp)
	})
	if len(merged) > errorSampleCap {
		merged = merged[:errorSampleCap]
	}
	return merged
}

func MergeErrorSummaries(groups ...[]ErrorSummary) []ErrorSummary {
	if len(groups) == 0 {
		return nil
	}
	bucket := map[string]*ErrorSummary{}
	for _, group := range groups {
		for _, item := range group {
			key := summaryKey(item.LastSource, item.Message)
			existing, ok := bucket[key]
			if !ok {
				copy := item
				bucket[key] = &copy
				continue
			}
			existing.Count += item.Count
			if !item.FirstSeen.IsZero() && (existing.FirstSeen.IsZero() || item.FirstSeen.Before(existing.FirstSeen)) {
				existing.FirstSeen = item.FirstSeen
			}
			if item.LastSeen.After(existing.LastSeen) {
				existing.LastSeen = item.LastSeen
				existing.LastSource = item.LastSource
				existing.LastPayloadBytes = item.LastPayloadBytes
			}
			if item.MaxPayloadBytes > existing.MaxPayloadBytes {
				existing.MaxPayloadBytes = item.MaxPayloadBytes
			}
		}
	}
	if len(bucket) == 0 {
		return nil
	}
	out := make([]ErrorSummary, 0, len(bucket))
	for _, item := range bucket {
		out = append(out, *item)
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].Count == out[k].Count {
			return out[i].LastSeen.After(out[k].LastSeen)
		}
		return out[i].Count > out[k].Count
	})
	if len(out) > errorSummaryCap {
		out = out[:errorSummaryCap]
	}
	return out
}

func (t *errorTracker) SnapshotSummary() []ErrorSummary {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.summary) == 0 {
		return nil
	}
	out := make([]ErrorSummary, 0, len(t.summary))
	for _, item := range t.summary {
		out = append(out, *item)
	}
	sort.Slice(out, func(i, k int) bool {
		if out[i].Count == out[k].Count {
			return out[i].LastSeen.After(out[k].LastSeen)
		}
		return out[i].Count > out[k].Count
	})
	if len(out) > errorSummaryCap {
		out = out[:errorSummaryCap]
	}
	return out
}
