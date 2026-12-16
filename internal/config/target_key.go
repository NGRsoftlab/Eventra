package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func (t TargetConfig) SenderKey() string {
	parts := []string{
		strings.ToLower(t.Protocol),
		strings.ToLower(t.Transport),
		t.Target,
		strconv.Itoa(t.SourcePort),
		strconv.FormatBool(t.TLS.Enabled),
		strconv.FormatBool(t.TLS.InsecureSkipVerify),
		t.TLS.ServerName,
		t.TLS.CACertPEM,
		t.TLS.ClientCertPEM,
		senderKeySecret(t.TLS.ClientKeyPEM),
		strconv.Itoa(t.NetFlow.Version),
		strconv.Itoa(t.NetFlow.TemplateInterval),
		strconv.Itoa(int(t.NetFlow.EngineType)),
		strconv.Itoa(int(t.NetFlow.EngineID)),
		strconv.Itoa(int(t.NetFlow.SamplingInterval)),
		strconv.Itoa(int(t.NetFlow.TemplateID)),
		strings.Join(t.NetFlow.SrcSubnets, ","),
		strings.Join(t.NetFlow.DstSubnets, ","),
		fmt.Sprint(t.NetFlow.DstPorts),
		strings.Join(t.NetFlow.Protocols, ","),
		strconv.Itoa(t.UDP.MaxPayloadBytes),
		strings.ToLower(t.UDP.OversizePolicy),
		strings.ToLower(t.Raw.Encoding),
		t.Raw.Codec,
		strings.ToLower(t.Syslog.Framing),
		strings.ToLower(t.JDBC.Driver),
		t.JDBC.Host,
		strconv.Itoa(t.JDBC.Port),
		t.JDBC.Database,
		t.JDBC.Table,
		t.JDBC.Username,
		senderKeySecret(t.JDBC.Password),
		t.JDBC.SSLMode,
		strconv.Itoa(t.JDBC.MaxOpenConns),
		strconv.Itoa(t.JDBC.MaxIdleConns),
		t.HTTP.Scheme,
		t.HTTP.Method,
		t.HTTP.Path,
		strconv.FormatBool(t.HTTP.FollowRedirects),
		strconv.FormatBool(t.HTTP.InsecureSkipVerify),
		strconv.Itoa(t.HTTP.TimeoutMS),
		senderKeyMap(t.HTTP.Headers),
		senderKeyMap(t.HTTP.Query),
		t.Beats.Beat,
		t.Beats.Version,
		t.Beats.Namespace,
		t.Beats.Codec,
		t.Wire.Interface,
		t.Wire.Dialect,
		strings.Join(t.Wire.ClientSubnets, ","),
		t.Wire.GatewayMAC,
		strconv.Itoa(int(t.Wire.VLAN)),
		strconv.Itoa(t.Wire.MSS),
		t.WireLoad.Interface,
		t.WireLoad.Profile,
		strconv.Itoa(t.WireLoad.FrameSize),
		strconv.Itoa(t.WireLoad.Flows),
		t.WireLoad.SrcIP,
		t.WireLoad.DstIP,
		t.WireLoad.DstMAC,
		strconv.Itoa(int(t.WireLoad.VLAN)),
		t.Kafka.ClientID,
		strings.ToLower(t.Kafka.Compression),
		strings.ToLower(t.Kafka.Acks),
		strconv.Itoa(t.Kafka.BatchBytes),
		strconv.Itoa(t.Kafka.BatchTimeMS),
		strconv.Itoa(t.Kafka.TimeoutMS),
		t.Kafka.Auth.Mode,
		t.Kafka.Auth.Username,
		senderKeySecret(t.Kafka.Auth.Password),
		strings.ToLower(t.SNMP.Version),
		senderKeySecret(t.SNMP.Community),
		t.SNMP.TrapOID,
		t.SNMP.MessageOID,
		t.SNMP.EnterpriseOID,
		t.SNMP.AgentAddress,
		strconv.Itoa(t.SNMP.TimeoutMS),
	}
	return strings.Join(parts, "|")
}

func senderKeySecret(value string) string {
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func senderKeyMap(values map[string]string) string {
	if len(values) == 0 {
		return ""
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+values[key])
	}
	return strings.Join(parts, "&")
}
