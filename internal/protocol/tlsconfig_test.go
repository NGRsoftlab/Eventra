package protocol

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"

	"epsgen/internal/config"
)

func selfSignedPEM(t *testing.T) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "epsgen-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:         true,
		KeyUsage:     x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("MarshalECPrivateKey: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return string(certPEM), string(keyPEM)
}

func TestBuildTLSConfigWithMaterial(t *testing.T) {
	certPEM, keyPEM := selfSignedPEM(t)
	built, err := BuildTLSConfig(config.TLSConfig{
		Enabled:       true,
		CACertPEM:     certPEM,
		ClientCertPEM: certPEM,
		ClientKeyPEM:  keyPEM,
	}, "collector.local:6514")
	if err != nil {
		t.Fatalf("BuildTLSConfig() error = %v", err)
	}
	if built.RootCAs == nil {
		t.Fatal("RootCAs is nil, want the supplied CA")
	}
	if len(built.Certificates) != 1 {
		t.Fatalf("Certificates = %d, want 1", len(built.Certificates))
	}
	if built.ServerName != "collector.local" {
		t.Fatalf("ServerName = %q, want collector.local", built.ServerName)
	}
}

func TestBuildTLSConfigServerNameOverride(t *testing.T) {
	built, err := BuildTLSConfig(config.TLSConfig{Enabled: true, ServerName: "pinned.local"}, "10.0.0.1:6514")
	if err != nil {
		t.Fatalf("BuildTLSConfig() error = %v", err)
	}
	if built.ServerName != "pinned.local" {
		t.Fatalf("ServerName = %q, want pinned.local", built.ServerName)
	}
}

func TestValidateTLSConfig(t *testing.T) {
	certPEM, keyPEM := selfSignedPEM(t)
	if err := ValidateTLSConfig(config.TLSConfig{}); err != nil {
		t.Fatalf("empty config rejected: %v", err)
	}
	if err := ValidateTLSConfig(config.TLSConfig{Enabled: true}); err != nil {
		t.Fatalf("tls without certificates rejected: %v", err)
	}
	if err := ValidateTLSConfig(config.TLSConfig{Enabled: true, CACertPEM: "not a pem"}); err == nil {
		t.Fatal("broken CA accepted")
	}
	if err := ValidateTLSConfig(config.TLSConfig{Enabled: true, ClientCertPEM: certPEM}); err == nil {
		t.Fatal("client certificate without key accepted")
	}
	if err := ValidateTLSConfig(config.TLSConfig{Enabled: true, ClientKeyPEM: keyPEM}); err == nil {
		t.Fatal("client key without certificate accepted")
	}
	if err := ValidateTLSConfig(config.TLSConfig{
		Enabled: true, ClientCertPEM: certPEM, ClientKeyPEM: keyPEM,
	}); err != nil {
		t.Fatalf("valid client pair rejected: %v", err)
	}
}
