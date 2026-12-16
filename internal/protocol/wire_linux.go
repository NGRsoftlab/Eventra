//go:build linux

package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
)

const (
	wireRouteTable     = "/proc/net/route"
	wireNoBufferTries  = 20
	wireNoBufferPause  = 200 * time.Microsecond
	wireEtherTypeStart = 12
)

type wirePacketLink struct {
	fd      int
	ifindex int
	mtu     int
}

func openWirePacketLink(name string) (wireLink, error) {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("wire: interface %s: %w", name, err)
	}
	table, err := os.ReadFile(wireRouteTable)
	if err != nil {
		return nil, fmt.Errorf("wire: read %s: %w", wireRouteTable, err)
	}
	if err := checkWireInterface(ifi.Name, ifi.Flags, parseDefaultRoutes(string(table))); err != nil {
		return nil, err
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("wire: open packet socket (CAP_NET_RAW is required): %w", err)
	}
	return &wirePacketLink{fd: fd, ifindex: ifi.Index, mtu: ifi.MTU}, nil
}

func (l *wirePacketLink) MTU() int {
	return l.mtu
}

func (l *wirePacketLink) WriteFrame(frame []byte) error {
	address := &syscall.SockaddrLinklayer{
		Ifindex:  l.ifindex,
		Protocol: wireHostToNet(binary.BigEndian.Uint16(frame[wireEtherTypeStart:])),
	}
	for try := 0; ; try++ {
		err := syscall.Sendto(l.fd, frame, 0, address)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
		case errors.Is(err, syscall.ENOBUFS) && try < wireNoBufferTries:
			time.Sleep(wireNoBufferPause)
		default:
			return fmt.Errorf("wire: write frame: %w", err)
		}
	}
}

func (l *wirePacketLink) Close() error {
	return syscall.Close(l.fd)
}

func wireHostToNet(value uint16) uint16 {
	var buf [2]byte
	binary.BigEndian.PutUint16(buf[:], value)
	return binary.NativeEndian.Uint16(buf[:])
}
