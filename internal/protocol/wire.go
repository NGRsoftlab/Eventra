package protocol

import (
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"math/rand"
	"net"
	"strconv"
	"strings"
	"sync"

	"epsgen/internal/config"
)

const (
	wireIPTCPOverhead     = wireIPv4HeaderSize + wireTCPHeaderSize
	wireIPUDPOverhead     = wireIPv4HeaderSize + wireUDPHeaderSize
	wireEphemeralPortMin  = 49152
	wireEphemeralPortSpan = 16384
	wireDefaultClientNet  = "10.0.0.0/8"
	MaxWireVLAN           = 4094
	MaxWireClientSubnets  = 64
	MinWireMSS            = wireMinMSS
	MaxWireMSS            = 9216 - wireIPTCPOverhead
)

var wireDefaultGatewayMAC = [6]byte{0x02, 0x00, 0x00, 0x00, 0x00, 0x01}

type wireLink interface {
	wireFrameSink
	MTU() int
	Close() error
}

var openWireLink = openWirePacketLink

type WireSender struct {
	link    wireLink
	dialect string
	server  wireAddress
	clients []ipv4Range
	gateway [6]byte
	vlan    uint16
	mss     int
	maxMSS  int
	mtu     int

	mu  sync.Mutex
	rng *rand.Rand
}

func NewWireSender(target config.TargetConfig) (*WireSender, error) {
	return newWireSender(target, openWireLink)
}

func newWireSender(target config.TargetConfig, open func(name string) (wireLink, error)) (*WireSender, error) {
	cfg := target.Wire
	dialect := strings.ToLower(strings.TrimSpace(cfg.Dialect))
	if dialect == "" {
		dialect = config.WireDialectHTTP
	}
	if !config.IsWireDialect(dialect) {
		return nil, fmt.Errorf("wire: unsupported dialect %q", cfg.Dialect)
	}
	server, err := parseWireAddress(target.Target)
	if err != nil {
		return nil, fmt.Errorf("wire: server: %w", err)
	}
	if server.port == 0 {
		return nil, fmt.Errorf("wire: server %q has no port", target.Target)
	}
	subnets := cfg.ClientSubnets
	if len(subnets) == 0 {
		subnets = []string{wireDefaultClientNet}
	}
	if len(subnets) > MaxWireClientSubnets {
		return nil, fmt.Errorf("wire: at most %d client subnets allowed", MaxWireClientSubnets)
	}
	clients, err := parseSubnets("wire: client_subnets", subnets)
	if err != nil {
		return nil, err
	}
	gateway := wireDefaultGatewayMAC
	if value := strings.TrimSpace(cfg.GatewayMAC); value != "" {
		mac, err := net.ParseMAC(value)
		if err != nil || len(mac) != 6 {
			return nil, fmt.Errorf("wire: invalid gateway mac %q", value)
		}
		copy(gateway[:], mac)
	}
	if cfg.VLAN > MaxWireVLAN {
		return nil, fmt.Errorf("wire: vlan must be 0..%d", MaxWireVLAN)
	}
	sender := &WireSender{
		dialect: dialect,
		server:  server,
		clients: clients,
		gateway: gateway,
		vlan:    cfg.VLAN,
		rng:     rand.New(rand.NewSource(rand.Int63())),
	}
	if open == nil {
		return sender, nil
	}
	name := strings.TrimSpace(cfg.Interface)
	if name == "" {
		return nil, fmt.Errorf("wire: interface is required")
	}
	link, err := open(name)
	if err != nil {
		return nil, err
	}
	if err := sender.attach(link, cfg.MSS); err != nil {
		_ = link.Close()
		return nil, fmt.Errorf("%w for %s", err, name)
	}
	return sender, nil
}

func (s *WireSender) attach(link wireLink, mss int) error {
	limit := link.MTU() - wireIPTCPOverhead
	if mss == 0 {
		mss = min(limit, wireDefaultMSS)
	}
	if mss < wireMinMSS || mss > limit {
		return fmt.Errorf("wire: mss must be %d..%d (mtu %d)", wireMinMSS, limit, link.MTU())
	}
	s.link = link
	s.mss = mss
	s.maxMSS = limit
	s.mtu = link.MTU()
	return nil
}

func (s *WireSender) Send(ctx context.Context, payload []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	envelope, message, err := parseWireEnvelope(payload)
	if err != nil {
		return err
	}
	app := cmp.Or(envelope.app, s.dialect)
	if err := envelope.checkApp(app); err != nil {
		return err
	}
	proto, err := wireAppProto(app, envelope.proto)
	if err != nil {
		return err
	}
	server := s.server
	if envelope.app != "" && envelope.app != s.dialect && app != config.WireDialectRaw {
		server.port = uint16(config.WireDialectPort(app))
	}
	if envelope.server != nil {
		server.ip = envelope.server.ip
		if envelope.server.port != 0 {
			server.port = envelope.server.port
		}
	}
	if envelope.mss != 0 && envelope.mss > s.maxMSS {
		return fmt.Errorf("wire: @mss %d exceeds %d allowed by the mtu %d", envelope.mss, s.maxMSS, s.mtu)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	var client wireAddress
	if envelope.client != nil {
		client = *envelope.client
	} else {
		ip, _ := pickAddress(s.rng, s.clients)
		binary.BigEndian.PutUint32(client.ip[:], ip)
	}
	if client.port == 0 {
		client.port = uint16(wireEphemeralPortMin + s.rng.Intn(wireEphemeralPortSpan))
	}
	applyWireDialectFlow(app, envelope, &client, &server)
	dialogue, err := buildWireDialogue(app, proto, envelope, message, server, client, s.rng)
	if err != nil {
		return err
	}
	flow := wireFlow{
		client:    wireEndpoint{ip: client.ip, port: client.port},
		server:    wireEndpoint{ip: server.ip, port: server.port},
		gateway:   s.gateway,
		vlan:      s.vlan,
		mss:       cmp.Or(envelope.mss, s.mss),
		broadcast: app == config.WireDialectDHCP && envelope.dhcp.broadcastOn(),
	}
	envelope.apply(&flow)
	if err := s.writeFlow(flow, proto, dialogue.turns); err != nil {
		return err
	}
	for _, extra := range dialogue.extras {
		extraFlow := flow
		extraFlow.client = wireEndpoint{ip: client.ip, port: extra.client.port}
		extraFlow.server = wireEndpoint{ip: extra.server.ip, port: extra.server.port}
		extraFlow.broadcast = false
		if extraFlow.server.ip == ([4]byte{}) {
			extraFlow.server.ip = server.ip
		}
		envelope.apply(&extraFlow)
		if extra.client.port == 0 {
			extraFlow.client.port = uint16(wireEphemeralPortMin + s.rng.Intn(wireEphemeralPortSpan))
		}
		if err := s.writeFlow(extraFlow, extra.proto, extra.turns); err != nil {
			return err
		}
	}
	return nil
}

func (s *WireSender) writeFlow(flow wireFlow, proto string, turns []wireTurn) error {
	switch proto {
	case WireProtoICMP:
		if len(turns) == 0 {
			return nil
		}
		return writeWireICMP(s.link, flow, turns[0].data, s.mtu-wireIPv4HeaderSize-wireICMPHeaderSize, s.rng)
	case WireProtoUDP:
		return writeWireDatagrams(s.link, flow, turns, s.mtu-wireIPUDPOverhead, s.rng)
	}
	return writeWireSession(s.link, flow, turns, s.rng)
}

func applyWireDialectFlow(app string, envelope wireEnvelope, client, server *wireAddress) {
	switch app {
	case config.WireDialectDHCP:
		if envelope.client == nil || envelope.client.port == 0 {
			client.port = wireDHCPClientPort
		}
		if envelope.server == nil || envelope.server.port == 0 {
			server.port = wireDHCPServerPort
		}
	case config.WireDialectSNMP:
		if envelope.snmp.trapOn() && (envelope.server == nil || envelope.server.port == 0) {
			server.port = wireSNMPTrapPort
		}
	}
}

func (s *WireSender) Close() error {
	if s == nil || s.link == nil {
		return nil
	}
	err := s.link.Close()
	s.link = nil
	return err
}

func wireHostHeader(server wireAddress) string {
	host := net.IP(server.ip[:]).String()
	if server.port == 80 {
		return host
	}
	return net.JoinHostPort(host, strconv.Itoa(int(server.port)))
}

func checkWireInterface(name string, flags net.Flags, defaultRoutes map[string]bool) error {
	if flags&net.FlagLoopback != 0 {
		return fmt.Errorf("wire: %s is a loopback interface", name)
	}
	if flags&net.FlagUp == 0 {
		return fmt.Errorf("wire: interface %s is down", name)
	}
	if defaultRoutes[name] {
		return fmt.Errorf("wire: the default route goes through %s, use a dedicated interface", name)
	}
	return nil
}

func parseDefaultRoutes(table string) map[string]bool {
	routes := map[string]bool{}
	for _, line := range strings.Split(table, "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) >= 8 && fields[1] == "00000000" && fields[7] == "00000000" {
			routes[fields[0]] = true
		}
	}
	return routes
}
