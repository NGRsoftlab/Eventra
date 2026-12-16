package correlation

import (
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"unicode/utf8"

	"epsgen/internal/domain"
	domaintemplate "epsgen/internal/domain/template"
	"epsgen/internal/protocol"
	"epsgen/internal/render"
)

const (
	KindSIEM    = "siem"
	KindTraffic = "traffic"

	ProtocolWire = "wire"

	MaxSessionAddressLength = 200
)

var (
	ErrKindInvalid      = domain.Invalid("kind must be %q or %q", KindSIEM, KindTraffic)
	ErrTrafficTarget    = domain.Invalid("traffic scenario sends wire sessions only")
	ErrTrafficExecutor  = domain.Invalid("traffic scenario runs on an external generator: choose it and its mirror interface")
	ErrTargetWire       = domain.Invalid("wire sessions belong to traffic scenarios")
	ErrSessionForbidden = domain.Invalid("session parameters apply to traffic scenarios only")
	ErrNotTraffic       = domain.Invalid("pcap export is available for traffic scenarios only")
)

type Session struct {
	Client     string
	Server     string
	VLAN       uint16
	MSS        int
	GatewayMAC string
}

func (s Scenario) TemplateKind() string {
	if s.Kind == KindTraffic {
		return domaintemplate.KindTraffic
	}
	return domaintemplate.KindEvent
}

func (s Scenario) Runnable() error {
	if s.Kind == KindTraffic && (s.ExecutorHostID == 0 || strings.TrimSpace(s.Target.Wire.Interface) == "") {
		return ErrTrafficExecutor
	}
	return nil
}

func (s Session) IsZero() bool {
	return s.Client == "" && s.Server == "" && s.VLAN == 0 && s.MSS == 0 && s.GatewayMAC == ""
}

func NormalizeKind(kind string) (string, error) {
	switch kind = strings.ToLower(strings.TrimSpace(kind)); kind {
	case "", KindSIEM:
		return KindSIEM, nil
	case KindTraffic:
		return KindTraffic, nil
	}
	return "", ErrKindInvalid
}

func normalizeSession(label string, session Session) (Session, error) {
	session.Client = strings.TrimSpace(session.Client)
	session.Server = strings.TrimSpace(session.Server)
	session.GatewayMAC = strings.TrimSpace(session.GatewayMAC)
	for field, value := range map[string]string{"client": session.Client, "server": session.Server} {
		if utf8.RuneCountInString(value) > MaxSessionAddressLength || strings.ContainsAny(value, "\r\n") {
			return Session{}, domain.Invalid("%s.session.%s must be one line of at most %d characters", label, field, MaxSessionAddressLength)
		}
	}
	if session.VLAN > protocol.MaxWireVLAN {
		return Session{}, domain.Invalid("%s.session.vlan must be 0..%d", label, protocol.MaxWireVLAN)
	}
	if session.MSS != 0 && (session.MSS < protocol.MinWireMSS || session.MSS > protocol.MaxWireMSS) {
		return Session{}, domain.Invalid("%s.session.mss must be 0 or %d..%d", label, protocol.MinWireMSS, protocol.MaxWireMSS)
	}
	if session.GatewayMAC != "" {
		mac, err := net.ParseMAC(session.GatewayMAC)
		if err != nil || len(mac) != 6 {
			return Session{}, domain.Invalid("%s.session.gateway_mac: invalid mac %q", label, session.GatewayMAC)
		}
		session.GatewayMAC = mac.String()
	}
	return session, nil
}

func (s Session) envelope(overrides map[string]any, rng *rand.Rand) string {
	var lines strings.Builder
	if s.Client != "" {
		lines.WriteString("@client: " + render.New(rng.Int64(), overrides).Render(s.Client) + "\n")
	}
	if s.Server != "" {
		lines.WriteString("@server: " + render.New(rng.Int64(), overrides).Render(s.Server) + "\n")
	}
	if s.GatewayMAC != "" {
		lines.WriteString("@server-mac: " + s.GatewayMAC + "\n")
	}
	if s.VLAN != 0 {
		lines.WriteString("@vlan: " + strconv.Itoa(int(s.VLAN)) + "\n")
	}
	if s.MSS != 0 {
		lines.WriteString("@mss: " + strconv.Itoa(s.MSS) + "\n")
	}
	return lines.String()
}
