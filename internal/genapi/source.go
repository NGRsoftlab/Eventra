package genapi

import (
	"math"
	"strings"

	"epsgen/internal/config"
)

type LoadJobConfig struct {
	Duration         string                        `json:"duration"`
	Repeat           bool                          `json:"repeat"`
	PlaceholderCache config.PlaceholderCacheConfig `json:"placeholder_cache"`
	TLS              config.TLSConfig              `json:"tls"`
	Sources          []SourceConfig                `json:"sources"`
}

type SourceConfig struct {
	Name        string                `json:"name"`
	Type        string                `json:"type"`
	Receiver    ReceiverConfig        `json:"receiver"`
	Sender      SenderConfig          `json:"sender"`
	Generation  GenerationConfig      `json:"generation"`
	NetFlow     config.NetFlowConfig  `json:"netflow,omitempty"`
	Raw         config.RawConfig      `json:"raw,omitempty"`
	Syslog      config.SyslogConfig   `json:"syslog,omitempty"`
	TLS         config.TLSConfig      `json:"tls,omitempty"`
	JDBC        config.JDBCConfig     `json:"jdbc,omitempty"`
	HTTP        config.HTTPConfig     `json:"http,omitempty"`
	Kafka       config.KafkaConfig    `json:"kafka,omitempty"`
	SNMP        config.SNMPConfig     `json:"snmp,omitempty"`
	Beats       config.BeatsConfig    `json:"beats,omitempty"`
	Wire        config.WireConfig     `json:"wire,omitempty"`
	WireLoad    config.WireLoadConfig `json:"wire_load,omitempty"`
	SourceGroup string                `json:"source_group,omitempty"`
}

type ReceiverConfig struct {
	Host      string            `json:"host"`
	Port      int               `json:"port"`
	Transport string            `json:"transport"`
	UDP       *config.UDPConfig `json:"udp,omitempty"`
}

type SenderConfig struct {
	SourceIP   string `json:"src_ip,omitempty"`
	Hostname   string `json:"hostname,omitempty"`
	SourcePort int    `json:"source_port,omitempty"`
}

type GenerationConfig struct {
	EPS            float64        `json:"eps"`
	Template       TemplateConfig `json:"template,omitempty"`
	FieldOverrides map[string]any `json:"field_overrides,omitempty"`
}

type TemplateConfig struct {
	Group string `json:"group,omitempty"`
	Name  string `json:"name,omitempty"`
	Body  string `json:"body,omitempty"`
}

func SourceEPS(source SourceConfig) float64 {
	return source.Generation.EPS
}

func SetSourceEPS(source SourceConfig, eps float64) SourceConfig {
	source.Generation.EPS = eps
	return source
}

func SourceProtocol(source SourceConfig) string {
	return strings.TrimSpace(source.Type)
}

func SourceTemplateGroup(source SourceConfig) string {
	return strings.TrimSpace(source.Generation.Template.Group)
}

func SourceTemplateName(source SourceConfig) string {
	return strings.TrimSpace(source.Generation.Template.Name)
}

func SourceTemplateBody(source SourceConfig) string {
	return source.Generation.Template.Body
}

func SetSourceTemplateBody(source SourceConfig, body string) SourceConfig {
	source.Generation.Template.Body = body
	return source
}

func SourceKind(source SourceConfig) string {
	return firstNonEmpty(source.SourceGroup, source.Generation.Template.Group, source.Generation.Template.Name, source.Type)
}

func SourcesRate(sources []SourceConfig) float64 {
	total := 0.0
	for _, source := range sources {
		if eps := SourceEPS(source); eps > 0 {
			total += eps
		}
	}
	return total
}

func SourcesRateCeil(sources []SourceConfig) int {
	rate := SourcesRate(sources)
	if rate <= 0 {
		return 0
	}
	if rate >= float64(math.MaxInt) {
		return math.MaxInt
	}
	return int(math.Ceil(rate))
}

func SourcesHaveEPS(sources []SourceConfig) bool {
	return SourcesRate(sources) > 0
}

func PreviewSources(sources []SourceConfig) []SourceConfig {
	if !SourcesHaveEPS(sources) {
		return sources
	}
	active := make([]SourceConfig, 0, len(sources))
	for _, source := range sources {
		if SourceEPS(source) > 0 {
			active = append(active, source)
		}
	}
	return active
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func isZeroReceiverConfig(receiver ReceiverConfig) bool {
	return receiver.Host == "" && receiver.Port == 0 && receiver.Transport == "" && receiver.UDP == nil
}

func udpConfigForProtocol(protocolName string, udp *config.UDPConfig) *config.UDPConfig {
	if udp == nil || udp.IsZero() {
		return nil
	}
	if protocolName != "syslog" && protocolName != "raw" {
		return nil
	}
	return udp
}

func isZeroSenderConfig(sender SenderConfig) bool {
	return sender.SourceIP == "" && sender.Hostname == "" && sender.SourcePort == 0
}

func isZeroTemplateConfig(template TemplateConfig) bool {
	return template.Group == "" && template.Name == "" && template.Body == ""
}

func isZeroNetFlowConfig(netflow config.NetFlowConfig) bool {
	return netflow.Version == 0 &&
		netflow.EngineType == 0 &&
		netflow.EngineID == 0 &&
		netflow.SamplingInterval == 0 &&
		netflow.TemplateID == 0 &&
		netflow.TemplateInterval == 0 &&
		!netflow.HasFlowFilters()
}

func isZeroJDBCConfig(jdbc config.JDBCConfig) bool {
	return jdbc == config.JDBCConfig{}
}

func isZeroRawConfig(raw config.RawConfig) bool {
	return raw == config.RawConfig{}
}

func isZeroSyslogConfig(syslog config.SyslogConfig) bool {
	return syslog.IsZero()
}

func isZeroHTTPConfig(httpCfg config.HTTPConfig) bool {
	return httpCfg.Scheme == "" &&
		httpCfg.Method == "" &&
		httpCfg.Path == "" &&
		len(httpCfg.Query) == 0 &&
		len(httpCfg.Headers) == 0 &&
		!httpCfg.FollowRedirects &&
		!httpCfg.InsecureSkipVerify &&
		httpCfg.TimeoutMS == 0
}

func isZeroKafkaConfig(kafka config.KafkaConfig) bool {
	return kafka == config.KafkaConfig{}
}

func isZeroSNMPConfig(snmp config.SNMPConfig) bool {
	return snmp == config.SNMPConfig{}
}

func isZeroBeatsConfig(beats config.BeatsConfig) bool {
	return beats == config.BeatsConfig{}
}
