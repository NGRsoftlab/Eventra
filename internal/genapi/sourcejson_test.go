package genapi

import (
	"encoding/json"
	"strings"
	"testing"

	"epsgen/internal/config"
)

func testSource(protocol string, transport string, port int, eps int) SourceConfig {
	return SourceConfig{
		Name: protocol,
		Type: protocol,
		Receiver: ReceiverConfig{
			Host:      "127.0.0.1",
			Port:      port,
			Transport: transport,
		},
		Sender: SenderConfig{
			Hostname: "host-1",
		},
		Generation: GenerationConfig{
			EPS: float64(eps),
		},
	}
}

func TestSourceConfigJSONRoundTripsBeatsMetadata(t *testing.T) {
	source := testSource("beats", "tcp", 5044, 10)
	source.Beats = config.BeatsConfig{Beat: "filebeat", Version: "7", Namespace: "ms-exchange"}

	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"namespace":"ms-exchange"`) {
		t.Fatalf("encoded source = %s, want beats namespace", encoded)
	}
	var decoded SourceConfig
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Beats != source.Beats {
		t.Fatalf("decoded beats = %+v, want %+v", decoded.Beats, source.Beats)
	}
}

func TestSourceConfigJSONRoundTripsRawCodecWithoutEncoding(t *testing.T) {
	source := testSource("raw", "tcp", 5000, 10)
	source.Raw = config.RawConfig{Codec: config.RawCodecJSONLines}

	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var decoded SourceConfig
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.Raw != source.Raw {
		t.Fatalf("decoded raw = %+v, want %+v (%s)", decoded.Raw, source.Raw, encoded)
	}
}

func TestConfigMarshalMatchesFrontendShape(t *testing.T) {
	cfg := Config{

		Duration: "forever",
		Repeat:   true,
		PlaceholderCache: config.PlaceholderCacheConfig{
			Mode: "unique",
		},
		Sources: []SourceConfig{
			{
				Name: "netflow",
				Type: "netflow",
				Receiver: ReceiverConfig{
					Host:      "10.10.10.5",
					Port:      2055,
					Transport: "udp",
				},
				Sender: SenderConfig{
					SourceIP: "10.20.30.40",
					Hostname: "epsgen",
				},
				Generation:  GenerationConfig{EPS: 100},
				SourceGroup: "network",
				NetFlow: config.NetFlowConfig{
					Version:          5,
					TemplateInterval: 20,
				},
			},
			{
				Name: "checkpoint-fw",
				Type: "syslog",
				Receiver: ReceiverConfig{
					Host:      "10.10.10.100",
					Port:      514,
					Transport: "udp",
				},
				Sender: SenderConfig{
					SourceIP: "10.20.30.40",
					Hostname: "epsgen",
				},
				Generation: GenerationConfig{
					EPS:      100,
					Template: TemplateConfig{Group: "checkpoint-fw"},
				},
				SourceGroup: "checkpoint-fw",
			},
		},
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if _, ok := got["tls"]; ok {
		t.Fatalf("empty tls should be omitted: %s", raw)
	}
	cache := got["placeholder_cache"].(map[string]any)
	if cache["mode"] != "unique" {
		t.Fatalf("placeholder_cache.mode = %#v, want unique", cache["mode"])
	}
	if _, ok := cache["pool_size"]; ok {
		t.Fatalf("zero placeholder_cache.pool_size should be omitted: %s", raw)
	}
	sources := got["sources"].([]any)
	netflow := sources[0].(map[string]any)
	if _, ok := netflow["http"]; ok {
		t.Fatalf("netflow source should not include inactive protocol blocks: %s", raw)
	}
	if _, ok := netflow["tls"]; ok {
		t.Fatalf("source should not include tls: %s", raw)
	}
	netflowGeneration := netflow["generation"].(map[string]any)
	if _, ok := netflowGeneration["template"]; ok {
		t.Fatalf("netflow generation.template should be omitted: %s", raw)
	}
	syslog := sources[1].(map[string]any)
	if _, ok := syslog["netflow"]; ok {
		t.Fatalf("syslog source should not include netflow: %s", raw)
	}
	syslogGeneration := syslog["generation"].(map[string]any)
	template := syslogGeneration["template"].(map[string]any)
	if template["group"] != "checkpoint-fw" {
		t.Fatalf("syslog template group = %#v, want checkpoint-fw", template["group"])
	}
}

func TestSourceConfigMarshalCompactsNetFlow(t *testing.T) {
	source := testSource("netflow", "udp", 2055, 100)
	source.Generation.Template = TemplateConfig{}
	source.NetFlow = config.NetFlowConfig{
		Version:          9,
		TemplateInterval: 20,
	}
	source.JDBC = config.JDBCConfig{Host: "should-not-be-saved"}
	source.HTTP = config.HTTPConfig{Path: "/should-not-be-saved"}
	source.Kafka = config.KafkaConfig{Broker: "should-not-be-saved"}
	source.SNMP = config.SNMPConfig{Community: "should-not-be-saved"}

	raw, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	for _, key := range []string{"jdbc", "http", "kafka", "snmp"} {
		if _, ok := got[key]; ok {
			t.Fatalf("unexpected %q in compact netflow source: %s", key, raw)
		}
	}
	generation, ok := got["generation"].(map[string]any)
	if !ok {
		t.Fatalf("generation missing or invalid: %s", raw)
	}
	if _, ok := generation["template"]; ok {
		t.Fatalf("empty generation.template should be omitted: %s", raw)
	}
	netflow, ok := got["netflow"].(map[string]any)
	if !ok {
		t.Fatalf("netflow missing or invalid: %s", raw)
	}
	if netflow["version"] != float64(9) || netflow["template_interval"] != float64(20) {
		t.Fatalf("netflow = %#v, want version/template interval", netflow)
	}
	if _, ok := netflow["records_per_packet"]; ok {
		t.Fatalf("records_per_packet should no longer be serialized: %s", raw)
	}
	if _, ok := netflow["engine_id"]; ok {
		t.Fatalf("zero netflow fields should be omitted: %s", raw)
	}
}

func TestSourceConfigMarshalDropsNetFlowFromSyslog(t *testing.T) {
	rawLegacy := []byte(`{
		"name":"checkpoint-fw",
		"type":"syslog",
		"http":{},
		"jdbc":{},
		"kafka":{"auth":{}},
		"snmp":{},
		"netflow":{"version":0,"records_per_packet":0,"template_interval":0},
		"receiver":{"host":"10.10.10.100","port":514,"transport":"udp"},
		"sender":{"src_ip":"10.20.30.40","hostname":"epsgen"},
		"generation":{"eps":100,"template":{"group":"checkpoint-fw"}},
		"source_group":"checkpoint-fw"
	}`)
	var source SourceConfig
	if err := json.Unmarshal(rawLegacy, &source); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if !isZeroNetFlowConfig(source.NetFlow) || !isZeroJDBCConfig(source.JDBC) || !isZeroHTTPConfig(source.HTTP) || !isZeroKafkaConfig(source.Kafka) || !isZeroSNMPConfig(source.SNMP) {
		t.Fatalf("unexpected protocol config after syslog parse: %+v", source)
	}
	raw, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal compact() error = %v", err)
	}
	for _, key := range []string{"jdbc", "http", "kafka", "snmp", "netflow"} {
		if _, ok := got[key]; ok {
			t.Fatalf("unexpected %q in compact syslog source: %s", key, raw)
		}
	}
	generation := got["generation"].(map[string]any)
	template := generation["template"].(map[string]any)
	if template["group"] != "checkpoint-fw" {
		t.Fatalf("template group = %#v, want checkpoint-fw", template["group"])
	}
}

func TestSourceConfigUnmarshalKeepsOnlyActiveProtocol(t *testing.T) {
	rawNoisy := []byte(`{
		"name":"netflow",
		"type":"netflow",
		"http":{"path":"/should-not-be-parsed"},
		"jdbc":{"host":"should-not-be-parsed"},
		"kafka":{"broker":"should-not-be-parsed"},
		"snmp":{"community":"should-not-be-parsed"},
		"netflow":{"version":10,"records_per_packet":8,"template_interval":20},
		"receiver":{"host":"10.10.10.10","port":2055,"transport":"udp"},
		"sender":{"src_ip":"10.20.30.40","hostname":"epsgen"},
		"generation":{"eps":100},
		"source_group":"network"
	}`)
	var source SourceConfig
	if err := json.Unmarshal(rawNoisy, &source); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if source.NetFlow.Version != 10 || source.NetFlow.TemplateInterval != 20 {
		t.Fatalf("netflow = %+v, want active config", source.NetFlow)
	}
	if !isZeroJDBCConfig(source.JDBC) || !isZeroHTTPConfig(source.HTTP) || !isZeroKafkaConfig(source.Kafka) || !isZeroSNMPConfig(source.SNMP) {
		t.Fatalf("unexpected inactive protocol config after netflow parse: %+v", source)
	}
}

func TestSourceConfigJSONRoundTripsSyslogFramingAndTLS(t *testing.T) {
	source := testSource("syslog", config.TransportTLS, 6514, 100)
	source.Syslog = config.SyslogConfig{Framing: config.SyslogFramingOctet}
	source.TLS = config.TLSConfig{Enabled: true, ServerName: "collector.local"}

	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if !strings.Contains(string(encoded), `"framing":"octet"`) {
		t.Fatalf("encoded source = %s, want syslog framing", encoded)
	}
	if !strings.Contains(string(encoded), `"server_name":"collector.local"`) {
		t.Fatalf("encoded source = %s, want tls settings", encoded)
	}
	var decoded SourceConfig
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if decoded.Syslog != source.Syslog || decoded.TLS != source.TLS {
		t.Fatalf("decoded = %+v / %+v, want %+v / %+v", decoded.Syslog, decoded.TLS, source.Syslog, source.TLS)
	}
}

func TestSourceConfigJSONRoundTripsUDPProtection(t *testing.T) {
	source := testSource("raw", config.TransportUDP, 5055, 100)
	source.Receiver.UDP = &config.UDPConfig{
		MaxPayloadBytes: 1400,
		OversizePolicy:  config.UDPOversizeTruncate,
	}

	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if !strings.Contains(string(encoded), `"udp":{"max_payload_bytes":1400,"oversize_policy":"truncate"}`) {
		t.Fatalf("encoded source = %s, want udp protection", encoded)
	}

	var decoded SourceConfig
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if decoded.Receiver.UDP == nil || *decoded.Receiver.UDP != *source.Receiver.UDP {
		t.Fatalf("decoded udp = %+v, want %+v", decoded.Receiver.UDP, source.Receiver.UDP)
	}
}

func TestSourceConfigMarshalDropsSyslogFramingFromOtherProtocols(t *testing.T) {
	source := testSource("raw", config.TransportTCP, 5055, 100)
	source.Syslog = config.SyslogConfig{Framing: config.SyslogFramingOctet}

	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), "framing") {
		t.Fatalf("encoded source = %s, want no syslog framing", encoded)
	}
}

func TestSourceConfigMarshalDropsUDPFromOtherProtocols(t *testing.T) {
	source := testSource("kafka", config.TransportTCP, 9092, 100)
	source.Receiver.UDP = &config.UDPConfig{
		MaxPayloadBytes: 1400,
		OversizePolicy:  config.UDPOversizeTruncate,
	}

	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), "max_payload_bytes") {
		t.Fatalf("encoded source = %s, want no udp protection", encoded)
	}
}

func TestSourceConfigMarshalDropsEmptyUDPBlock(t *testing.T) {
	source := testSource("raw", config.TransportUDP, 5055, 100)
	source.Receiver.UDP = &config.UDPConfig{}

	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), `"udp":`) {
		t.Fatalf("encoded source = %s, want no udp block", encoded)
	}
}

func TestSourceConfigRoundTripsNetFlowFlowFilters(t *testing.T) {
	source := testSource("netflow", "udp", 2055, 100)
	source.Generation.Template = TemplateConfig{}
	source.NetFlow = config.NetFlowConfig{
		Version:    5,
		SrcSubnets: []string{"10.20.0.0/16"},
		DstSubnets: []string{"192.0.2.10"},
		DstPorts:   []uint16{53, 443},
		Protocols:  []string{"udp"},
	}
	raw, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var got SourceConfig
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if strings.Join(got.NetFlow.SrcSubnets, ",") != "10.20.0.0/16" ||
		strings.Join(got.NetFlow.DstSubnets, ",") != "192.0.2.10" ||
		len(got.NetFlow.DstPorts) != 2 || got.NetFlow.DstPorts[1] != 443 ||
		strings.Join(got.NetFlow.Protocols, ",") != "udp" {
		t.Fatalf("netflow filters lost in round trip: %s -> %+v", raw, got.NetFlow)
	}
}

func TestSourceConfigRoundTripsFractionalEPS(t *testing.T) {
	var source SourceConfig
	if err := json.Unmarshal([]byte(`{"name":"slow","generation":{"eps":0.05}}`), &source); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got := SourceEPS(source); got != 0.05 {
		t.Fatalf("SourceEPS() = %g, want 0.05", got)
	}
	raw, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if !strings.Contains(string(raw), `"eps":0.05`) {
		t.Fatalf("Marshal() = %s, want fractional EPS", raw)
	}
}

func TestSourceConfigRoundTripsWire(t *testing.T) {
	source := testSource("wire", "tcp", 80, 10)
	source.Wire = config.WireConfig{Interface: "ens224", Dialect: "http", ClientSubnets: []string{"10.1.0.0/16"}, VLAN: 30, MSS: 1400}
	raw, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	var got SourceConfig
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if got.Wire.Interface != "ens224" || got.Wire.VLAN != 30 || got.Wire.MSS != 1400 || len(got.Wire.ClientSubnets) != 1 {
		t.Fatalf("wire lost in round trip: %s -> %+v", raw, got.Wire)
	}

	syslog := testSource("syslog", "udp", 514, 10)
	syslog.Wire = source.Wire
	raw, err = json.Marshal(syslog)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	if strings.Contains(string(raw), `"wire"`) {
		t.Fatalf("syslog source should not include wire: %s", raw)
	}
}

func TestSourceConfigJSONRoundTripsWireLoad(t *testing.T) {
	source := testSource("wireload", "wire", 0, 1000000)
	source.Receiver = ReceiverConfig{}
	source.Sender = SenderConfig{}
	source.WireLoad = config.WireLoadConfig{
		Interface: "ens224",
		Profile:   "imix",
		Flows:     64,
		SrcIP:     "10.0.0.1",
		DstIP:     "198.51.100.1",
		DstMAC:    "02:00:00:00:00:aa",
		VLAN:      100,
	}
	encoded, err := json.Marshal(source)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(encoded), `"wire_load"`) {
		t.Fatalf("encoded source = %s, want wire_load block", encoded)
	}
	var decoded SourceConfig
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if decoded.WireLoad != source.WireLoad {
		t.Fatalf("decoded wire_load = %+v, want %+v", decoded.WireLoad, source.WireLoad)
	}
}
