//go:build linux

package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	wireLoadRingBlockSize = 4096
	wireLoadRingFrames    = 1024
	wireLoadRingHdrLen    = 32
	wireLoadRingBatch     = 128
	wireLoadRingPollSpins = 200
	wireLoadRingPollSleep = 20 * time.Microsecond
	wireLoadNoBufferTries = 20
	wireLoadNoBufferPause = 200 * time.Microsecond
)

const (
	wireLoadStatusAvailable   = 0
	wireLoadStatusSendRequest = 1
)

type wireLoadRing struct {
	fd      int
	ifindex int
	blocks  int
	ring    []byte
	head    int
	pending int
}

func openWireLoadSink(name string, frameSize int) (WireLoadSink, error) {
	ring, ringErr := openWireLoadRing(name, frameSize)
	if ringErr == nil {
		return ring, nil
	}
	datagram, err := openWireLoadDatagram(name)
	if err != nil {
		return nil, fmt.Errorf("wire_load: %v; sendto fallback: %w", ringErr, err)
	}
	return datagram, nil
}

func openWireLoadRing(name string, frameSize int) (*wireLoadRing, error) {
	ifi, err := wireLoadInterface(name)
	if err != nil {
		return nil, err
	}
	if frameSize+wireLoadRingHdrLen > wireLoadRingBlockSize {
		return nil, fmt.Errorf("wire_load: frame of %d bytes does not fit the ring block", frameSize)
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("wire_load: open packet socket (CAP_NET_RAW is required): %w", err)
	}
	closeFD := true
	defer func() {
		if closeFD {
			_ = unix.Close(fd)
		}
	}()
	if err := unix.SetsockoptInt(fd, unix.SOL_PACKET, unix.PACKET_VERSION, unix.TPACKET_V2); err != nil {
		return nil, fmt.Errorf("wire_load: packet version v2: %w", err)
	}
	req := unix.TpacketReq{
		Block_size: wireLoadRingBlockSize,
		Block_nr:   wireLoadRingFrames,
		Frame_size: wireLoadRingBlockSize,
		Frame_nr:   wireLoadRingFrames,
	}
	if err := unix.SetsockoptTpacketReq(fd, unix.SOL_PACKET, unix.PACKET_TX_RING, &req); err != nil {
		return nil, fmt.Errorf("wire_load: tx ring: %w", err)
	}
	_ = unix.SetsockoptInt(fd, unix.SOL_PACKET, unix.PACKET_QDISC_BYPASS, 1)
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Ifindex: ifi.Index, Protocol: wireHostToNet(wireEtherTypeIPv4)}); err != nil {
		return nil, fmt.Errorf("wire_load: bind %s: %w", ifi.Name, err)
	}
	ring, err := unix.Mmap(fd, 0, wireLoadRingBlockSize*wireLoadRingFrames, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("wire_load: mmap tx ring: %w", err)
	}
	closeFD = false
	return &wireLoadRing{fd: fd, ifindex: ifi.Index, blocks: wireLoadRingFrames, ring: ring}, nil
}

func (r *wireLoadRing) Name() string {
	return "ring"
}

func (r *wireLoadRing) slot(index int) ([]byte, []byte) {
	offset := index * wireLoadRingBlockSize
	block := r.ring[offset : offset+wireLoadRingBlockSize]
	return block[:wireLoadRingHdrLen], block[wireLoadRingHdrLen:]
}

func (r *wireLoadRing) status(index int) uint32 {
	offset := index * wireLoadRingBlockSize
	return binary.NativeEndian.Uint32(r.ring[offset : offset+4])
}

func (r *wireLoadRing) Send(frame []byte) error {
	index := r.head
	if r.status(index) != wireLoadStatusAvailable {
		if err := r.Flush(); err != nil {
			return err
		}
		for spin := 0; r.status(index) != wireLoadStatusAvailable; spin++ {
			if spin >= wireLoadRingPollSpins {
				time.Sleep(wireLoadRingPollSleep)
				spin = 0
			} else {
				runtime.Gosched()
			}
		}
	}
	hdr, data := r.slot(index)
	if len(frame) > len(data) {
		return fmt.Errorf("wire_load: frame of %d bytes does not fit the ring slot", len(frame))
	}
	copy(data, frame)
	binary.NativeEndian.PutUint32(hdr[4:8], uint32(len(frame)))
	binary.NativeEndian.PutUint32(hdr[0:4], wireLoadStatusSendRequest)
	r.head++
	if r.head >= r.blocks {
		r.head = 0
	}
	r.pending++
	if r.pending >= wireLoadRingBatch {
		return r.Flush()
	}
	return nil
}

func (r *wireLoadRing) Flush() error {
	if r.pending == 0 {
		return nil
	}
	for {
		err := unix.Sendto(r.fd, nil, 0, nil)
		switch {
		case err == nil:
			r.pending = 0
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		default:
			return fmt.Errorf("wire_load: ring send: %w", err)
		}
	}
}

func (r *wireLoadRing) Close() error {
	var err error
	if r.ring != nil {
		err = unix.Munmap(r.ring)
		r.ring = nil
	}
	if r.fd >= 0 {
		if closeErr := unix.Close(r.fd); err == nil {
			err = closeErr
		}
		r.fd = -1
	}
	return err
}

type wireLoadDatagram struct {
	fd      int
	ifindex int
}

func openWireLoadDatagram(name string) (*wireLoadDatagram, error) {
	ifi, err := wireLoadInterface(name)
	if err != nil {
		return nil, err
	}
	fd, err := unix.Socket(unix.AF_PACKET, unix.SOCK_RAW|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("wire_load: open packet socket (CAP_NET_RAW is required): %w", err)
	}
	if err := unix.Bind(fd, &unix.SockaddrLinklayer{Ifindex: ifi.Index, Protocol: wireHostToNet(unix.ETH_P_ALL)}); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("wire_load: bind %s: %w", ifi.Name, err)
	}
	return &wireLoadDatagram{fd: fd, ifindex: ifi.Index}, nil
}

func (d *wireLoadDatagram) Name() string {
	return "sendto"
}

func (d *wireLoadDatagram) Flush() error {
	return nil
}

func (d *wireLoadDatagram) Send(frame []byte) error {
	address := &unix.SockaddrLinklayer{
		Ifindex:  d.ifindex,
		Protocol: wireHostToNet(binary.BigEndian.Uint16(frame[wireEtherTypeStart:])),
	}
	for try := 0; ; try++ {
		err := unix.Sendto(d.fd, frame, 0, address)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, syscall.EINTR):
		case errors.Is(err, syscall.ENOBUFS) && try < wireLoadNoBufferTries:
			time.Sleep(wireLoadNoBufferPause)
		default:
			return fmt.Errorf("wire_load: send: %w", err)
		}
	}
}

func (d *wireLoadDatagram) Close() error {
	if d.fd < 0 {
		return nil
	}
	err := unix.Close(d.fd)
	d.fd = -1
	return err
}

func wireLoadInterface(name string) (*net.Interface, error) {
	ifi, err := net.InterfaceByName(name)
	if err != nil {
		return nil, fmt.Errorf("wire_load: interface %s: %w", name, err)
	}
	if ifi.Flags&net.FlagLoopback != 0 {
		return nil, fmt.Errorf("wire_load: %s is a loopback interface", name)
	}
	if ifi.Flags&net.FlagUp == 0 {
		return nil, fmt.Errorf("wire_load: interface %s is down", ifi.Name)
	}
	return ifi, nil
}
