package protocol

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"time"

	"epsgen/internal/config"
)

const (
	tcpStreamWriteDeadline        = 500 * time.Millisecond
	tcpStreamReconnectCooldown    = 200 * time.Millisecond
	tcpStreamReconnectDialTimeout = 1 * time.Second
)

type tcpStream struct {
	name             string
	network          string
	target           config.TargetConfig
	writeTimeout     time.Duration
	conn             net.Conn
	reconnects       uint64
	lastReconnectAt  time.Time
	lastReconnectErr error
}

func newTCPStream(name string, target config.TargetConfig) (*tcpStream, error) {
	conn, err := dialStream(target, 5*time.Second)
	if err != nil {
		return nil, err
	}
	writeTimeout := target.SendTimeout
	if writeTimeout <= 0 {
		writeTimeout = tcpStreamWriteDeadline
	}
	return &tcpStream{name: name, network: streamNetwork(target), target: target, writeTimeout: writeTimeout, conn: conn}, nil
}

func streamNetwork(target config.TargetConfig) string {
	if config.IsTLSTransport(target.Transport) {
		return config.TransportTLS
	}
	return config.TransportTCP
}

func (s *tcpStream) deadline(ctx context.Context) time.Time {
	if deadline, ok := ctx.Deadline(); ok {
		return deadline
	}
	return time.Now().Add(s.writeTimeout)
}

func (s *tcpStream) write(ctx context.Context, framed []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.conn == nil {
		if err := s.reconnect(); err != nil {
			return err
		}
	}
	_ = s.conn.SetWriteDeadline(s.deadline(ctx))
	_, err := s.conn.Write(framed)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		s.markBroken(err)
	}
	return err
}

func (s *tcpStream) writeAll(ctx context.Context, framed []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.conn == nil {
		if err := s.reconnect(); err != nil {
			return err
		}
	}
	conn := s.conn
	if err := conn.SetWriteDeadline(s.deadline(ctx)); err != nil {
		return err
	}
	cancelDone := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.SetWriteDeadline(time.Now())
		close(cancelDone)
	})
	defer func() {
		if !stopCancel() {
			<-cancelDone
		}
	}()
	for len(framed) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		written, err := conn.Write(framed)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			s.markBroken(err)
			return err
		}
		if written <= 0 {
			err := io.ErrShortWrite
			s.markBroken(err)
			return err
		}
		framed = framed[written:]
	}
	return nil
}

func (s *tcpStream) markBroken(cause error) {
	if s.conn != nil {
		_ = s.conn.Close()
		s.conn = nil
	}
	s.reconnects++
	log.Printf("%s %s sender connection broken target=%q reconnect_count=%d error=%q",
		s.name, s.network, s.target.Target, s.reconnects, cause)
}

func (s *tcpStream) reconnect() error {
	now := time.Now()
	if !s.lastReconnectAt.IsZero() && now.Sub(s.lastReconnectAt) < tcpStreamReconnectCooldown {
		if s.lastReconnectErr != nil {
			return s.lastReconnectErr
		}
		return fmt.Errorf("%s %s sender reconnect cooling down for target %q", s.name, s.network, s.target.Target)
	}
	s.lastReconnectAt = now
	conn, err := dialStream(s.target, tcpStreamReconnectDialTimeout)
	if err != nil {
		s.lastReconnectErr = err
		log.Printf("%s %s sender reconnect failed target=%q error=%q",
			s.name, s.network, s.target.Target, err)
		return err
	}
	s.lastReconnectErr = nil
	log.Printf("%s %s sender reconnected target=%q reconnect_count=%d",
		s.name, s.network, s.target.Target, s.reconnects)
	s.conn = conn
	return nil
}

func (s *tcpStream) close() error {
	if s.conn == nil {
		return nil
	}
	return s.conn.Close()
}
