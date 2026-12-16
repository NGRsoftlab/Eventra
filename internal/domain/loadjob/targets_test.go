package loadjob

import (
	"reflect"
	"testing"

	"epsgen/internal/config"
	"epsgen/internal/executor"
)

func TestTargetsCoversEveryReceiverKind(t *testing.T) {
	cfg := executor.Config{Sources: []executor.SourceConfig{
		{Type: "kafka", Kafka: config.KafkaConfig{Broker: "10.0.0.5:9092", Topic: "events"}},
		{Type: "snmptrap", Receiver: executor.ReceiverConfig{Host: "10.0.0.6"}},
		{Type: "syslog", Receiver: executor.ReceiverConfig{Host: "10.0.0.7", Port: 514, Transport: "udp"}},
	}}
	want := []string{"10.0.0.5:9092/events", "10.0.0.6:162", "10.0.0.7:514"}
	if got := Targets(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("Targets() = %v, want %v", got, want)
	}
}

func TestTargetDetailsNamesProtocol(t *testing.T) {
	cfg := executor.Config{Sources: []executor.SourceConfig{
		{Type: "beats", Receiver: executor.ReceiverConfig{Host: "10.0.0.1", Port: 5044, Transport: "tcp"}},
		{Type: "syslog", Receiver: executor.ReceiverConfig{Host: "10.0.0.1", Port: 514, Transport: "tcp"}},
		{Type: "syslog", Receiver: executor.ReceiverConfig{Host: "10.0.0.1", Port: 514, Transport: "udp"}},
		{Receiver: executor.ReceiverConfig{Host: "10.0.0.2", Port: 514}},
		{Type: "kafka", Kafka: config.KafkaConfig{Broker: "10.0.0.5:9092", Topic: "events"}},
	}}
	want := []string{
		"beats - 10.0.0.1:5044",
		"kafka - 10.0.0.5:9092/events",
		"syslog/tcp - 10.0.0.1:514",
		"syslog/udp - 10.0.0.1:514",
		"syslog/udp - 10.0.0.2:514",
	}
	if got := TargetDetails(cfg); !reflect.DeepEqual(got, want) {
		t.Fatalf("TargetDetails() = %v, want %v", got, want)
	}
}
