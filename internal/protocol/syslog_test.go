package protocol

import (
	"bufio"
	"context"
	"crypto/tls"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"epsgen/internal/config"
)

func acceptOne(t *testing.T, ln net.Listener) chan []byte {
	t.Helper()
	received := make(chan []byte, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 4096)
		n, err := conn.Read(buf)
		if err != nil && n == 0 {
			return
		}
		received <- buf[:n]
	}()
	return received
}

func waitFrame(t *testing.T, received chan []byte) string {
	t.Helper()
	select {
	case frame := <-received:
		return string(frame)
	case <-time.After(5 * time.Second):
		t.Fatal("receiver did not get a frame")
		return ""
	}
}

func listenUDP(t *testing.T) (*net.UDPConn, string) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatalf("net.ListenUDP: %v", err)
	}
	return conn, conn.LocalAddr().String()
}

func readUDP(t *testing.T, conn *net.UDPConn) []byte {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, 65535)
	n, _, err := conn.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("ReadFromUDP: %v", err)
	}
	return buf[:n]
}

func TestSyslogSenderOctetFramingOverTCP(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer ln.Close()
	received := acceptOne(t, ln)

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportTCP,
		Target:    ln.Addr().String(),
		Syslog:    config.SyslogConfig{Framing: config.SyslogFramingOctet},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	message := "<13>1 2024-01-01T00:00:00Z host app - - - line one\nline two"
	if err := sender.Send(context.Background(), []byte(message+"\n")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	want := strconv.Itoa(len(message)) + " " + message
	if got := waitFrame(t, received); got != want {
		t.Fatalf("frame = %q, want %q", got, want)
	}
}

func TestSyslogSenderOctetFramingBatch(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer ln.Close()

	frames := make(chan string, 2)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		reader := bufio.NewReader(conn)
		for i := 0; i < 2; i++ {
			prefix, err := reader.ReadString(' ')
			if err != nil {
				return
			}
			size, err := strconv.Atoi(strings.TrimSpace(prefix))
			if err != nil {
				return
			}
			body := make([]byte, size)
			if _, err := io.ReadFull(reader, body); err != nil {
				return
			}
			frames <- string(body)
		}
	}()

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportTCP,
		Target:    ln.Addr().String(),
		Syslog:    config.SyslogConfig{Framing: config.SyslogFramingOctet},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	payloads := [][]byte{[]byte("first event\n"), []byte("second event")}
	sent, err := sender.SendBatch(context.Background(), payloads)
	if err != nil {
		t.Fatalf("SendBatch() error = %v", err)
	}
	if sent != len(payloads) {
		t.Fatalf("SendBatch() = %d, want %d", sent, len(payloads))
	}
	for _, want := range []string{"first event", "second event"} {
		select {
		case got := <-frames:
			if got != want {
				t.Fatalf("frame = %q, want %q", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("receiver did not get frame %q", want)
		}
	}
}

func TestSyslogSenderLFFramingKeepsNewline(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	defer ln.Close()
	received := acceptOne(t, ln)

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportTCP,
		Target:    ln.Addr().String(),
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte("plain event")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got := waitFrame(t, received); got != "plain event\n" {
		t.Fatalf("frame = %q, want %q", got, "plain event\n")
	}
}

func TestSyslogSenderOctetFramingRejectsUDP(t *testing.T) {
	_, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportUDP,
		Target:    "127.0.0.1:514",
		Syslog:    config.SyslogConfig{Framing: config.SyslogFramingOctet},
	})
	if err == nil {
		t.Fatal("NewSyslogSender(udp + octet) error = nil, want error")
	}
}

func TestSyslogSenderTruncatesUDPAndKeepsNewline(t *testing.T) {
	receiver, target := listenUDP(t)
	defer receiver.Close()

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportUDP,
		Target:    target,
		UDP: config.UDPConfig{
			MaxPayloadBytes: 5,
			OversizePolicy:  config.UDPOversizeTruncate,
		},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte("abcdef")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got := string(readUDP(t, receiver)); got != "abcd\n" {
		t.Fatalf("datagram = %q, want %q", got, "abcd\n")
	}
}

func TestSyslogSenderAllowsOversizedUDPToReachReceiver(t *testing.T) {
	receiver, target := listenUDP(t)
	defer receiver.Close()

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportUDP,
		Target:    target,
		UDP: config.UDPConfig{
			MaxPayloadBytes: 64,
			OversizePolicy:  config.UDPOversizeAllow,
		},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	payload := strings.Repeat("event-data-", 256)
	if err := sender.Send(context.Background(), []byte(payload)); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got := string(readUDP(t, receiver)); got != payload+"\n" {
		t.Fatalf("received datagram length = %d, want %d", len(got), len(payload)+1)
	}
}

func TestSyslogSenderRejectsOversizedUDPBatch(t *testing.T) {
	receiver, target := listenUDP(t)
	defer receiver.Close()

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportUDP,
		Target:    target,
		UDP: config.UDPConfig{
			MaxPayloadBytes: 5,
			OversizePolicy:  config.UDPOversizeError,
		},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	sent, err := sender.SendBatch(context.Background(), [][]byte{[]byte("ok"), []byte("abcdef"), []byte("fine")})
	if err == nil || !strings.Contains(err.Error(), "exceeds max_payload_bytes 5") {
		t.Fatalf("SendBatch() error = %v, want payload limit error", err)
	}
	if !IsOversize(err) {
		t.Fatalf("SendBatch() error = %v, want an oversize error", err)
	}
	if sent != 2 {
		t.Fatalf("SendBatch() sent = %d, want 2", sent)
	}
	for _, want := range []string{"ok\n", "fine\n"} {
		if got := string(readUDP(t, receiver)); got != want {
			t.Fatalf("datagram = %q, want %q", got, want)
		}
	}
}

func TestSyslogSenderOversizeErrorKeepsSenderUsable(t *testing.T) {
	receiver, target := listenUDP(t)
	defer receiver.Close()

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportUDP,
		Target:    target,
		UDP: config.UDPConfig{
			MaxPayloadBytes: 5,
			OversizePolicy:  config.UDPOversizeError,
		},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte("abcdef")); !IsOversize(err) {
		t.Fatalf("Send() error = %v, want an oversize error", err)
	}
	if err := sender.Send(context.Background(), []byte("ok")); err != nil {
		t.Fatalf("Send() after oversize error = %v", err)
	}
	if got := string(readUDP(t, receiver)); got != "ok\n" {
		t.Fatalf("datagram = %q, want %q", got, "ok\n")
	}
}

func TestSyslogSenderTruncatesUDPBatch(t *testing.T) {
	receiver, target := listenUDP(t)
	defer receiver.Close()

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportUDP,
		Target:    target,
		UDP: config.UDPConfig{
			MaxPayloadBytes: 5,
			OversizePolicy:  config.UDPOversizeTruncate,
		},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	sent, err := sender.SendBatch(context.Background(), [][]byte{[]byte("abcdef"), []byte("ok")})
	if err != nil {
		t.Fatalf("SendBatch() error = %v", err)
	}
	if sent != 2 {
		t.Fatalf("SendBatch() sent = %d, want 2", sent)
	}
	for _, want := range []string{"abcd\n", "ok\n"} {
		if got := string(readUDP(t, receiver)); got != want {
			t.Fatalf("datagram = %q, want %q", got, want)
		}
	}
}

func TestSyslogSenderOverTLS(t *testing.T) {
	cert := selfSignedCert(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer ln.Close()
	received := acceptOne(t, ln)

	sender, err := NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportTLS,
		Target:    ln.Addr().String(),
		TLS:       config.TLSConfig{Enabled: true, InsecureSkipVerify: true},
	})
	if err != nil {
		t.Fatalf("NewSyslogSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte("tls event")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got := waitFrame(t, received); got != "tls event\n" {
		t.Fatalf("frame = %q, want %q", got, "tls event\n")
	}
}

func TestSyslogSenderTLSVerifiesCertificate(t *testing.T) {
	cert := selfSignedCert(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
	}()

	_, err = NewSyslogSender(config.TargetConfig{
		Protocol:  "syslog",
		Transport: config.TransportTLS,
		Target:    ln.Addr().String(),
		TLS:       config.TLSConfig{Enabled: true},
	})
	if err == nil {
		t.Fatal("NewSyslogSender(self-signed without skip verify) error = nil, want error")
	}
}

func TestRawSenderOverTLS(t *testing.T) {
	cert := selfSignedCert(t)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}})
	if err != nil {
		t.Fatalf("tls.Listen: %v", err)
	}
	defer ln.Close()
	received := acceptOne(t, ln)

	sender, err := NewRawSender(config.TargetConfig{
		Protocol:  "raw",
		Transport: config.TransportTLS,
		Target:    ln.Addr().String(),
		TLS:       config.TLSConfig{Enabled: true, InsecureSkipVerify: true},
	})
	if err != nil {
		t.Fatalf("NewRawSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte("raw over tls")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got := waitFrame(t, received); got != "raw over tls" {
		t.Fatalf("frame = %q, want %q", got, "raw over tls")
	}
}

func TestRawSenderLimitsDecodedUDPPayload(t *testing.T) {
	receiver, target := listenUDP(t)
	defer receiver.Close()

	sender, err := NewRawSender(config.TargetConfig{
		Protocol:  "raw",
		Transport: config.TransportUDP,
		Target:    target,
		Raw:       config.RawConfig{Encoding: "hex"},
		UDP: config.UDPConfig{
			MaxPayloadBytes: 3,
			OversizePolicy:  config.UDPOversizeTruncate,
		},
	})
	if err != nil {
		t.Fatalf("NewRawSender() error = %v", err)
	}
	defer sender.Close()

	if err := sender.Send(context.Background(), []byte("41424344")); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got := string(readUDP(t, receiver)); got != "ABC" {
		t.Fatalf("datagram = %q, want %q", got, "ABC")
	}
}

func TestRawSenderAllowsOversizedUDPToReachReceiver(t *testing.T) {
	receiver, target := listenUDP(t)
	defer receiver.Close()

	sender, err := NewRawSender(config.TargetConfig{
		Protocol:  "raw",
		Transport: config.TransportUDP,
		Target:    target,
		UDP: config.UDPConfig{
			MaxPayloadBytes: 64,
			OversizePolicy:  config.UDPOversizeAllow,
		},
	})
	if err != nil {
		t.Fatalf("NewRawSender() error = %v", err)
	}
	defer sender.Close()

	payload := strings.Repeat("raw-data-", 384)
	if err := sender.Send(context.Background(), []byte(payload)); err != nil {
		t.Fatalf("Send() error = %v", err)
	}
	if got := string(readUDP(t, receiver)); got != payload {
		t.Fatalf("received datagram length = %d, want %d", len(got), len(payload))
	}
}
