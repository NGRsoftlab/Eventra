package protocol

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"strings"

	"epsgen/internal/config"
)

func BuildTLSConfig(cfg config.TLSConfig, address string) (*tls.Config, error) {
	out := &tls.Config{
		ServerName:         tlsServerName(cfg, address),
		InsecureSkipVerify: cfg.InsecureSkipVerify,
		MinVersion:         tls.VersionTLS12,
	}
	if ca := strings.TrimSpace(cfg.CACertPEM); ca != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(ca)) {
			return nil, fmt.Errorf("tls: ca_cert_pem does not contain a valid certificate")
		}
		out.RootCAs = pool
	}
	if cfg.HasClientCertificate() {
		cert, err := clientCertificate(cfg)
		if err != nil {
			return nil, err
		}
		out.Certificates = []tls.Certificate{cert}
	}
	return out, nil
}

func ValidateTLSConfig(cfg config.TLSConfig) error {
	if !cfg.Enabled && !cfg.HasMaterial() {
		return nil
	}
	if ca := strings.TrimSpace(cfg.CACertPEM); ca != "" {
		if !x509.NewCertPool().AppendCertsFromPEM([]byte(ca)) {
			return fmt.Errorf("tls: ca_cert_pem does not contain a valid certificate")
		}
	}
	if cfg.HasClientCertificate() {
		if _, err := clientCertificate(cfg); err != nil {
			return err
		}
	}
	return nil
}

func clientCertificate(cfg config.TLSConfig) (tls.Certificate, error) {
	certPEM := strings.TrimSpace(cfg.ClientCertPEM)
	keyPEM := strings.TrimSpace(cfg.ClientKeyPEM)
	if certPEM == "" {
		return tls.Certificate{}, fmt.Errorf("tls: client_key_pem is set without client_cert_pem")
	}
	if keyPEM == "" {
		return tls.Certificate{}, fmt.Errorf("tls: client_cert_pem is set without client_key_pem")
	}
	cert, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("tls: client certificate: %w", err)
	}
	return cert, nil
}

func tlsServerName(cfg config.TLSConfig, address string) string {
	name := strings.TrimSpace(cfg.ServerName)
	if name != "" {
		return name
	}
	if host, _, err := net.SplitHostPort(address); err == nil {
		return host
	}
	return strings.TrimSpace(address)
}
