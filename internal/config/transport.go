package config

import "strings"

const (
	TransportUDP = "udp"
	TransportTCP = "tcp"
	TransportTLS = "tls"
)

const (
	SyslogFramingLF    = "lf"
	SyslogFramingOctet = "octet"
)

const (
	BeatsCodecJSON  = "json"
	BeatsCodecPlain = "plain"
)

const RawCodecJSONLines = "json_lines"

func NormalizeTransport(transport string) string {
	return strings.TrimSpace(strings.ToLower(transport))
}

func IsTLSTransport(transport string) bool {
	return NormalizeTransport(transport) == TransportTLS
}

func IsStreamTransport(transport string) bool {
	switch NormalizeTransport(transport) {
	case TransportTCP, TransportTLS:
		return true
	default:
		return false
	}
}
