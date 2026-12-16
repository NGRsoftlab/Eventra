package protocol

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxWireImportFlows     = 200
	MaxWireImportFlowBytes = 4 << 20

	wireImportHexLine  = 32
	wireImportHexGroup = 4
	wireImportFlagRST  = 0x04
)

var wireImportPlaceholder = regexp.MustCompile(`\{[A-Za-z0-9_.+-]+\}`)

type WireImport struct {
	Flows          []WireImportFlow
	Packets        int
	NonIPv4        int
	Fragments      int
	OtherProtocols int
	Malformed      int
	EmptyFlows     int
	LargeFlows     int
	OmittedFlows   int
}

type WireImportFlow struct {
	Proto     string
	Client    string
	Server    string
	StartedAt time.Time
	Packets   int
	Bytes     int
	Turns     int
	Gaps      bool
	Template  string
}

type wireImportKey struct {
	proto uint8
	a, b  wireAddress
}

type wireImportStream struct {
	started bool
	next    uint32
	pending []wireImportSegment
	ttl     uint8
	window  uint16
}

type wireImportSegment struct {
	seq  uint32
	data []byte
}

type wireImportFlow struct {
	proto   uint8
	client  wireAddress
	server  wireAddress
	started time.Time
	packets int
	bytes   int
	tos     uint8
	turns   []wireTurn
	sides   [2]wireImportStream
	gaps    bool
	large   bool
	closed  bool
}

type wireImportBuilder struct {
	result WireImport
	active map[wireImportKey]*wireImportFlow
	flows  []*wireImportFlow
}

func ReadWireImport(data []byte) (WireImport, error) {
	builder := &wireImportBuilder{active: map[wireImportKey]*wireImportFlow{}}
	if err := readWireCaptureFile(data, builder.packet); err != nil {
		return WireImport{}, err
	}
	return builder.finish(), nil
}

func (b *wireImportBuilder) packet(packet wireImportPacket) {
	b.result.Packets++
	ip, ok := wireImportIPv4(packet.link, packet.data)
	if !ok {
		b.result.NonIPv4++
		return
	}
	truncated := packet.length > len(packet.data)
	if len(ip) < wireIPv4HeaderSize || ip[0]>>4 != 4 {
		b.result.Malformed++
		return
	}
	headerSize := int(ip[0]&0x0f) * 4
	total := int(binary.BigEndian.Uint16(ip[2:4]))
	if headerSize < wireIPv4HeaderSize || headerSize > len(ip) || total < headerSize {
		b.result.Malformed++
		return
	}
	if total < len(ip) {
		ip = ip[:total]
	} else if total > len(ip) {
		truncated = true
	}
	if ip[6]&0x20 != 0 || binary.BigEndian.Uint16(ip[6:8])&0x1fff != 0 {
		b.result.Fragments++
		return
	}
	var src, dst wireAddress
	copy(src.ip[:], ip[12:16])
	copy(dst.ip[:], ip[16:20])
	proto, tos, ttl := ip[9], ip[1], ip[8]
	segment := ip[headerSize:]
	switch proto {
	case wireIPProtoTCP:
		if len(segment) < wireTCPHeaderSize {
			b.result.Malformed++
			return
		}
		offset := int(segment[12]>>4) * 4
		if offset < wireTCPHeaderSize || offset > len(segment) {
			b.result.Malformed++
			return
		}
		src.port, dst.port = binary.BigEndian.Uint16(segment[0:2]), binary.BigEndian.Uint16(segment[2:4])
		flags := segment[13]
		flow, side := b.flow(proto, src, dst, flags, packet.at, tos)
		flow.packets++
		flow.observe(side, ttl)
		flow.gaps = flow.gaps || truncated
		flow.tcp(side, binary.BigEndian.Uint32(segment[4:8]), flags, binary.BigEndian.Uint16(segment[14:16]), segment[offset:])
	case wireIPProtoUDP:
		if len(segment) < wireUDPHeaderSize {
			b.result.Malformed++
			return
		}
		size := int(binary.BigEndian.Uint16(segment[4:6]))
		if size < wireUDPHeaderSize {
			b.result.Malformed++
			return
		}
		src.port, dst.port = binary.BigEndian.Uint16(segment[0:2]), binary.BigEndian.Uint16(segment[2:4])
		flow, side := b.flow(proto, src, dst, 0, packet.at, tos)
		flow.packets++
		flow.observe(side, ttl)
		payload := segment[wireUDPHeaderSize:min(size, len(segment))]
		flow.gaps = flow.gaps || truncated || size > len(segment)
		if len(payload) > 0 {
			flow.emit(side, payload, false)
		}
	case wireIPProtoICMP:
		if len(segment) < wireICMPHeaderSize {
			b.result.Malformed++
			return
		}
		typ := segment[0]
		flow, side := b.flow(proto, src, dst, 0, packet.at, tos)
		if flow.packets == 0 && typ == wireICMPEchoReply {
			flow.client, flow.server = dst, src
			side = 1
		}
		flow.packets++
		flow.observe(side, ttl)
		flow.gaps = flow.gaps || truncated
		if payload := segment[wireICMPHeaderSize:]; len(payload) > 0 {
			flow.emit(side, payload, false)
		}
	default:
		b.result.OtherProtocols++
	}
}

func (b *wireImportBuilder) flow(proto uint8, src, dst wireAddress, flags uint8, at time.Time, tos uint8) (*wireImportFlow, int) {
	key := wireImportKey{proto: proto, a: src, b: dst}
	if wireAddressLess(dst, src) {
		key.a, key.b = dst, src
	}
	syn := flags&wireTCPFlagSYN != 0 && flags&wireTCPFlagACK == 0
	flow := b.active[key]
	if flow != nil && syn && (flow.closed || flow.bytes > 0) {
		flow = nil
	}
	if flow == nil {
		flow = &wireImportFlow{proto: proto, client: src, server: dst, started: at, tos: tos}
		switch {
		case syn:
		case flags&wireTCPFlagSYN != 0:
			flow.client, flow.server = dst, src
		case src.port < dst.port:
			flow.client, flow.server = dst, src
		}
		b.active[key] = flow
		b.flows = append(b.flows, flow)
	}
	if src == flow.client {
		return flow, 0
	}
	return flow, 1
}

func (f *wireImportFlow) observe(side int, ttl uint8) {
	if f.sides[side].ttl == 0 {
		f.sides[side].ttl = ttl
	}
}

func (f *wireImportFlow) tcp(side int, seq uint32, flags uint8, window uint16, payload []byte) {
	stream := &f.sides[side]
	if flags&(wireTCPFlagFIN|wireImportFlagRST) != 0 {
		f.closed = true
	}
	if flags&wireTCPFlagSYN != 0 {
		if stream.started && f.bytes > 0 {
			return
		}
		stream.started = true
		stream.next = seq + 1
		stream.window = window
		seq++
	}
	if len(payload) == 0 {
		return
	}
	if !stream.started {
		stream.started = true
		stream.next = seq
	}
	if delta := int32(seq - stream.next); delta < 0 {
		skip := int(-delta)
		if skip >= len(payload) {
			return
		}
		payload, seq = payload[skip:], stream.next
	} else if delta > 0 {
		stream.pending = append(stream.pending, wireImportSegment{seq: seq, data: bytes.Clone(payload)})
		return
	}
	f.emit(side, payload, true)
	stream.next += uint32(len(payload))
	f.drain(side, false)
}

func (f *wireImportFlow) drain(side int, force bool) {
	stream := &f.sides[side]
	for len(stream.pending) > 0 {
		slices.SortFunc(stream.pending, func(a, b wireImportSegment) int {
			return int(int32(a.seq - b.seq))
		})
		head := stream.pending[0]
		delta := int32(head.seq - stream.next)
		if delta > 0 {
			if !force {
				return
			}
			f.gaps = true
			stream.next, delta = head.seq, 0
		}
		stream.pending = stream.pending[1:]
		if skip := int(-delta); skip < len(head.data) {
			f.emit(side, head.data[skip:], true)
			stream.next += uint32(len(head.data) - skip)
		}
	}
}

func (f *wireImportFlow) emit(side int, data []byte, stream bool) {
	if f.large {
		return
	}
	f.bytes += len(data)
	if f.bytes > MaxWireImportFlowBytes {
		f.large, f.turns = true, nil
		return
	}
	fromClient := side == 0
	if last := len(f.turns) - 1; stream && last >= 0 && f.turns[last].fromClient == fromClient {
		f.turns[last].data = append(f.turns[last].data, data...)
		return
	}
	f.turns = append(f.turns, wireTurn{fromClient: fromClient, data: bytes.Clone(data)})
}

func (b *wireImportBuilder) finish() WireImport {
	result := b.result
	for _, flow := range b.flows {
		if flow.proto == wireIPProtoTCP {
			flow.drain(0, true)
			flow.drain(1, true)
		}
		switch {
		case flow.large:
			result.LargeFlows++
		case len(flow.turns) == 0:
			result.EmptyFlows++
		case len(result.Flows) == MaxWireImportFlows:
			result.OmittedFlows++
		default:
			result.Flows = append(result.Flows, flow.export())
		}
	}
	return result
}

func (f *wireImportFlow) export() WireImportFlow {
	proto := WireProtoTCP
	switch f.proto {
	case wireIPProtoUDP:
		proto = WireProtoUDP
	case wireIPProtoICMP:
		proto = WireProtoICMP
	}
	return WireImportFlow{
		Proto:     proto,
		Client:    f.client.String(),
		Server:    f.server.String(),
		StartedAt: f.started,
		Packets:   f.packets,
		Bytes:     f.bytes,
		Turns:     len(f.turns),
		Gaps:      f.gaps,
		Template:  f.template(proto),
	}
}

func (f *wireImportFlow) template(proto string) string {
	var out strings.Builder
	server := f.server.String()
	if f.proto == wireIPProtoICMP {
		server = f.server.ipString()
	}
	fmt.Fprintf(&out, "@proto: %s\n@app: raw\n@client: %s\n@server: %s\n", proto, f.client.ipString(), server)
	if client, server := f.sides[0].ttl, f.sides[1].ttl; client > 0 && server > 0 {
		fmt.Fprintf(&out, "@ttl: %d/%d\n", client, server)
	}
	if client, server := f.sides[0].window, f.sides[1].window; client > 0 && server > 0 {
		fmt.Fprintf(&out, "@window: %d/%d\n", client, server)
	}
	if dscp := f.tos >> 2; dscp != 0 {
		fmt.Fprintf(&out, "@dscp: %d\n", dscp)
	}
	for _, turn := range f.turns {
		marker := "<<<"
		if turn.fromClient {
			marker = ">>>"
		}
		data := turn.data
		if f.proto == wireIPProtoTCP {
			if size, mode := wireImportTextPrefix(data); size > 0 {
				writeWireImportText(&out, marker, mode, data[:size])
				data = data[size:]
			}
		} else if size, mode := wireImportTextPrefix(data); size == len(data) {
			writeWireImportText(&out, marker, mode, data)
			continue
		}
		if len(data) > 0 {
			writeWireImportHex(&out, marker, data)
		}
	}
	return out.String()
}

func wireImportTextPrefix(data []byte) (int, string) {
	mode, size := "", 0
	for rest := data; len(rest) > 0; {
		end := bytes.IndexByte(rest, '\n')
		if end < 0 {
			break
		}
		line := rest[:end]
		lineMode := "lf"
		if bytes.HasSuffix(line, []byte("\r")) {
			line, lineMode = line[:len(line)-1], ""
		}
		if size == 0 {
			mode = lineMode
		}
		if lineMode != mode || !wireImportTextLine(line) {
			break
		}
		size += end + 1
		rest = rest[end+1:]
	}
	return size, mode
}

func wireImportTextLine(line []byte) bool {
	if !utf8.Valid(line) || wireDialogMarker.Match(line) || wireImportPlaceholder.Match(line) {
		return false
	}
	for _, char := range line {
		if char < 0x20 && char != '\t' || char == 0x7f {
			return false
		}
	}
	return true
}

func writeWireImportText(out *strings.Builder, marker string, mode string, data []byte) {
	out.WriteString(marker)
	if mode != "" {
		out.WriteString(" " + mode)
	}
	out.WriteByte('\n')
	out.Write(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n")))
}

func writeWireImportHex(out *strings.Builder, marker string, data []byte) {
	out.WriteString(marker + " hex\n")
	for len(data) > 0 {
		line := data[:min(wireImportHexLine, len(data))]
		data = data[len(line):]
		for index := 0; index < len(line); index += wireImportHexGroup {
			if index > 0 {
				out.WriteByte(' ')
			}
			out.WriteString(hex.EncodeToString(line[index:min(index+wireImportHexGroup, len(line))]))
		}
		out.WriteByte('\n')
	}
}

func wireAddressLess(a, b wireAddress) bool {
	if c := bytes.Compare(a.ip[:], b.ip[:]); c != 0 {
		return c < 0
	}
	return a.port < b.port
}

func (a wireAddress) String() string {
	return net.JoinHostPort(a.ipString(), strconv.Itoa(int(a.port)))
}

func (a wireAddress) ipString() string {
	return net.IP(a.ip[:]).String()
}
