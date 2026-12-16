package protocol

import (
	"context"
	"fmt"
	"net"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/net/ipv4"

	"epsgen/internal/config"
)

var batchSendSupported = runtime.GOOS == "linux"

type SyslogSender struct {
	target     config.TargetConfig
	udp        bool
	octet      bool
	udpConn    *net.UDPConn
	pc         *ipv4.PacketConn
	targetAddr *net.UDPAddr
	batchMsgs  []ipv4.Message
	frameArena []byte
	frameSpans [][2]int
	batchSizes []int
	octetBuf   []byte
	udpLimiter udpPayloadLimiter
	raw        *rawUDPSender
	conn       net.Conn
	stream     *tcpStream
}

func NewSyslogSender(target config.TargetConfig) (*SyslogSender, error) {
	octet := strings.EqualFold(strings.TrimSpace(target.Syslog.Framing), config.SyslogFramingOctet)
	if config.IsStreamTransport(target.Transport) {
		stream, err := newTCPStream("syslog", target)
		if err != nil {
			return nil, err
		}
		return &SyslogSender{stream: stream, target: target, udp: false, octet: octet}, nil
	}
	if octet {
		return nil, fmt.Errorf("syslog octet framing requires tcp or tls transport, got %q", target.Transport)
	}
	limiter, err := newUDPPayloadLimiter(target.UDP)
	if err != nil {
		return nil, err
	}
	if target.SourcePort > 0 {
		conn, err := dialWithTarget("udp", target)
		if err != nil {
			return nil, err
		}
		return &SyslogSender{conn: conn, target: target, udp: true, udpLimiter: limiter}, nil
	}

	targetAddr, err := net.ResolveUDPAddr("udp", target.Target)
	if err != nil {
		return nil, err
	}
	udpConn, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	s := &SyslogSender{target: target, udp: true, udpConn: udpConn, targetAddr: targetAddr, udpLimiter: limiter}
	if targetAddr.IP.To4() != nil {
		s.pc = ipv4.NewPacketConn(udpConn)
	}
	return s, nil
}

func (s *SyslogSender) Send(ctx context.Context, payload []byte) error {
	if s.octet {
		return s.stream.write(ctx, s.frameOctet(payload))
	}
	framed, err := s.udpLimiter.limitSyslog(payloadWithNewline(payload))
	if err != nil {
		return err
	}
	return s.writeDatagram(ctx, framed)
}

func (s *SyslogSender) SendBatch(ctx context.Context, payloads [][]byte) (int, error) {
	oversize := s.frameBatch(payloads)
	sent, err := s.writeFrames(ctx)
	if err != nil {
		return sent, err
	}
	if oversize != nil {
		return sent, oversize
	}
	return sent, nil
}

func (s *SyslogSender) writeFrames(ctx context.Context) (int, error) {
	if len(s.frameSpans) == 0 {
		return 0, nil
	}
	if s.stream != nil {
		if err := s.stream.writeAll(ctx, s.frameArena); err != nil {
			return 0, err
		}
		return len(s.frameSpans), nil
	}
	if s.pc == nil || !batchSendSupported {
		sent := 0
		for _, span := range s.frameSpans {
			if err := s.writeDatagram(ctx, s.frameArena[span[0]:span[1]]); err != nil {
				return sent, err
			}
			sent++
		}
		return sent, nil
	}
	if cap(s.batchMsgs) < len(s.frameSpans) {
		s.batchMsgs = make([]ipv4.Message, len(s.frameSpans))
	}
	s.batchMsgs = s.batchMsgs[:len(s.frameSpans)]
	for i, span := range s.frameSpans {
		s.batchMsgs[i].Buffers = [][]byte{s.frameArena[span[0]:span[1]]}
		s.batchMsgs[i].Addr = s.targetAddr
	}
	return s.pc.WriteBatch(s.batchMsgs, 0)
}

func (s *SyslogSender) frameOctet(payload []byte) []byte {
	message := trimTrailingNewline(payload)
	prefix := strconv.Itoa(len(message))
	total := len(prefix) + 1 + len(message)
	if cap(s.octetBuf) < total {
		s.octetBuf = make([]byte, total)
	} else {
		s.octetBuf = s.octetBuf[:total]
	}
	offset := copy(s.octetBuf, prefix)
	s.octetBuf[offset] = ' '
	copy(s.octetBuf[offset+1:], message)
	return s.octetBuf
}

func (s *SyslogSender) frameBatch(payloads [][]byte) *OversizeError {
	if s.octet {
		s.frameBatchOctet(payloads)
		return nil
	}
	if cap(s.batchSizes) < len(payloads) {
		s.batchSizes = make([]int, len(payloads))
	} else {
		s.batchSizes = s.batchSizes[:len(payloads)]
	}
	var oversize *OversizeError
	total := 0
	for index, payload := range payloads {
		framedSize := framedSyslogSize(payload)
		switch {
		case s.udpLimiter.fits(framedSize):
			s.batchSizes[index] = framedSize
		case s.udpLimiter.policy == config.UDPOversizeError:
			s.batchSizes[index] = 0
			if oversize == nil {
				oversize = &OversizeError{MaxBytes: s.udpLimiter.maxBytes, Policy: s.udpLimiter.policy}
			}
			oversize.Dropped++
			if framedSize > oversize.Size {
				oversize.Size = framedSize
			}
			continue
		default:
			s.batchSizes[index] = s.udpLimiter.maxBytes
		}
		total += s.batchSizes[index]
	}
	if cap(s.frameArena) < total {
		s.frameArena = make([]byte, total)
	} else {
		s.frameArena = s.frameArena[:total]
	}
	spans := s.frameSpans[:0]
	off := 0
	for index, payload := range payloads {
		limitedSize := s.batchSizes[index]
		if limitedSize == 0 {
			continue
		}
		start := off
		if limitedSize < framedSyslogSize(payload) {
			messageBytes := syslogTruncationBytes(payload, limitedSize-1)
			off += copy(s.frameArena[off:], payload[:messageBytes])
			s.frameArena[off] = '\n'
			off++
		} else {
			off += copy(s.frameArena[off:], payload)
			if len(payload) == 0 || payload[len(payload)-1] != '\n' {
				s.frameArena[off] = '\n'
				off++
			}
		}
		spans = append(spans, [2]int{start, off})
	}
	s.frameArena = s.frameArena[:off]
	s.frameSpans = spans
	return oversize
}

func framedSyslogSize(payload []byte) int {
	if len(payload) > 0 && payload[len(payload)-1] == '\n' {
		return len(payload)
	}
	return len(payload) + 1
}

func (s *SyslogSender) frameBatchOctet(payloads [][]byte) {
	total := 0
	for _, payload := range payloads {
		message := trimTrailingNewline(payload)
		total += len(strconv.Itoa(len(message))) + 1 + len(message)
	}
	if cap(s.frameArena) < total {
		s.frameArena = make([]byte, total)
	} else {
		s.frameArena = s.frameArena[:total]
	}
	spans := s.frameSpans[:0]
	offset := 0
	for _, payload := range payloads {
		start := offset
		message := trimTrailingNewline(payload)
		offset += copy(s.frameArena[offset:], strconv.Itoa(len(message)))
		s.frameArena[offset] = ' '
		offset++
		offset += copy(s.frameArena[offset:], message)
		spans = append(spans, [2]int{start, offset})
	}
	s.frameSpans = spans
}

func (s *SyslogSender) writeDatagram(ctx context.Context, framed []byte) error {
	if s.udp {
		if s.udpConn != nil {
			_, err := s.udpConn.WriteToUDP(framed, s.targetAddr)
			return err
		}
		_, err := s.conn.Write(framed)
		return err
	}
	return s.stream.write(ctx, framed)
}

func (s *SyslogSender) SendFrom(ctx context.Context, payload []byte, sourceIP string, sourcePort int) error {
	if !s.udp || sourceIP == "" {
		return s.Send(ctx, payload)
	}
	raw, err := s.rawSender()
	if err != nil {
		return err
	}
	framed, err := s.udpLimiter.limitSyslog(payloadWithNewline(payload))
	if err != nil {
		return err
	}
	return raw.Send(ctx, framed, sourceIP, sourcePort)
}

func (s *SyslogSender) NeedsPerSendTimeout() bool {
	return !s.udp
}

func (s *SyslogSender) AllowsPayloadReuse() bool {
	return true
}

func (s *SyslogSender) Close() error {
	if s.raw != nil {
		_ = s.raw.Close()
	}
	if s.udpConn != nil {
		return s.udpConn.Close()
	}
	if s.stream != nil {
		return s.stream.close()
	}
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}

func (s *SyslogSender) rawSender() (*rawUDPSender, error) {
	if s.raw != nil {
		return s.raw, nil
	}
	raw, err := newRawUDPSender(s.target.Target)
	if err != nil {
		return nil, err
	}
	s.raw = raw
	return raw, nil
}

func trimTrailingNewline(payload []byte) []byte {
	for len(payload) > 0 {
		last := payload[len(payload)-1]
		if last != '\n' && last != '\r' {
			break
		}
		payload = payload[:len(payload)-1]
	}
	return payload
}

func payloadWithNewline(payload []byte) []byte {
	if len(payload) > 0 && payload[len(payload)-1] == '\n' {
		return payload
	}
	return append(payload, '\n')
}
