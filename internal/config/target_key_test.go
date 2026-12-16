package config

import (
	"strings"
	"testing"
)

func TestSenderKeyHidesSecrets(t *testing.T) {
	base := TargetConfig{
		Protocol:  "jdbc",
		Transport: "jdbc",
		Target:    "127.0.0.1:5432",
		JDBC: JDBCConfig{
			Driver:   "postgres",
			Host:     "127.0.0.1",
			Port:     5432,
			Database: "events",
			Username: "epsgen",
			Password: "super-secret-password",
			SSLMode:  "disable",
		},
		TLS: TLSConfig{Enabled: true, ClientKeyPEM: "super-secret-key-pem"},
		Kafka: KafkaConfig{
			Broker:   "127.0.0.1:9093",
			Topic:    "events",
			ClientID: "epsgen",
			Auth:     KafkaAuthConfig{Mode: "scram-sha-512", Username: "writer", Password: "super-secret-kafka-password"},
		},
		SNMP: SNMPConfig{Version: "v2c", Community: "super-secret-community"},
	}

	key := base.SenderKey()
	for _, secret := range []string{"super-secret-password", "super-secret-key-pem", "super-secret-kafka-password", "super-secret-community"} {
		if strings.Contains(key, secret) {
			t.Fatalf("sender key leaks secret material %q: %q", secret, key)
		}
	}

	same := base
	if same.SenderKey() != key {
		t.Fatal("sender key changed for identical config")
	}

	other := base
	other.JDBC.Password = "other-password"
	if other.SenderKey() == key {
		t.Fatal("sender keys match for different passwords")
	}
	other = base
	other.TLS.ClientKeyPEM = "other-key-pem"
	if other.SenderKey() == key {
		t.Fatal("sender keys match for different client keys")
	}
	other = base
	other.Kafka.Auth.Password = "other-kafka-password"
	if other.SenderKey() == key {
		t.Fatal("sender keys match for different kafka passwords")
	}
	other = base
	other.SNMP.Community = "other-community"
	if other.SenderKey() == key {
		t.Fatal("sender keys match for different snmp communities")
	}
}

func TestSenderKeySeparatesSenderSemantics(t *testing.T) {
	mutate := func(base TargetConfig, change func(*TargetConfig)) TargetConfig {
		other := base
		change(&other)
		return other
	}
	cases := []struct {
		name   string
		base   TargetConfig
		change func(*TargetConfig)
	}{
		{"kafka-acks", TargetConfig{Protocol: "kafka", Kafka: KafkaConfig{Broker: "b:9093", Topic: "t", Acks: "all"}}, func(c *TargetConfig) { c.Kafka.Acks = "none" }},
		{"kafka-compression", TargetConfig{Protocol: "kafka", Kafka: KafkaConfig{Broker: "b:9093", Topic: "t", Compression: "gzip"}}, func(c *TargetConfig) { c.Kafka.Compression = "zstd" }},
		{"kafka-auth-mode", TargetConfig{Protocol: "kafka", Kafka: KafkaConfig{Broker: "b:9093", Topic: "t", Auth: KafkaAuthConfig{Mode: "plain"}}}, func(c *TargetConfig) { c.Kafka.Auth.Mode = "scram-sha-256" }},
		{"kafka-client-id", TargetConfig{Protocol: "kafka", Kafka: KafkaConfig{Broker: "b:9093", Topic: "t", ClientID: "a"}}, func(c *TargetConfig) { c.Kafka.ClientID = "b" }},
		{"snmp-community", TargetConfig{Protocol: "snmptrap", Transport: "udp", SNMP: SNMPConfig{Version: "v2c", Community: "public"}}, func(c *TargetConfig) { c.SNMP.Community = "private" }},
		{"snmp-trap-oid", TargetConfig{Protocol: "snmptrap", Transport: "udp", SNMP: SNMPConfig{TrapOID: "1.3.6.1.6.3.1.1.5.1"}}, func(c *TargetConfig) { c.SNMP.TrapOID = "1.3.6.1.6.3.1.1.5.2" }},
		{"netflow-engine-id", TargetConfig{Protocol: "netflow", NetFlow: NetFlowConfig{Version: 9, EngineID: 1}}, func(c *TargetConfig) { c.NetFlow.EngineID = 2 }},
		{"netflow-template-id", TargetConfig{Protocol: "netflow", NetFlow: NetFlowConfig{Version: 9, TemplateID: 256}}, func(c *TargetConfig) { c.NetFlow.TemplateID = 257 }},
		{"netflow-sampling", TargetConfig{Protocol: "netflow", NetFlow: NetFlowConfig{Version: 9, SamplingInterval: 100}}, func(c *TargetConfig) { c.NetFlow.SamplingInterval = 200 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.base.SenderKey() == mutate(tc.base, tc.change).SenderKey() {
				t.Fatalf("sender keys match after changing %s", tc.name)
			}
		})
	}
}
