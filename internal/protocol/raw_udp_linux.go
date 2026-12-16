//go:build linux

package protocol

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"sync/atomic"
	"syscall"
)

type rawUDPSender struct {
	conn        *net.IPConn
	target      *net.UDPAddr
	destination *net.IPAddr
	mtu         int
	nextID      atomic.Uint32
}

func newRawUDPSender(target string) (*rawUDPSender, error) {
	addr, err := net.ResolveUDPAddr("udp4", target)
	if err != nil {
		return nil, err
	}
	if addr.IP == nil {
		return nil, fmt.Errorf("resolve target %q: missing IPv4 address", target)
	}
	conn, err := net.ListenIP("ip4:udp", nil)
	if err != nil {
		return nil, fmt.Errorf("open raw udp socket: %w", err)
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("access raw udp socket: %w", err)
	}
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		optionErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_HDRINCL, 1)
	}); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("control raw udp socket: %w", err)
	}
	if optionErr != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("set IP_HDRINCL: %w", optionErr)
	}
	sender := &rawUDPSender{
		conn:        conn,
		target:      addr,
		destination: &net.IPAddr{IP: addr.IP},
		mtu:         routeMTU(addr),
	}
	sender.nextID.Store(rand.Uint32())
	return sender, nil
}

func routeMTU(addr *net.UDPAddr) int {
	conn, err := net.DialUDP("udp4", nil, addr)
	if err != nil {
		return defaultRawMTU
	}
	defer conn.Close()
	raw, err := conn.SyscallConn()
	if err != nil {
		return defaultRawMTU
	}
	mtu := defaultRawMTU
	_ = raw.Control(func(fd uintptr) {
		if value, err := syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_MTU); err == nil && value >= minRawMTU {
			mtu = value
		}
	})
	return mtu
}

func (s *rawUDPSender) Send(ctx context.Context, payload []byte, sourceIP string, sourcePort int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	src := net.ParseIP(sourceIP).To4()
	if src == nil {
		return fmt.Errorf("source ip %q is not IPv4", sourceIP)
	}
	dst := s.target.IP.To4()
	if dst == nil {
		return fmt.Errorf("target ip %q is not IPv4", s.target.IP.String())
	}
	if sourcePort <= 0 {
		sourcePort = 40000 + rand.Intn(20000)
	}
	id := uint16(s.nextID.Add(1))
	return writeRawUDPFragments(src, dst, sourcePort, s.target.Port, id, s.mtu, payload, func(packet []byte) error {
		_, err := s.conn.WriteToIP(packet, s.destination)
		return err
	})
}

func (s *rawUDPSender) Close() error {
	if s == nil || s.conn == nil {
		return nil
	}
	err := s.conn.Close()
	s.conn = nil
	return err
}
