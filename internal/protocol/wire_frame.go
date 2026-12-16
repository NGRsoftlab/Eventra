package protocol

import "encoding/binary"

const (
	wireEthernetHeaderSize = 14
	wireVLANTagSize        = 4
	wireIPv4HeaderSize     = 20
	wireTCPHeaderSize      = 20
	wireUDPHeaderSize      = 8
	wireICMPHeaderSize     = 8
	wireMinFrameSize       = 60

	wireEtherTypeIPv4 = 0x0800
	wireEtherTypeVLAN = 0x8100

	wireIPProtoICMP = 1
	wireIPProtoTCP  = 6
	wireIPProtoUDP  = 17

	wireICMPEchoRequest = 8
	wireICMPEchoReply   = 0

	wireTCPFlagFIN = 0x01
	wireTCPFlagSYN = 0x02
	wireTCPFlagPSH = 0x08
	wireTCPFlagACK = 0x10
)

var (
	wireBroadcastMAC = [6]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	wireBroadcastIP  = [4]byte{255, 255, 255, 255}
)

type wireEndpoint struct {
	mac  [6]byte
	ip   [4]byte
	port uint16
}

type wireSegment struct {
	seq     uint32
	ack     uint32
	flags   uint8
	window  uint16
	ipID    uint16
	ttl     uint8
	tos     uint8
	options []byte
	payload []byte
}

func appendWireFrame(dst []byte, src, dstEnd wireEndpoint, vlan uint16, seg wireSegment) []byte {
	start := len(dst)
	tcpLen := wireTCPHeaderSize + len(seg.options) + len(seg.payload)
	dst = appendWireIPv4(dst, src, dstEnd, vlan, wireIPProtoTCP, seg.tos, seg.ttl, seg.ipID, tcpLen)

	tcpStart := len(dst)
	dst = binary.BigEndian.AppendUint16(dst, src.port)
	dst = binary.BigEndian.AppendUint16(dst, dstEnd.port)
	dst = binary.BigEndian.AppendUint32(dst, seg.seq)
	dst = binary.BigEndian.AppendUint32(dst, seg.ack)
	dst = append(dst, byte((wireTCPHeaderSize+len(seg.options))/4)<<4, seg.flags)
	dst = binary.BigEndian.AppendUint16(dst, seg.window)
	dst = append(dst, 0, 0, 0, 0)
	dst = append(dst, seg.options...)
	dst = append(dst, seg.payload...)
	pseudo := wirePseudoHeaderSum(src.ip, dstEnd.ip, wireIPProtoTCP, tcpLen)
	binary.BigEndian.PutUint16(dst[tcpStart+16:], wireChecksum(pseudo, dst[tcpStart:]))
	return padWireFrame(dst, start)
}

func appendWireDatagram(dst []byte, src, dstEnd wireEndpoint, vlan uint16, tos, ttl uint8, ipID uint16, payload []byte) []byte {
	start := len(dst)
	udpLen := wireUDPHeaderSize + len(payload)
	dst = appendWireIPv4(dst, src, dstEnd, vlan, wireIPProtoUDP, tos, ttl, ipID, udpLen)

	udpStart := len(dst)
	dst = binary.BigEndian.AppendUint16(dst, src.port)
	dst = binary.BigEndian.AppendUint16(dst, dstEnd.port)
	dst = binary.BigEndian.AppendUint16(dst, uint16(udpLen))
	dst = append(dst, 0, 0)
	dst = append(dst, payload...)
	pseudo := wirePseudoHeaderSum(src.ip, dstEnd.ip, wireIPProtoUDP, udpLen)
	sum := wireChecksum(pseudo, dst[udpStart:])
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(dst[udpStart+6:], sum)
	return padWireFrame(dst, start)
}

func appendWireICMPEcho(dst []byte, src, dstEnd wireEndpoint, vlan uint16, tos, ttl uint8, ipID uint16, typ, code uint8, id, seq uint16, payload []byte) []byte {
	start := len(dst)
	icmpLen := wireICMPHeaderSize + len(payload)
	dst = appendWireIPv4(dst, src, dstEnd, vlan, wireIPProtoICMP, tos, ttl, ipID, icmpLen)

	icmpStart := len(dst)
	dst = append(dst, typ, code, 0, 0)
	dst = binary.BigEndian.AppendUint16(dst, id)
	dst = binary.BigEndian.AppendUint16(dst, seq)
	dst = append(dst, payload...)
	binary.BigEndian.PutUint16(dst[icmpStart+2:], wireChecksum(0, dst[icmpStart:]))
	return padWireFrame(dst, start)
}

func appendWireIPv4(dst []byte, src, dstEnd wireEndpoint, vlan uint16, proto, tos, ttl uint8, ipID uint16, l4Len int) []byte {
	dst = append(dst, dstEnd.mac[:]...)
	dst = append(dst, src.mac[:]...)
	if vlan > 0 {
		dst = binary.BigEndian.AppendUint16(dst, wireEtherTypeVLAN)
		dst = binary.BigEndian.AppendUint16(dst, vlan&0x0fff)
	}
	dst = binary.BigEndian.AppendUint16(dst, wireEtherTypeIPv4)

	ipStart := len(dst)
	dst = append(dst, 0x45, tos)
	dst = binary.BigEndian.AppendUint16(dst, uint16(wireIPv4HeaderSize+l4Len))
	dst = binary.BigEndian.AppendUint16(dst, ipID)
	dst = binary.BigEndian.AppendUint16(dst, 0x4000)
	dst = append(dst, ttl, proto, 0, 0)
	dst = append(dst, src.ip[:]...)
	dst = append(dst, dstEnd.ip[:]...)
	binary.BigEndian.PutUint16(dst[ipStart+10:], wireChecksum(0, dst[ipStart:]))
	return dst
}

func padWireFrame(dst []byte, start int) []byte {
	for len(dst)-start < wireMinFrameSize {
		dst = append(dst, 0)
	}
	return dst
}

func wirePseudoHeaderSum(src, dst [4]byte, proto uint8, l4Len int) uint32 {
	sum := uint32(binary.BigEndian.Uint16(src[0:2])) + uint32(binary.BigEndian.Uint16(src[2:4]))
	sum += uint32(binary.BigEndian.Uint16(dst[0:2])) + uint32(binary.BigEndian.Uint16(dst[2:4]))
	return sum + uint32(proto) + uint32(l4Len)
}

func wireChecksum(sum uint32, data []byte) uint16 {
	for len(data) >= 2 {
		sum += uint32(binary.BigEndian.Uint16(data))
		data = data[2:]
	}
	if len(data) == 1 {
		sum += uint32(data[0]) << 8
	}
	for sum>>16 != 0 {
		sum = sum&0xffff + sum>>16
	}
	return ^uint16(sum)
}

func wireMSSOption(mss int) []byte {
	return []byte{2, 4, byte(mss >> 8), byte(mss)}
}

func wireClientMAC(ip [4]byte) [6]byte {
	return [6]byte{0x02, 0x00, ip[0], ip[1], ip[2], ip[3]}
}
