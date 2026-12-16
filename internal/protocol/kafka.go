package protocol

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"

	"epsgen/internal/config"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"
)

type KafkaSender struct {
	client *kgo.Client
	topic  string

	dropped atomic.Uint64
	lastErr atomic.Value

	pending atomic.Int64
}

func NewKafkaSender(target config.TargetConfig) (Sender, error) {
	cfg := target.Kafka
	if strings.TrimSpace(cfg.Broker) == "" {
		return nil, fmt.Errorf("kafka sender: broker is empty")
	}
	if strings.TrimSpace(cfg.Topic) == "" {
		return nil, fmt.Errorf("kafka sender: topic is empty")
	}

	linger := time.Duration(cfg.BatchTimeMS) * time.Millisecond
	if linger <= 0 {
		linger = 10 * time.Millisecond
	}
	opts := []kgo.Opt{
		kgo.SeedBrokers(cfg.Broker),
		kgo.AllowAutoTopicCreation(),
		kgo.RequiredAcks(kafkaAcks(cfg.Acks)),
		kgo.ProducerBatchCompression(kafkaCompressionCodec(cfg.Compression)),
		kgo.ProducerLinger(linger),
		kgo.MaxBufferedRecords(100_000),
	}

	if !kafkaAcksAreAll(cfg.Acks) {
		opts = append(opts, kgo.DisableIdempotentWrite())
	}
	if cfg.ClientID != "" {
		opts = append(opts, kgo.ClientID(cfg.ClientID))
	}
	if cfg.BatchBytes > 0 {
		opts = append(opts, kgo.ProducerBatchMaxBytes(int32(cfg.BatchBytes)))
	}

	if target.TLS.Enabled {
		tlsConfig, err := BuildTLSConfig(target.TLS, cfg.Broker)
		if err != nil {
			return nil, fmt.Errorf("kafka sender: %w", err)
		}
		opts = append(opts, kgo.DialTLSConfig(tlsConfig))
	}

	mech, err := kafkaSASLMechanism(cfg.Auth)
	if err != nil {
		return nil, fmt.Errorf("kafka sender: %w", err)
	}
	if mech != nil {
		opts = append(opts, kgo.SASL(mech))
	}

	client, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("kafka sender: connect to %s: %w", cfg.Broker, err)
	}

	pingCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	pingErr := client.Ping(pingCtx)
	cancel()
	if pingErr != nil {
		client.Close()
		return nil, fmt.Errorf("kafka sender: probe %s: %w", cfg.Broker, pingErr)
	}

	return &KafkaSender{client: client, topic: cfg.Topic}, nil
}

func (s *KafkaSender) Send(ctx context.Context, payload []byte) error {
	if s == nil || s.client == nil {
		return fmt.Errorf("kafka sender is not initialized")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	value := make([]byte, len(payload))
	copy(value, payload)
	s.client.Produce(ctx, &kgo.Record{Topic: s.topic, Value: value}, s.produceCallback)
	if s.pending.Load() > 0 && s.pending.Add(-1) >= 0 {

		if msg := s.LastError(); msg != "" {
			return fmt.Errorf("kafka produce: %s", msg)
		}
	} else if s.pending.Load() < 0 {

		s.pending.Store(0)
	}
	return nil
}

func (s *KafkaSender) produceCallback(_ *kgo.Record, err error) {
	if err == nil {
		return
	}
	count := s.dropped.Add(1)
	s.lastErr.Store(err.Error())
	s.pending.Add(1)

	if count == 1 || count%1000 == 0 {
		log.Printf("kafka producer dropped %d record(s); last error: %v", count, err)
	}
}

func (s *KafkaSender) NeedsPerSendTimeout() bool { return false }

func (s *KafkaSender) AllowsPayloadReuse() bool { return true }

func (s *KafkaSender) Dropped() uint64 { return s.dropped.Load() }

func (s *KafkaSender) LastError() string {
	if v := s.lastErr.Load(); v != nil {
		if str, ok := v.(string); ok {
			return str
		}
	}
	return ""
}

func (s *KafkaSender) Close() error {
	if s == nil || s.client == nil {
		return nil
	}
	flushCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = s.client.Flush(flushCtx)
	cancel()
	s.client.Close()
	return nil
}

func kafkaSASLMechanism(auth config.KafkaAuthConfig) (sasl.Mechanism, error) {
	switch strings.ToLower(strings.TrimSpace(auth.Mode)) {
	case "", "none":
		return nil, nil
	case "plain":
		return plain.Auth{User: auth.Username, Pass: auth.Password}.AsMechanism(), nil
	case "scram-sha-256":
		return scram.Auth{User: auth.Username, Pass: auth.Password}.AsSha256Mechanism(), nil
	case "scram-sha-512":
		return scram.Auth{User: auth.Username, Pass: auth.Password}.AsSha512Mechanism(), nil
	default:
		return nil, fmt.Errorf("unknown kafka auth mode %q", auth.Mode)
	}
}

func kafkaAcksAreAll(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "all":
		return true
	default:
		return false
	}
}

func kafkaAcks(value string) kgo.Acks {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "none":
		return kgo.NoAck()
	case "leader":
		return kgo.LeaderAck()
	case "all", "":
		return kgo.AllISRAcks()
	default:
		return kgo.AllISRAcks()
	}
}

func kafkaCompressionCodec(value string) kgo.CompressionCodec {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "gzip":
		return kgo.GzipCompression()
	case "snappy":
		return kgo.SnappyCompression()
	case "lz4":
		return kgo.Lz4Compression()
	case "zstd":
		return kgo.ZstdCompression()
	default:
		return kgo.NoCompression()
	}
}
