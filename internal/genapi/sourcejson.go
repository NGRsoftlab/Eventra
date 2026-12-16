package genapi

import (
	"encoding/json"
	"strings"

	"epsgen/internal/config"
)

type sourceConfigJSON struct {
	Name        string                 `json:"name,omitempty"`
	Type        string                 `json:"type,omitempty"`
	Receiver    *ReceiverConfig        `json:"receiver,omitempty"`
	Sender      *SenderConfig          `json:"sender,omitempty"`
	Generation  *generationConfigJSON  `json:"generation,omitempty"`
	NetFlow     *netFlowConfigJSON     `json:"netflow,omitempty"`
	Raw         *config.RawConfig      `json:"raw,omitempty"`
	Syslog      *config.SyslogConfig   `json:"syslog,omitempty"`
	TLS         *config.TLSConfig      `json:"tls,omitempty"`
	JDBC        *config.JDBCConfig     `json:"jdbc,omitempty"`
	HTTP        *config.HTTPConfig     `json:"http,omitempty"`
	Kafka       *config.KafkaConfig    `json:"kafka,omitempty"`
	SNMP        *config.SNMPConfig     `json:"snmp,omitempty"`
	Beats       *config.BeatsConfig    `json:"beats,omitempty"`
	Wire        *config.WireConfig     `json:"wire,omitempty"`
	WireLoad    *config.WireLoadConfig `json:"wire_load,omitempty"`
	SourceGroup string                 `json:"source_group,omitempty"`
}

type generationConfigJSON struct {
	EPS            float64         `json:"eps,omitempty"`
	Template       *TemplateConfig `json:"template,omitempty"`
	FieldOverrides map[string]any  `json:"field_overrides,omitempty"`
}

type netFlowConfigJSON struct {
	Version          int      `json:"version,omitempty"`
	EngineType       uint8    `json:"engine_type,omitempty"`
	EngineID         uint8    `json:"engine_id,omitempty"`
	SamplingInterval uint16   `json:"sampling_interval,omitempty"`
	TemplateID       uint16   `json:"template_id,omitempty"`
	TemplateInterval int      `json:"template_interval,omitempty"`
	SrcSubnets       []string `json:"src_subnets,omitempty"`
	DstSubnets       []string `json:"dst_subnets,omitempty"`
	DstPorts         []uint16 `json:"dst_ports,omitempty"`
	Protocols        []string `json:"protocols,omitempty"`
}

func (source SourceConfig) MarshalJSON() ([]byte, error) {
	protocolName := strings.TrimSpace(strings.ToLower(source.Type))
	wire := sourceConfigJSON{
		Name:        source.Name,
		Type:        source.Type,
		SourceGroup: source.SourceGroup,
	}
	receiver := source.Receiver
	receiver.UDP = udpConfigForProtocol(protocolName, receiver.UDP)
	if !isZeroReceiverConfig(receiver) {
		wire.Receiver = &receiver
	}
	if !isZeroSenderConfig(source.Sender) {
		sender := source.Sender
		wire.Sender = &sender
	}
	if generation := compactGenerationConfig(source.Generation); generation != nil {
		wire.Generation = generation
	}
	if !source.TLS.IsZero() {
		tlsCfg := source.TLS
		wire.TLS = &tlsCfg
	}
	switch protocolName {
	case "netflow":
		if netflow := compactNetFlowConfig(source.NetFlow); netflow != nil {
			wire.NetFlow = netflow
		}
	case "syslog":
		if !isZeroSyslogConfig(source.Syslog) {
			syslog := source.Syslog
			wire.Syslog = &syslog
		}
	case "raw":
		if !isZeroRawConfig(source.Raw) {
			raw := source.Raw
			wire.Raw = &raw
		}
	case "jdbc":
		if !isZeroJDBCConfig(source.JDBC) {
			jdbc := source.JDBC
			wire.JDBC = &jdbc
		}
	case "http":
		if !isZeroHTTPConfig(source.HTTP) {
			httpCfg := source.HTTP
			wire.HTTP = &httpCfg
		}
	case "kafka":
		if !isZeroKafkaConfig(source.Kafka) {
			kafka := source.Kafka
			wire.Kafka = &kafka
		}
	case "snmptrap":
		if !isZeroSNMPConfig(source.SNMP) {
			snmp := source.SNMP
			wire.SNMP = &snmp
		}
	case "beats":
		if !isZeroBeatsConfig(source.Beats) {
			beats := source.Beats
			wire.Beats = &beats
		}
	case "wire":
		if !source.Wire.IsZero() {
			session := source.Wire
			wire.Wire = &session
		}
	case "wireload":
		if !source.WireLoad.IsZero() {
			load := source.WireLoad
			wire.WireLoad = &load
		}
	}
	return json.Marshal(wire)
}

func (source *SourceConfig) UnmarshalJSON(raw []byte) error {
	var wire sourceConfigJSON
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	*source = SourceConfig{
		Name:        wire.Name,
		Type:        wire.Type,
		SourceGroup: wire.SourceGroup,
	}
	if wire.Receiver != nil {
		source.Receiver = *wire.Receiver
	}
	if wire.Sender != nil {
		source.Sender = *wire.Sender
	}
	if wire.Generation != nil {
		source.Generation = generationConfigFromJSON(*wire.Generation)
	}
	if wire.TLS != nil {
		source.TLS = *wire.TLS
	}
	switch strings.TrimSpace(strings.ToLower(source.Type)) {
	case "netflow":
		if wire.NetFlow != nil {
			source.NetFlow = netFlowConfigFromJSON(*wire.NetFlow)
		}
	case "syslog":
		if wire.Syslog != nil {
			source.Syslog = *wire.Syslog
		}
	case "raw":
		if wire.Raw != nil {
			source.Raw = *wire.Raw
		}
	case "jdbc":
		if wire.JDBC != nil {
			source.JDBC = *wire.JDBC
		}
	case "http":
		if wire.HTTP != nil {
			source.HTTP = *wire.HTTP
		}
	case "kafka":
		if wire.Kafka != nil {
			source.Kafka = *wire.Kafka
		}
	case "snmptrap":
		if wire.SNMP != nil {
			source.SNMP = *wire.SNMP
		}
	case "beats":
		if wire.Beats != nil {
			source.Beats = *wire.Beats
		}
	case "wire":
		if wire.Wire != nil {
			source.Wire = *wire.Wire
		}
	case "wireload":
		if wire.WireLoad != nil {
			source.WireLoad = *wire.WireLoad
		}
	}
	return nil
}

func compactGenerationConfig(generation GenerationConfig) *generationConfigJSON {
	if generation.EPS == 0 && isZeroTemplateConfig(generation.Template) && len(generation.FieldOverrides) == 0 {
		return nil
	}
	wire := &generationConfigJSON{
		EPS:            generation.EPS,
		FieldOverrides: generation.FieldOverrides,
	}
	if !isZeroTemplateConfig(generation.Template) {
		template := generation.Template
		wire.Template = &template
	}
	return wire
}

func generationConfigFromJSON(wire generationConfigJSON) GenerationConfig {
	generation := GenerationConfig{
		EPS:            wire.EPS,
		FieldOverrides: wire.FieldOverrides,
	}
	if wire.Template != nil {
		generation.Template = *wire.Template
	}
	return generation
}

func compactNetFlowConfig(netflow config.NetFlowConfig) *netFlowConfigJSON {
	if isZeroNetFlowConfig(netflow) {
		return nil
	}
	return &netFlowConfigJSON{
		Version:          netflow.Version,
		EngineType:       netflow.EngineType,
		EngineID:         netflow.EngineID,
		SamplingInterval: netflow.SamplingInterval,
		TemplateID:       netflow.TemplateID,
		TemplateInterval: netflow.TemplateInterval,
		SrcSubnets:       netflow.SrcSubnets,
		DstSubnets:       netflow.DstSubnets,
		DstPorts:         netflow.DstPorts,
		Protocols:        netflow.Protocols,
	}
}

func netFlowConfigFromJSON(wire netFlowConfigJSON) config.NetFlowConfig {
	return config.NetFlowConfig{
		Version:          wire.Version,
		EngineType:       wire.EngineType,
		EngineID:         wire.EngineID,
		SamplingInterval: wire.SamplingInterval,
		TemplateID:       wire.TemplateID,
		TemplateInterval: wire.TemplateInterval,
		SrcSubnets:       wire.SrcSubnets,
		DstSubnets:       wire.DstSubnets,
		DstPorts:         wire.DstPorts,
		Protocols:        wire.Protocols,
	}
}
