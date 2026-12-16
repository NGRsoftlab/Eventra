package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

const (
	wireNGSectionHeader  = 0x0a0d0d0a
	wireNGInterface      = 0x00000001
	wireNGPacket         = 0x00000002
	wireNGSimplePacket   = 0x00000003
	wireNGEnhancedPacket = 0x00000006
	wireNGByteOrderMagic = 0x1a2b3c4d
	wireNGOptionTSResol  = 9
	wireImportMaxPacket  = 1 << 18

	wireLinkNull     = 0
	wireLinkEthernet = 1
	wireLinkRawBSD   = 12
	wireLinkRawAlt   = 14
	wireLinkRaw      = 101
	wireLinkLoop     = 108
	wireLinkSLL      = 113
	wireLinkIPv4     = 228
	wireLinkSLL2     = 276
)

var ErrWireCaptureFormat = errors.New("not a pcap or pcapng capture")

type wireImportPacket struct {
	link   uint32
	at     time.Time
	data   []byte
	length int
}

func readWireCaptureFile(data []byte, visit func(wireImportPacket)) error {
	if len(data) < 12 {
		return ErrWireCaptureFormat
	}
	if binary.LittleEndian.Uint32(data) == wireNGSectionHeader {
		return readWirePCAPNG(data, visit)
	}
	return readWireLegacyPCAP(data, visit)
}

func readWireLegacyPCAP(data []byte, visit func(wireImportPacket)) error {
	if len(data) < wirePCAPHeaderSize {
		return ErrWireCaptureFormat
	}
	var order binary.ByteOrder
	var nanos bool
	for _, candidate := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		switch candidate.Uint32(data) {
		case wirePCAPMagic:
			order = candidate
		case 0xa1b23c4d:
			order, nanos = candidate, true
		}
		if order != nil {
			break
		}
	}
	if order == nil {
		return ErrWireCaptureFormat
	}
	link := order.Uint32(data[20:24]) & 0xffff
	rest := data[wirePCAPHeaderSize:]
	for len(rest) >= wirePCAPRecordSize {
		seconds, fraction := order.Uint32(rest[0:4]), order.Uint32(rest[4:8])
		captured, length := order.Uint32(rest[8:12]), order.Uint32(rest[12:16])
		if captured > wireImportMaxPacket {
			return fmt.Errorf("pcap record of %d bytes is too large", captured)
		}
		rest = rest[wirePCAPRecordSize:]
		if int(captured) > len(rest) {
			break
		}
		nanosecond := int64(fraction) * 1000
		if nanos {
			nanosecond = int64(fraction)
		}
		visit(wireImportPacket{
			link:   link,
			at:     time.Unix(int64(seconds), nanosecond),
			data:   rest[:captured],
			length: int(max(length, captured)),
		})
		rest = rest[captured:]
	}
	return nil
}

type wireNGInterfaceInfo struct {
	link    uint32
	snapLen uint32
	units   uint64
}

func readWirePCAPNG(data []byte, visit func(wireImportPacket)) error {
	var order binary.ByteOrder
	var interfaces []wireNGInterfaceInfo
	for len(data) >= 12 {
		if binary.LittleEndian.Uint32(data) == wireNGSectionHeader {
			switch {
			case binary.LittleEndian.Uint32(data[8:12]) == wireNGByteOrderMagic:
				order = binary.LittleEndian
			case binary.BigEndian.Uint32(data[8:12]) == wireNGByteOrderMagic:
				order = binary.BigEndian
			default:
				return ErrWireCaptureFormat
			}
			interfaces = nil
		}
		if order == nil {
			return ErrWireCaptureFormat
		}
		kind, size := order.Uint32(data[0:4]), order.Uint32(data[4:8])
		if size < 12 || size%4 != 0 {
			return fmt.Errorf("pcapng block of %d bytes is malformed", size)
		}
		if int(size) > len(data) {
			break
		}
		body := data[8 : size-4]
		data = data[size:]
		switch kind {
		case wireNGInterface:
			if len(body) < 8 {
				return errors.New("pcapng interface block is malformed")
			}
			interfaces = append(interfaces, wireNGInterfaceInfo{
				link:    uint32(order.Uint16(body[0:2])),
				snapLen: order.Uint32(body[4:8]),
				units:   wireNGUnits(order, body[8:]),
			})
		case wireNGEnhancedPacket, wireNGPacket:
			if len(body) < 20 {
				continue
			}
			index := order.Uint32(body[0:4])
			if kind == wireNGPacket {
				index = uint32(order.Uint16(body[0:2]))
			}
			if int(index) >= len(interfaces) {
				continue
			}
			iface := interfaces[index]
			stamp := uint64(order.Uint32(body[4:8]))<<32 | uint64(order.Uint32(body[8:12]))
			captured, length := order.Uint32(body[12:16]), order.Uint32(body[16:20])
			if int(captured) > len(body)-20 {
				continue
			}
			visit(wireImportPacket{
				link:   iface.link,
				at:     wireNGTime(stamp, iface.units),
				data:   body[20 : 20+captured],
				length: int(max(length, captured)),
			})
		case wireNGSimplePacket:
			if len(body) < 4 || len(interfaces) == 0 {
				continue
			}
			length := order.Uint32(body[0:4])
			captured := min(length, uint32(len(body)-4))
			if snap := interfaces[0].snapLen; snap > 0 {
				captured = min(captured, snap)
			}
			visit(wireImportPacket{link: interfaces[0].link, data: body[4 : 4+captured], length: int(length)})
		}
	}
	return nil
}

func wireNGUnits(order binary.ByteOrder, options []byte) uint64 {
	for len(options) >= 4 {
		code, size := order.Uint16(options[0:2]), int(order.Uint16(options[2:4]))
		if code == 0 || 4+size > len(options) {
			break
		}
		if code == wireNGOptionTSResol && size >= 1 {
			value := options[4]
			if value&0x80 != 0 {
				return 1 << min(value&0x7f, 63)
			}
			units := uint64(1)
			for range min(value, 19) {
				units *= 10
			}
			return units
		}
		options = options[4+(size+3)&^3:]
	}
	return 1_000_000
}

func wireNGTime(stamp uint64, units uint64) time.Time {
	if units == 0 {
		units = 1_000_000
	}
	seconds, rest := stamp/units, stamp%units
	var nanos uint64
	if units <= 1_000_000_000 {
		nanos = rest * (1_000_000_000 / units)
	} else {
		nanos = rest / (units / 1_000_000_000)
	}
	return time.Unix(int64(seconds), int64(nanos))
}

func wireImportIPv4(link uint32, frame []byte) ([]byte, bool) {
	switch link {
	case wireLinkEthernet:
		if len(frame) < wireEthernetHeaderSize {
			return nil, false
		}
		etherType := binary.BigEndian.Uint16(frame[12:14])
		frame = frame[wireEthernetHeaderSize:]
		for etherType == wireEtherTypeVLAN || etherType == 0x88a8 || etherType == 0x9100 {
			if len(frame) < wireVLANTagSize {
				return nil, false
			}
			etherType = binary.BigEndian.Uint16(frame[2:4])
			frame = frame[wireVLANTagSize:]
		}
		return frame, etherType == wireEtherTypeIPv4
	case wireLinkRaw, wireLinkRawBSD, wireLinkRawAlt, wireLinkIPv4:
		return frame, len(frame) > 0 && frame[0]>>4 == 4
	case wireLinkSLL:
		if len(frame) < 16 {
			return nil, false
		}
		return frame[16:], binary.BigEndian.Uint16(frame[14:16]) == wireEtherTypeIPv4
	case wireLinkSLL2:
		if len(frame) < 20 {
			return nil, false
		}
		return frame[20:], binary.BigEndian.Uint16(frame[0:2]) == wireEtherTypeIPv4
	case wireLinkNull, wireLinkLoop:
		if len(frame) < 4 {
			return nil, false
		}
		family := binary.LittleEndian.Uint32(frame[0:4])
		return frame[4:], family == 2 || binary.BigEndian.Uint32(frame[0:4]) == 2
	}
	return nil, false
}
