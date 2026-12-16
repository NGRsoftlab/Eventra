package servicetls

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"strings"

	"epsgen/internal/config"
)

func ClientConfig(cfg config.ServiceTLSConfig) (*tls.Config, error) {
	if !cfg.Enabled() {
		return nil, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	ca, cert, err := load(cfg)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		RootCAs:      ca,
		Certificates: []tls.Certificate{cert},
		ServerName:   strings.TrimSpace(cfg.ServerName),
		MinVersion:   tls.VersionTLS13,
	}, nil
}

func ServerConfig(cfg config.ServiceTLSConfig) (*tls.Config, error) {
	if !cfg.Enabled() {
		return nil, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	ca, cert, err := load(cfg)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		ClientCAs:    ca,
		ClientAuth:   tls.RequireAndVerifyClientCert,
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
	}, nil
}

func load(cfg config.ServiceTLSConfig) (*x509.CertPool, tls.Certificate, error) {
	caPEM, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("read service CA %s: %w", cfg.CAFile, err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, tls.Certificate{}, fmt.Errorf("service CA %s does not contain a certificate", cfg.CAFile)
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("load service certificate: %w", err)
	}
	return pool, cert, nil
}

func CertificateSerial(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read certificate %s: %w", path, err)
	}
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return "", fmt.Errorf("certificate %s is not PEM", path)
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", fmt.Errorf("parse certificate %s: %w", path, err)
	}
	return certificate.SerialNumber.Text(16), nil
}

func IdentityServerConfig(ca *x509.CertPool, cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAnyClientCert,
		MinVersion:   tls.VersionTLS13,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			_, err := VerifyIdentity(ca, rawCerts)
			return err
		},
	}
}

func VerifyIdentity(ca *x509.CertPool, rawCerts [][]byte) (*x509.Certificate, error) {
	if len(rawCerts) == 0 {
		return nil, fmt.Errorf("client certificate is required")
	}
	certificates := make([]*x509.Certificate, 0, len(rawCerts))
	for _, raw := range rawCerts {
		certificate, err := x509.ParseCertificate(raw)
		if err != nil {
			return nil, fmt.Errorf("parse client certificate: %w", err)
		}
		certificates = append(certificates, certificate)
	}
	intermediates := x509.NewCertPool()
	for _, certificate := range certificates[1:] {
		intermediates.AddCert(certificate)
	}
	_, err := certificates[0].Verify(x509.VerifyOptions{
		Roots:         ca,
		Intermediates: intermediates,
		KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil {
		return nil, fmt.Errorf("verify client certificate: %w", err)
	}
	return certificates[0], nil
}
