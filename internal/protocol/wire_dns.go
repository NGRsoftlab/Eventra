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
	wireDNSTypeA     = 1
	wireDNSTypeNS    = 2
	wireDNSTypeCNAME = 5
	wireDNSTypePTR   = 12
	wireDNSTypeMX    = 15
	wireDNSTypeTXT   = 16
	wireDNSTypeAAAA  = 28
	wireDNSTypeOPT   = 41

	wireDNSClassIN    = 1
	wireDNSClassCH    = 3
	wireDNSClassANY   = 255
	wireDNSUDPPayload = 1232
	wireDNSTTL        = 300
	wireDNSQueryFlags = 0x0100
	wireDNSAnswerFlag = 0x8180
	wireDNSTruncated  = 0x0200
	wireDNSNamePoint  = 0xc00c
	wireDNSRcodeNoErr = 0
	wireDNSRcodeNX    = 3
	wireDNSMaxName    = 253
	wireDNSMaxLabel   = 63
	wireDNSMaxText    = 255
	wireDNSMXPref     = 10
)

var wireDNSTypes = map[string]uint16{
	"A":     wireDNSTypeA,
	"AAAA":  wireDNSTypeAAAA,
	"CNAME": wireDNSTypeCNAME,
	"MX":    wireDNSTypeMX,
	"NS":    wireDNSTypeNS,
	"PTR":   wireDNSTypePTR,
	"TXT":   wireDNSTypeTXT,
}

var wireDNSClasses = map[string]uint16{
	"IN":  wireDNSClassIN,
	"CH":  wireDNSClassCH,
	"ANY": wireDNSClassANY,
}

var wireDNSRcodes = map[string]uint8{
	"noerror":  0,
	"formerr":  1,
	"servfail": 2,
	"nxdomain": wireDNSRcodeNX,
	"refused":  5,
}

type wireDNSKeys struct {
	qname     string
	qtype     uint16
	qclass    uint16
	answer    *string
	rcode     *uint8
	edns      bool
	truncated bool
}

func (k *wireDNSKeys) set(key, value string) error {
	switch key {
	case "dns.qname":
		if _, err := encodeWireDNSName(value); err != nil {
			return fmt.Errorf("wire: @dns.qname: %w", err)
		}
		k.qname = value
	case "dns.qtype":
		qtype, ok := wireDNSTypes[strings.ToUpper(value)]
		if !ok {
			return fmt.Errorf("wire: @dns.qtype must be one of A, AAAA, CNAME, MX, NS, PTR, TXT, got %q", value)
		}
		k.qtype = qtype
	case "dns.qclass":
		qclass, ok := wireDNSClasses[strings.ToUpper(value)]
		if !ok {
			return fmt.Errorf("wire: @dns.qclass must be one of IN, CH, ANY, got %q", value)
		}
		k.qclass = qclass
	case "dns.answer":
		k.answer = &value
	case "dns.rcode":
		rcode, ok := wireDNSRcodes[strings.ToLower(value)]
		if !ok {
			return fmt.Errorf("wire: @dns.rcode must be noerror, formerr, servfail, nxdomain or refused, got %q", value)
		}
		k.rcode = &rcode
	case "dns.edns":
		flag, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @dns.edns: %w", err)
		}
		k.edns = flag
	case "dns.tc":
		flag, err := parseWireOnOff(value)
		if err != nil {
			return fmt.Errorf("wire: @dns.tc: %w", err)
		}
		k.truncated = flag
	default:
		return fmt.Errorf("wire: @%s is unknown", key)
	}
	return nil
}

func (k wireDNSKeys) used() bool {
	return k.qname != "" || k.qtype != 0 || k.qclass != 0 || k.answer != nil || k.rcode != nil || k.edns || k.truncated
}

func wireDNSTurns(keys wireDNSKeys, proto string, message []byte, r *rand.Rand) ([]wireTurn, error) {
	if len(strings.TrimSpace(string(message))) > 0 {
		return nil, errors.New("wire: @app dns builds the exchange from @dns.* keys, the body after the envelope must be empty")
	}
	if keys.qname == "" {
		return nil, errors.New("wire: @app dns needs @dns.qname")
	}
	qtype := cmp.Or(keys.qtype, uint16(wireDNSTypeA))
	qclass := cmp.Or(keys.qclass, uint16(wireDNSClassIN))
	name, err := encodeWireDNSName(keys.qname)
	if err != nil {
		return nil, fmt.Errorf("wire: @dns.qname: %w", err)
	}
	var answers [][]byte
	if keys.answer != nil && !keys.truncated {
		if answers, err = wireDNSAnswers(qtype, *keys.answer); err != nil {
			return nil, fmt.Errorf("wire: @dns.answer: %w", err)
		}
	}
	rcode := uint8(wireDNSRcodeNoErr)
	if len(answers) == 0 && !keys.truncated {
		rcode = wireDNSRcodeNX
	}
	if keys.rcode != nil {
		rcode = *keys.rcode
	}
	id := uint16(r.Uint32())
	question := binary.BigEndian.AppendUint16(append([]byte(nil), name...), qtype)
	question = binary.BigEndian.AppendUint16(question, qclass)

	var additional [][]byte
	if keys.edns {
		additional = append(additional, wireDNSOpt())
	}

	query := wireDNSMessage(id, wireDNSQueryFlags, 0, len(additional))
	query = append(query, question...)
	for _, record := range additional {
		query = append(query, record...)
	}

	flags := uint16(wireDNSAnswerFlag) | uint16(rcode)
	if keys.truncated {
		flags |= wireDNSTruncated
	}
	response := wireDNSMessage(id, flags, len(answers), len(additional))
	response = append(response, question...)
	for _, data := range answers {
		response = binary.BigEndian.AppendUint16(response, wireDNSNamePoint)
		response = binary.BigEndian.AppendUint16(response, qtype)
		response = binary.BigEndian.AppendUint16(response, qclass)
		response = binary.BigEndian.AppendUint32(response, wireDNSTTL)
		response = binary.BigEndian.AppendUint16(response, uint16(len(data)))
		response = append(response, data...)
	}
	for _, record := range additional {
		response = append(response, record...)
	}

	if proto == WireProtoTCP {
		query = append(binary.BigEndian.AppendUint16(nil, uint16(len(query))), query...)
		response = append(binary.BigEndian.AppendUint16(nil, uint16(len(response))), response...)
	}
	return []wireTurn{{fromClient: true, data: query}, {data: response}}, nil
}

func wireDNSMessage(id, flags uint16, answers, additional int) []byte {
	header := binary.BigEndian.AppendUint16(nil, id)
	header = binary.BigEndian.AppendUint16(header, flags)
	header = binary.BigEndian.AppendUint16(header, 1)
	header = binary.BigEndian.AppendUint16(header, uint16(answers))
	header = binary.BigEndian.AppendUint16(header, 0)
	return binary.BigEndian.AppendUint16(header, uint16(additional))
}

func wireDNSOpt() []byte {
	record := []byte{0}
	record = binary.BigEndian.AppendUint16(record, wireDNSTypeOPT)
	record = binary.BigEndian.AppendUint16(record, wireDNSUDPPayload)
	record = binary.BigEndian.AppendUint32(record, 0)
	return binary.BigEndian.AppendUint16(record, 0)
}

func wireDNSAnswers(qtype uint16, value string) ([][]byte, error) {
	if qtype == wireDNSTypeTXT {
		return [][]byte{wireDNSText(value)}, nil
	}
	var answers [][]byte
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		data, err := wireDNSRecord(qtype, item)
		if err != nil {
			return nil, err
		}
		answers = append(answers, data)
	}
	return answers, nil
}

func wireDNSRecord(qtype uint16, value string) ([]byte, error) {
	switch qtype {
	case wireDNSTypeA:
		ip := net.ParseIP(value).To4()
		if ip == nil {
			return nil, fmt.Errorf("want an IPv4 address, got %q", value)
		}
		return ip, nil
	case wireDNSTypeAAAA:
		ip := net.ParseIP(value)
		if ip == nil || ip.To4() != nil {
			return nil, fmt.Errorf("want an IPv6 address, got %q", value)
		}
		return ip.To16(), nil
	case wireDNSTypeMX:
		preference := wireDNSMXPref
		if first, rest, ok := strings.Cut(value, " "); ok {
			number, err := strconv.ParseUint(first, 10, 16)
			if err != nil {
				return nil, fmt.Errorf("want \"preference host\" or a host, got %q", value)
			}
			preference, value = int(number), strings.TrimSpace(rest)
		}
		name, err := encodeWireDNSName(value)
		if err != nil {
			return nil, err
		}
		return append(binary.BigEndian.AppendUint16(nil, uint16(preference)), name...), nil
	}
	return encodeWireDNSName(value)
}

func wireDNSText(value string) []byte {
	var data []byte
	for {
		chunk := value[:min(len(value), wireDNSMaxText)]
		data = append(append(data, byte(len(chunk))), chunk...)
		value = value[len(chunk):]
		if value == "" {
			return data
		}
	}
}

func encodeWireDNSName(name string) ([]byte, error) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name == "" {
		return []byte{0}, nil
	}
	if len(name) > wireDNSMaxName {
		return nil, fmt.Errorf("name is longer than %d characters", wireDNSMaxName)
	}
	var data []byte
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > wireDNSMaxLabel || strings.ContainsAny(label, " \t") {
			return nil, fmt.Errorf("invalid label %q, labels are 1..%d characters without spaces", label, wireDNSMaxLabel)
		}
		data = append(append(data, byte(len(label))), label...)
	}
	return append(data, 0), nil
}
