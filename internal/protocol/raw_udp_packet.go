package protocol

import (
	"encoding/binary"
	"fmt"
	"net"

	"epsgen/internal/config"
)

const (
	ipv4HeaderBytes   = 20
	udpHeaderBytes    = 8
	ipv4MoreFragments = 0x2000
	ipv4ProtocolUDP   = 17
	defaultRawMTU     = 1500
	minRawMTU         = 68
)

func writeRawUDPFragments(src net.IP, dst net.IP, sourcePort int, destPort int, id uint16, mtu int, payload []byte, send func([]byte) error) error {
	if len(payload) > config.MaxUDPPayloadBytes {
		return fmt.Errorf("udp payload is %d bytes, exceeds the protocol maximum %d", len(payload), config.MaxUDPPayloadBytes)
	}
	if mtu < minRawMTU {
		mtu = defaultRawMTU
	}
	datagramBytes := udpHeaderBytes + len(payload)
	var udpHeader [udpHeaderBytes]byte
	binary.BigEndian.PutUint16(udpHeader[0:2], uint16(sourcePort))
	binary.BigEndian.PutUint16(udpHeader[2:4], uint16(destPort))
	binary.BigEndian.PutUint16(udpHeader[4:6], uint16(datagramBytes))

	chunk := (mtu - ipv4HeaderBytes) &^ 7
	count := (datagramBytes + chunk - 1) / chunk
	arena := make([]byte, count*ipv4HeaderBytes+datagramBytes)
	position := 0
	for offset := 0; offset < datagramBytes; offset += chunk {
		end := min(offset+chunk, datagramBytes)
		packet := arena[position : position+ipv4HeaderBytes+end-offset]
		position += len(packet)

		fragment := uint16(offset / 8)
		if end < datagramBytes {
			fragment |= ipv4MoreFragments
		}
		putIPv4Header(packet, src, dst, id, fragment)

		body := packet[ipv4HeaderBytes:]
		copied := 0
		if offset < udpHeaderBytes {
			copied = copy(body, udpHeader[offset:])
		}
		copy(body[copied:], payload[max(offset-udpHeaderBytes, 0):end-udpHeaderBytes])

		if err := send(packet); err != nil {
			return err
		}
	}
	return nil
}

func putIPv4Header(packet []byte, src net.IP, dst net.IP, id uint16, fragment uint16) {
	packet[0] = 0x45
	packet[1] = 0
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	binary.BigEndian.PutUint16(packet[4:6], id)
	binary.BigEndian.PutUint16(packet[6:8], fragment)
	packet[8] = 255
	packet[9] = ipv4ProtocolUDP
	packet[10] = 0
	packet[11] = 0
	copy(packet[12:16], src)
	copy(packet[16:20], dst)
	binary.BigEndian.PutUint16(packet[10:12], ipChecksum(packet[:ipv4HeaderBytes]))
}

func ipChecksum(header []byte) uint16 {
	sum := uint32(0)
	for i := 0; i+1 < len(header); i += 2 {
		sum += uint32(binary.BigEndian.Uint16(header[i : i+2]))
	}
	for sum > 0xffff {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}
