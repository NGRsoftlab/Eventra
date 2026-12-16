package protocol

import (
	"context"
	"encoding/binary"
	"io"
	"time"

	"epsgen/internal/config"
)

const (
	wirePCAPMagic      = 0xa1b2c3d4
	wirePCAPSnapLen    = 262144
	wirePCAPLinkEther  = 1
	wirePCAPHeaderSize = 24
	wirePCAPRecordSize = 16
	wirePCAPVersionMaj = 2
	wirePCAPVersionMin = 4
	wirePCAPMTU        = 1500
)

type WireSession struct {
	Target  config.TargetConfig
	Payload []byte
}

func WriteWirePCAP(w io.Writer, sessions []WireSession, now func() time.Time) error {
	writer, err := newWirePCAPWriter(w, now)
	if err != nil {
		return err
	}
	for _, session := range sessions {
		sender, err := newWireSender(session.Target, nil)
		if err != nil {
			return err
		}
		if err := sender.attach(wirePCAPLink{writer}, session.Target.Wire.MSS); err != nil {
			return err
		}
		if err := sender.Send(context.Background(), session.Payload); err != nil {
			return err
		}
	}
	return nil
}

type wirePCAPLink struct {
	*wirePCAPWriter
}

func (wirePCAPLink) MTU() int     { return wirePCAPMTU }
func (wirePCAPLink) Close() error { return nil }

type wirePCAPWriter struct {
	w      io.Writer
	now    func() time.Time
	header [wirePCAPRecordSize]byte
}

func newWirePCAPWriter(w io.Writer, now func() time.Time) (*wirePCAPWriter, error) {
	if now == nil {
		now = time.Now
	}
	var header [wirePCAPHeaderSize]byte
	binary.LittleEndian.PutUint32(header[0:4], wirePCAPMagic)
	binary.LittleEndian.PutUint16(header[4:6], wirePCAPVersionMaj)
	binary.LittleEndian.PutUint16(header[6:8], wirePCAPVersionMin)
	binary.LittleEndian.PutUint32(header[16:20], wirePCAPSnapLen)
	binary.LittleEndian.PutUint32(header[20:24], wirePCAPLinkEther)
	if _, err := w.Write(header[:]); err != nil {
		return nil, err
	}
	return &wirePCAPWriter{w: w, now: now}, nil
}

func (p *wirePCAPWriter) WriteFrame(frame []byte) error {
	ts := p.now()
	binary.LittleEndian.PutUint32(p.header[0:4], uint32(ts.Unix()))
	binary.LittleEndian.PutUint32(p.header[4:8], uint32(ts.Nanosecond()/1000))
	binary.LittleEndian.PutUint32(p.header[8:12], uint32(len(frame)))
	binary.LittleEndian.PutUint32(p.header[12:16], uint32(len(frame)))
	if _, err := p.w.Write(p.header[:]); err != nil {
		return err
	}
	_, err := p.w.Write(frame)
	return err
}
