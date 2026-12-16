package protocol

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"

	"epsgen/internal/config"
)

func collectRawUDPFragments(t *testing.T, mtu int, payload []byte) [][]byte {
	t.Helper()
	var packets [][]byte
	err := writeRawUDPFragments(net.IPv4(10, 20, 30, 42).To4(), net.IPv4(10, 99, 0, 2).To4(), 40001, 514, 0x1234, mtu, payload, func(packet []byte) error {
		packets = append(packets, append([]byte(nil), packet...))
		return nil
	})
	if err != nil {
		t.Fatalf("writeRawUDPFragments() error = %v", err)
	}
	return packets
}

func reassembleRawUDP(t *testing.T, packets [][]byte, mtu int) []byte {
	t.Helper()
	var datagram []byte
	for index, packet := range packets {
		if len(packet) > mtu {
			t.Fatalf("packet %d is %d bytes, exceeds mtu %d", index, len(packet), mtu)
		}
		if got := binary.BigEndian.Uint16(packet[2:4]); int(got) != len(packet) {
			t.Fatalf("packet %d total length = %d, want %d", index, got, len(packet))
		}
		if got := binary.BigEndian.Uint16(packet[4:6]); got != 0x1234 {
			t.Fatalf("packet %d id = %#x, want 0x1234", index, got)
		}
		if ipChecksum(packet[:ipv4HeaderBytes]) != 0 {
			t.Fatalf("packet %d header checksum is invalid", index)
		}
		fragment := binary.BigEndian.Uint16(packet[6:8])
		if offset := int(fragment&0x1fff) * 8; offset != len(datagram) {
			t.Fatalf("packet %d offset = %d, want %d", index, offset, len(datagram))
		}
		last := index == len(packets)-1
		if more := fragment&ipv4MoreFragments != 0; more == last {
			t.Fatalf("packet %d more fragments = %v, want %v", index, more, !last)
		}
		if !last && (len(packet)-ipv4HeaderBytes)%8 != 0 {
			t.Fatalf("packet %d data is %d bytes, not a multiple of 8", index, len(packet)-ipv4HeaderBytes)
		}
		datagram = append(datagram, packet[ipv4HeaderBytes:]...)
	}
	return datagram
}

func TestRawUDPFragmentsSmallPayloadIsOnePacket(t *testing.T) {
	payload := []byte("short event\n")
	packets := collectRawUDPFragments(t, 1500, payload)
	if len(packets) != 1 {
		t.Fatalf("packets = %d, want 1", len(packets))
	}
	if fragment := binary.BigEndian.Uint16(packets[0][6:8]); fragment != 0 {
		t.Fatalf("fragment field = %#x, want 0", fragment)
	}
	datagram := reassembleRawUDP(t, packets, 1500)
	if got := binary.BigEndian.Uint16(datagram[4:6]); int(got) != len(payload)+udpHeaderBytes {
		t.Fatalf("udp length = %d, want %d", got, len(payload)+udpHeaderBytes)
	}
	if !bytes.Equal(datagram[udpHeaderBytes:], payload) {
		t.Fatalf("udp payload = %q, want %q", datagram[udpHeaderBytes:], payload)
	}
}

func TestRawUDPFragmentsSplitLargePayloadByMTU(t *testing.T) {
	for _, tc := range []struct {
		mtu     int
		size    int
		packets int
	}{
		{1500, 1472, 1},
		{1500, 1473, 2},
		{1500, 9000, 7},
		{1500, config.MaxUDPPayloadBytes, 45},
		{1400, 5000, 4},
		{576, 3000, 6},
	} {
		payload := []byte(strings.Repeat("0123456789abcdef", tc.size/16+1)[:tc.size])
		packets := collectRawUDPFragments(t, tc.mtu, payload)
		if len(packets) != tc.packets {
			t.Fatalf("mtu=%d size=%d packets = %d, want %d", tc.mtu, tc.size, len(packets), tc.packets)
		}
		datagram := reassembleRawUDP(t, packets, tc.mtu)
		if got := binary.BigEndian.Uint16(datagram[0:2]); got != 40001 {
			t.Fatalf("udp source port = %d, want 40001", got)
		}
		if got := binary.BigEndian.Uint16(datagram[4:6]); int(got) != tc.size+udpHeaderBytes {
			t.Fatalf("udp length = %d, want %d", got, tc.size+udpHeaderBytes)
		}
		if !bytes.Equal(datagram[udpHeaderBytes:], payload) {
			t.Fatalf("mtu=%d size=%d reassembled payload differs", tc.mtu, tc.size)
		}
	}
}

func TestRawUDPFragmentsRejectPayloadAboveProtocolMaximum(t *testing.T) {
	payload := make([]byte, config.MaxUDPPayloadBytes+1)
	err := writeRawUDPFragments(net.IPv4(10, 20, 30, 42).To4(), net.IPv4(10, 99, 0, 2).To4(), 40001, 514, 1, 1500, payload, func([]byte) error {
		t.Fatal("send must not be called")
		return nil
	})
	if err == nil {
		t.Fatal("writeRawUDPFragments() error = nil, want a size error")
	}
}
