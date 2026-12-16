package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"math/rand"
)

const (
	wireDefaultMSS   = 1460
	wireMinMSS       = 64
	wireClientTTL    = 128
	wireServerTTL    = 64
	wireClientWindow = 64240
	wireServerWindow = 65535
	wireAckEvery     = 2
)

type wireFrameSink interface {
	WriteFrame(frame []byte) error
}

type wireFlow struct {
	client    wireEndpoint
	server    wireEndpoint
	gateway   [6]byte
	vlan      uint16
	mss       int
	tos       uint8
	ttl       [2]uint8
	window    [2]uint16
	broadcast bool
}

type wireTurn struct {
	fromClient bool
	data       []byte
}

type wireSide struct {
	local  wireEndpoint
	remote wireEndpoint
	seq    uint32
	ipID   uint16
	ttl    uint8
	window uint16
}

type wireSession struct {
	sink   wireFrameSink
	vlan   uint16
	mss    int
	tos    uint8
	client wireSide
	server wireSide
	buf    []byte
}

func writeWireSession(sink wireFrameSink, flow wireFlow, turns []wireTurn, r *rand.Rand) error {
	if flow.mss <= 0 {
		flow.mss = wireDefaultMSS
	}
	if flow.mss < wireMinMSS {
		return errors.New("wire: mss is too small")
	}
	client, server := flow.sides(r)
	s := &wireSession{sink: sink, vlan: flow.vlan, mss: flow.mss, tos: flow.tos, client: client, server: server}
	return s.run(turns)
}

func writeWireDatagrams(sink wireFrameSink, flow wireFlow, turns []wireTurn, maxPayload int, r *rand.Rand) error {
	client, server := flow.sides(r)
	var buf []byte
	for _, turn := range turns {
		from := &server
		if turn.fromClient {
			from = &client
		}
		if len(turn.data) > maxPayload {
			return fmt.Errorf("wire: udp datagram of %d bytes does not fit the mtu, at most %d", len(turn.data), maxPayload)
		}
		buf = appendWireDatagram(buf[:0], from.local, from.remote, flow.vlan, flow.tos, from.ttl, from.ipID, turn.data)
		from.ipID++
		if err := sink.WriteFrame(buf); err != nil {
			return err
		}
	}
	return nil
}

func writeWireICMP(sink wireFrameSink, flow wireFlow, payload []byte, maxPayload int, r *rand.Rand) error {
	if len(payload) > maxPayload {
		return fmt.Errorf("wire: icmp payload of %d bytes does not fit the mtu, at most %d", len(payload), maxPayload)
	}
	client, server := flow.sides(r)
	id, seq := uint16(r.Uint32()), uint16(r.Uint32())
	var buf []byte
	for _, reply := range []bool{false, true} {
		from, to := client, server
		typ := uint8(wireICMPEchoRequest)
		if reply {
			from, to = server, client
			typ = wireICMPEchoReply
		}
		buf = appendWireICMPEcho(buf[:0], from.local, to.local, flow.vlan, flow.tos, from.ttl, from.ipID, typ, 0, id, seq, payload)
		if err := sink.WriteFrame(buf); err != nil {
			return err
		}
	}
	return nil
}

func (f wireFlow) sides(r *rand.Rand) (wireSide, wireSide) {
	client, server := f.client, f.server
	if client.mac == ([6]byte{}) {
		client.mac = wireClientMAC(client.ip)
	}
	if server.mac == ([6]byte{}) {
		server.mac = f.gateway
	}
	fromClient := wireSide{
		local:  client,
		remote: server,
		seq:    r.Uint32(),
		ipID:   uint16(r.Uint32()),
		ttl:    cmp.Or(f.ttl[0], wireClientTTL),
		window: cmp.Or(f.window[0], wireClientWindow),
	}
	fromServer := wireSide{
		local:  server,
		remote: client,
		seq:    r.Uint32(),
		ipID:   uint16(r.Uint32()),
		ttl:    cmp.Or(f.ttl[1], wireServerTTL),
		window: cmp.Or(f.window[1], wireServerWindow),
	}
	if f.broadcast {
		fromClient.remote = wireEndpoint{mac: wireBroadcastMAC, ip: wireBroadcastIP, port: f.server.port}
		fromServer.remote = wireEndpoint{mac: wireBroadcastMAC, ip: wireBroadcastIP, port: f.client.port}
	}
	return fromClient, fromServer
}

func (s *wireSession) run(turns []wireTurn) error {
	if err := s.send(&s.client, 0, wireTCPFlagSYN, wireMSSOption(s.mss), nil); err != nil {
		return err
	}
	if err := s.send(&s.server, s.client.seq, wireTCPFlagSYN|wireTCPFlagACK, wireMSSOption(s.mss), nil); err != nil {
		return err
	}
	if err := s.send(&s.client, s.server.seq, wireTCPFlagACK, nil, nil); err != nil {
		return err
	}
	for _, turn := range turns {
		if err := s.transfer(turn); err != nil {
			return err
		}
	}
	if err := s.send(&s.client, s.server.seq, wireTCPFlagFIN|wireTCPFlagACK, nil, nil); err != nil {
		return err
	}
	if err := s.send(&s.server, s.client.seq, wireTCPFlagFIN|wireTCPFlagACK, nil, nil); err != nil {
		return err
	}
	return s.send(&s.client, s.server.seq, wireTCPFlagACK, nil, nil)
}

func (s *wireSession) transfer(turn wireTurn) error {
	from, to := &s.server, &s.client
	if turn.fromClient {
		from, to = &s.client, &s.server
	}
	data := turn.data
	for count := 1; len(data) > 0; count++ {
		size := min(len(data), s.mss)
		last := size == len(data)
		flags := uint8(wireTCPFlagACK)
		if last {
			flags |= wireTCPFlagPSH
		}
		if err := s.send(from, to.seq, flags, nil, data[:size]); err != nil {
			return err
		}
		data = data[size:]
		if last || count%wireAckEvery == 0 {
			if err := s.send(to, from.seq, wireTCPFlagACK, nil, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *wireSession) send(side *wireSide, ack uint32, flags uint8, options, payload []byte) error {
	seg := wireSegment{
		seq:     side.seq,
		ack:     ack,
		flags:   flags,
		window:  side.window,
		ipID:    side.ipID,
		ttl:     side.ttl,
		tos:     s.tos,
		options: options,
		payload: payload,
	}
	s.buf = appendWireFrame(s.buf[:0], side.local, side.remote, s.vlan, seg)
	side.ipID++
	side.seq += uint32(len(payload))
	if flags&(wireTCPFlagSYN|wireTCPFlagFIN) != 0 {
		side.seq++
	}
	return s.sink.WriteFrame(s.buf)
}
