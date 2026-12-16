package protocol

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"strconv"
	"strings"
)

const (
	wireDHCPClientPort = 68
	wireDHCPServerPort = 67
	wireDHCPMagic      = 0x63825363
	wireDHCPMinSize    = 300
	wireDHCPOpRequest  = 1
	wireDHCPOpReply    = 2
	wireDHCPBroadcast  = 0x8000

	wireDHCPDiscover = 1
	wireDHCPOffer    = 2
	wireDHCPRequest  = 3
	wireDHCPAck      = 5

	wireDHCPOptSubnetMask = 1
	wireDHCPOptRouter     = 3
	wireDHCPOptDNS        = 6
	wireDHCPOptHostName   = 12
	wireDHCPOptRequested  = 50
	wireDHCPOptLease      = 51
	wireDHCPOptMessage    = 53
	wireDHCPOptServerID   = 54
	wireDHCPOptPRL        = 55
	wireDHCPOptVendor     = 60
	wireDHCPOptClientID   = 61
	wireDHCPOptEnd        = 255

	wireDHCPLeaseSeconds  = 86400
	wireDHCPDefaultVendor = "MSFT 5.0"
	wireDHCPDefaultHost   = "epsgen-pc"
	wireDHCPDefaultPRL    = "1,3,6,15,119,252"
	wireDHCPMaxText       = 64
)

var (
	wireDHCPDefaultOffer  = [4]byte{192, 168, 1, 24}
	wireDHCPDefaultDNS    = [4]byte{192, 168, 1, 1}
	wireDHCPDefaultSubnet = [4]byte{255, 255, 255, 0}
)

type wireDHCPKeys struct {
	mode        string
	hostname    string
	vendor      string
	fingerprint []byte
	offered     [4]byte
	dns         [4]byte
	router      [4]byte
	broadcast   *bool
}

func (k *wireDHCPKeys) set(key, value string) error {
	switch key {
	case "dhcp.mode":
		switch strings.ToLower(value) {
		case "discover", "request":
			k.mode = strings.ToLower(value)
		default:
			return fmt.Errorf("wire: @dhcp.mode must be discover or request, got %q", value)
		}
	case "dhcp.hostname", "dhcp.vendor":
		if value == "" || len(value) > wireDHCPMaxText {
			return fmt.Errorf("wire: @%s must be 1..%d characters, got %q", key, wireDHCPMaxText, value)
		}
		if key == "dhcp.hostname" {
			k.hostname = value
		} else {
			k.vendor = value
		}
	case "dhcp.fingerprint":
		fingerprint, err := parseWireDHCPFingerprint(value)
		if err != nil {
			return fmt.Errorf("wire: @dhcp.fingerprint: %w", err)
		}
		k.fingerprint = fingerprint
	case "dhcp.offered", "dhcp.dns", "dhcp.router":
		ip, err := parseWireDHCPIPv4(value)
		if err != nil {
			return fmt.Errorf("wire: @%s: %w", key, err)
		}
		switch key {
		case "dhcp.offered":
			k.offered = ip
		case "dhcp.dns":
			k.dns = ip
		default:
			k.router = ip
		}
	case "dhcp.broadcast":
		flag, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @dhcp.broadcast: %w", err)
		}
		k.broadcast = &flag
	default:
		return fmt.Errorf("wire: @%s is unknown", key)
	}
	return nil
}

func (k wireDHCPKeys) used() bool {
	return k.mode != "" || k.hostname != "" || k.vendor != "" || k.fingerprint != nil ||
		k.offered != ([4]byte{}) || k.dns != ([4]byte{}) || k.router != ([4]byte{}) || k.broadcast != nil
}

func (k wireDHCPKeys) broadcastOn() bool {
	if k.broadcast != nil {
		return *k.broadcast
	}
	return true
}

func wireDHCPTurns(envelope wireEnvelope, message []byte, server, client wireAddress, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, errors.New("wire: @app dhcp builds the exchange from @dhcp.* keys, the body after the envelope must be empty")
	}
	keys := envelope.dhcp
	chaddr := wireClientMAC(client.ip)
	if envelope.clientMAC != nil {
		chaddr = *envelope.clientMAC
	}
	host := cmp.Or(keys.hostname, wireDHCPDefaultHost)
	vendor := cmp.Or(keys.vendor, wireDHCPDefaultVendor)
	offered := cmp.Or(keys.offered, wireDHCPDefaultOffer)
	dns := cmp.Or(keys.dns, wireDHCPDefaultDNS)
	router := cmp.Or(keys.router, dns)
	mask := wireDHCPDefaultSubnet
	fingerprint := keys.fingerprint
	if fingerprint == nil {
		fingerprint, _ = parseWireDHCPFingerprint(wireDHCPDefaultPRL)
	}
	serverID := server.ip
	clientID := append([]byte{1}, chaddr[:]...)
	xid := r.Uint32()

	discover := wireDHCPRequestOptions(wireDHCPDiscover, host, vendor, fingerprint, clientID, nil, nil)
	offer := wireDHCPReplyOptions(wireDHCPOffer, serverID, offered, mask, router, dns)
	request := wireDHCPRequestOptions(wireDHCPRequest, host, vendor, fingerprint, clientID, &offered, &serverID)
	ack := wireDHCPReplyOptions(wireDHCPAck, serverID, offered, mask, router, dns)

	if keys.mode == "request" {
		renew := wireDHCPRequestOptions(wireDHCPRequest, host, vendor, fingerprint, clientID, &offered, &serverID)
		return []wireTurn{
			{fromClient: true, data: wireDHCPPacket(wireDHCPOpRequest, xid, offered, [4]byte{}, [4]byte{}, chaddr, renew)},
			{data: wireDHCPPacket(wireDHCPOpReply, xid, [4]byte{}, offered, serverID, chaddr, ack)},
		}, nil
	}
	return []wireTurn{
		{fromClient: true, data: wireDHCPPacket(wireDHCPOpRequest, xid, [4]byte{}, [4]byte{}, [4]byte{}, chaddr, discover)},
		{data: wireDHCPPacket(wireDHCPOpReply, xid, [4]byte{}, offered, serverID, chaddr, offer)},
		{fromClient: true, data: wireDHCPPacket(wireDHCPOpRequest, xid, [4]byte{}, [4]byte{}, [4]byte{}, chaddr, request)},
		{data: wireDHCPPacket(wireDHCPOpReply, xid, [4]byte{}, offered, serverID, chaddr, ack)},
	}, nil
}

func wireDHCPRequestOptions(kind byte, host, vendor string, fingerprint, clientID []byte, requested, serverID *[4]byte) []byte {
	options := wireDHCPOption(wireDHCPOptMessage, []byte{kind})
	options = append(options, wireDHCPOption(wireDHCPOptHostName, []byte(host))...)
	options = append(options, wireDHCPOption(wireDHCPOptVendor, []byte(vendor))...)
	options = append(options, wireDHCPOption(wireDHCPOptPRL, fingerprint)...)
	options = append(options, wireDHCPOption(wireDHCPOptClientID, clientID)...)
	if requested != nil {
		options = append(options, wireDHCPOption(wireDHCPOptRequested, requested[:])...)
	}
	if serverID != nil {
		options = append(options, wireDHCPOption(wireDHCPOptServerID, serverID[:])...)
	}
	return append(options, wireDHCPOptEnd)
}

func wireDHCPReplyOptions(kind byte, serverID, offered, mask, router, dns [4]byte) []byte {
	options := wireDHCPOption(wireDHCPOptMessage, []byte{kind})
	options = append(options, wireDHCPOption(wireDHCPOptServerID, serverID[:])...)
	options = append(options, wireDHCPOption(wireDHCPOptLease, wireDHCPSeconds(wireDHCPLeaseSeconds))...)
	options = append(options, wireDHCPOption(wireDHCPOptSubnetMask, mask[:])...)
	options = append(options, wireDHCPOption(wireDHCPOptRouter, router[:])...)
	options = append(options, wireDHCPOption(wireDHCPOptDNS, dns[:])...)
	return append(options, wireDHCPOptEnd)
}

func wireDHCPOption(kind byte, value []byte) []byte {
	return append([]byte{kind, byte(len(value))}, value...)
}

func wireDHCPSeconds(value uint32) []byte {
	return binary.BigEndian.AppendUint32(nil, value)
}

func wireDHCPPacket(op byte, xid uint32, ciaddr, yiaddr, siaddr [4]byte, chaddr [6]byte, options []byte) []byte {
	packet := []byte{op, 1, 6, 0}
	packet = binary.BigEndian.AppendUint32(packet, xid)
	packet = binary.BigEndian.AppendUint16(packet, 0)
	packet = binary.BigEndian.AppendUint16(packet, wireDHCPBroadcast)
	packet = append(packet, ciaddr[:]...)
	packet = append(packet, yiaddr[:]...)
	packet = append(packet, siaddr[:]...)
	packet = append(packet, 0, 0, 0, 0)
	packet = append(packet, chaddr[:]...)
	packet = append(packet, make([]byte, 10)...)
	packet = append(packet, make([]byte, 64)...)
	packet = append(packet, make([]byte, 128)...)
	packet = binary.BigEndian.AppendUint32(packet, wireDHCPMagic)
	packet = append(packet, options...)
	if len(packet) < wireDHCPMinSize {
		packet = append(packet, make([]byte, wireDHCPMinSize-len(packet))...)
	}
	return packet
}

func parseWireDHCPIPv4(value string) ([4]byte, error) {
	ip := net.ParseIP(strings.TrimSpace(value)).To4()
	if ip == nil {
		return [4]byte{}, fmt.Errorf("want an IPv4 address, got %q", value)
	}
	var address [4]byte
	copy(address[:], ip)
	return address, nil
}

func parseWireDHCPFingerprint(value string) ([]byte, error) {
	var fingerprint []byte
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		number, err := strconv.ParseUint(item, 10, 8)
		if err != nil || number == 0 || number == 255 {
			return nil, fmt.Errorf("want option numbers 1..254, got %q", item)
		}
		fingerprint = append(fingerprint, byte(number))
	}
	if len(fingerprint) == 0 || len(fingerprint) > 64 {
		return nil, errors.New("want 1..64 option numbers")
	}
	return fingerprint, nil
}
