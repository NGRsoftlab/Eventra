package protocol

import (
	"crypto/tls"
	"net"
	"strings"
	"time"

	"epsgen/internal/config"
)

func dialWithTarget(network string, target config.TargetConfig) (net.Conn, error) {
	return dialWithTargetTimeout(network, target, 5*time.Second)
}

func dialStream(target config.TargetConfig, timeout time.Duration) (net.Conn, error) {
	if !config.IsTLSTransport(target.Transport) {
		return dialWithTargetTimeout("tcp", target, timeout)
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   timeout,
		LocalAddr: localAddr("tcp", target.SourcePort),
	}
	tlsConfig, err := BuildTLSConfig(target.TLS, target.Target)
	if err != nil {
		return nil, err
	}
	return tls.DialWithDialer(dialer, "tcp", target.Target, tlsConfig)
}

func dialWithTargetTimeout(network string, target config.TargetConfig, timeout time.Duration) (net.Conn, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialer := &net.Dialer{
		Timeout:   timeout,
		LocalAddr: localAddr(network, target.SourcePort),
	}
	return dialer.Dial(network, target.Target)
}

func localAddr(network string, port int) net.Addr {
	if port <= 0 {
		return nil
	}
	switch strings.ToLower(network) {
	case "tcp", "tcp4", "tcp6":
		return &net.TCPAddr{Port: port}
	case "udp", "udp4", "udp6":
		return &net.UDPAddr{Port: port}
	default:
		return nil
	}
}
