package render

import (
	"fmt"
	randv2 "math/rand/v2"
	"strconv"
)

func choice(r *randv2.Rand, values ...string) string {
	return values[r.IntN(len(values))]
}

func twoDigit(value int) string {
	if value < 10 {
		return "0" + strconv.Itoa(value)
	}
	return strconv.Itoa(value)
}

func privateIPv4(r *randv2.Rand) string {
	switch r.IntN(3) {
	case 0:
		return ipv4String(10, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 1:
		return ipv4String(172, r.IntN(16)+16, r.IntN(255), r.IntN(254)+1)
	default:
		return ipv4String(192, 168, r.IntN(255), r.IntN(254)+1)
	}
}

func publicIPv4(r *randv2.Rand) string {
	switch r.IntN(8) {
	case 0:
		return ipv4String(8, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 1:
		return ipv4String(31, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 2:
		return ipv4String(45, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 3:
		return ipv4String(77, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 4:
		return ipv4String(91, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 5:
		return ipv4String(146, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 6:
		return ipv4String(185, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	default:
		return ipv4String(203, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	}
}

func ipv4String(a, b, c, d int) string {
	var buffer [15]byte
	out := strconv.AppendInt(buffer[:0], int64(a), 10)
	out = append(out, '.')
	out = strconv.AppendInt(out, int64(b), 10)
	out = append(out, '.')
	out = strconv.AppendInt(out, int64(c), 10)
	out = append(out, '.')
	out = strconv.AppendInt(out, int64(d), 10)
	return string(out)
}

func appendIPv4(dst []byte, a, b, c, d int) []byte {
	dst = strconv.AppendInt(dst, int64(a), 10)
	dst = append(dst, '.')
	dst = strconv.AppendInt(dst, int64(b), 10)
	dst = append(dst, '.')
	dst = strconv.AppendInt(dst, int64(c), 10)
	dst = append(dst, '.')
	dst = strconv.AppendInt(dst, int64(d), 10)
	return dst
}

func appendPrivateIPv4(dst []byte, r *randv2.Rand) []byte {
	switch r.IntN(3) {
	case 0:
		return appendIPv4(dst, 10, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 1:
		return appendIPv4(dst, 172, r.IntN(16)+16, r.IntN(255), r.IntN(254)+1)
	default:
		return appendIPv4(dst, 192, 168, r.IntN(255), r.IntN(254)+1)
	}
}

func appendPublicIPv4(dst []byte, r *randv2.Rand) []byte {
	switch r.IntN(8) {
	case 0:
		return appendIPv4(dst, 8, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 1:
		return appendIPv4(dst, 31, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 2:
		return appendIPv4(dst, 45, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 3:
		return appendIPv4(dst, 77, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 4:
		return appendIPv4(dst, 91, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 5:
		return appendIPv4(dst, 146, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	case 6:
		return appendIPv4(dst, 185, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	default:
		return appendIPv4(dst, 203, r.IntN(255), r.IntN(255), r.IntN(254)+1)
	}
}

func appendRandomMAC(dst []byte, r *randv2.Rand, separator string, upper bool) []byte {
	const lowerHex = "0123456789abcdef"
	const upperHex = "0123456789ABCDEF"
	alphabet := lowerHex
	if upper {
		alphabet = upperHex
	}
	for index := 0; index < 6; index++ {
		if index > 0 {
			dst = append(dst, separator...)
		}
		value := r.IntN(256)
		dst = append(dst, alphabet[value>>4], alphabet[value&0x0f])
	}
	return dst
}

func appendRandomHex(dst []byte, r *randv2.Rand, bytesLen int) []byte {
	return appendRandomHexWithAlphabet(dst, r, bytesLen, "0123456789ABCDEF")
}

func appendRandomHexLower(dst []byte, r *randv2.Rand, bytesLen int) []byte {
	return appendRandomHexWithAlphabet(dst, r, bytesLen, "0123456789abcdef")
}

func appendRandomHexWithAlphabet(dst []byte, r *randv2.Rand, bytesLen int, alphabet string) []byte {
	for i := 0; i < bytesLen; i++ {
		value := r.IntN(256)
		dst = append(dst, alphabet[value>>4], alphabet[value&0x0f])
	}
	return dst
}

func appendHex8(dst []byte, value uint32) []byte {
	const hexDigits = "0123456789abcdef"
	var buf [8]byte
	for index := len(buf) - 1; index >= 0; index-- {
		buf[index] = hexDigits[value&0x0f]
		value >>= 4
	}
	return append(dst, buf[:]...)
}

func departmentName(r *randv2.Rand) string {
	return choice(r, "security", "network", "platform", "it-ops", "soc", "noc", "finance", "hr", "legal", "sales", "support", "engineering", "devops", "database", "audit", "compliance", "risk", "service-desk", "backup", "infrastructure")
}

func interfaceName(r *randv2.Rand) string {
	switch r.IntN(6) {
	case 0:
		return fmt.Sprintf("GigabitEthernet0/%d/%d", r.IntN(4), r.IntN(48)+1)
	case 1:
		return fmt.Sprintf("TenGigabitEthernet1/%d/%d", r.IntN(4), r.IntN(48)+1)
	case 2:
		return fmt.Sprintf("Ethernet1/%d", r.IntN(48)+1)
	case 3:
		return fmt.Sprintf("ge-0/0/%d.%d", r.IntN(48), r.IntN(4094)+1)
	case 4:
		return fmt.Sprintf("st0.%d", r.IntN(4094)+1)
	default:
		return fmt.Sprintf("gi1/0/%d", r.IntN(48)+1)
	}
}

func randomMAC(r *randv2.Rand, separator string, upper bool) string {
	const lowerHex = "0123456789abcdef"
	const upperHex = "0123456789ABCDEF"
	alphabet := lowerHex
	if upper {
		alphabet = upperHex
	}
	buffer := make([]byte, 0, 12+len(separator)*5)
	for index := 0; index < 6; index++ {
		if index > 0 {
			buffer = append(buffer, separator...)
		}
		value := r.IntN(256)
		buffer = append(buffer, alphabet[value>>4], alphabet[value&0x0f])
	}
	return string(buffer)
}

func randomHex(r *randv2.Rand, bytesLen int) string {
	const alphabet = "0123456789ABCDEF"
	return randomHexWithAlphabet(r, bytesLen, alphabet)
}

func randomHexLower(r *randv2.Rand, bytesLen int) string {
	const alphabet = "0123456789abcdef"
	return randomHexWithAlphabet(r, bytesLen, alphabet)
}

func randomHexWithAlphabet(r *randv2.Rand, bytesLen int, alphabet string) string {
	if bytesLen <= 0 {
		return ""
	}
	buffer := make([]byte, bytesLen*2)
	for i := 0; i < bytesLen; i++ {
		value := r.IntN(256)
		offset := i * 2
		buffer[offset] = alphabet[value>>4]
		buffer[offset+1] = alphabet[value&0x0f]
	}
	return string(buffer)
}
