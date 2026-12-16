package genapi

import "time"

var sendLatencyBounds = [...]float64{
	0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025,
	0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
}

const SendLatencyBucketCount = len(sendLatencyBounds)

func SendLatencyBounds() []float64 {
	out := make([]float64, SendLatencyBucketCount)
	copy(out, sendLatencyBounds[:])
	return out
}

type StatsSnapshot struct {
	QueueDepth    int `json:"queue_depth"`
	QueueCapacity int `json:"queue_capacity"`
	SenderLanes   int `json:"sender_lanes"`

	PaceScaleSum   float64 `json:"pace_scale_sum"`
	PaceScaleCount uint64  `json:"pace_scale_count"`

	SendBuckets []uint64 `json:"send_buckets,omitempty"`
	SendSeconds float64  `json:"send_seconds"`
	SendCount   uint64   `json:"send_count"`
}

type ErrorReceiver struct {
	Host string `json:"host,omitempty"`
	Port int    `json:"port,omitempty"`
}

type ErrorSource struct {
	Name     string        `json:"name,omitempty"`
	Type     string        `json:"type,omitempty"`
	Receiver ErrorReceiver `json:"receiver"`
}

func ErrorSourceOf(source SourceConfig) ErrorSource {
	return ErrorSource{
		Name:     source.Name,
		Type:     source.Type,
		Receiver: ErrorReceiver{Host: source.Receiver.Host, Port: source.Receiver.Port},
	}
}

type ErrorSample struct {
	Timestamp    time.Time   `json:"timestamp"`
	Message      string      `json:"message"`
	Source       ErrorSource `json:"source"`
	PayloadBytes int         `json:"payload_bytes,omitempty"`
}

type ErrorSummary struct {
	Message          string      `json:"message"`
	Count            uint64      `json:"count"`
	FirstSeen        time.Time   `json:"first_seen"`
	LastSeen         time.Time   `json:"last_seen"`
	LastSource       ErrorSource `json:"last_source"`
	LastPayloadBytes int         `json:"last_payload_bytes,omitempty"`
	MaxPayloadBytes  int         `json:"max_payload_bytes,omitempty"`
}
