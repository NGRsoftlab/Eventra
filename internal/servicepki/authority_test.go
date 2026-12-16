package servicepki

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"epsgen/internal/config"
)

func TestAuthorityIssuesServerCertificateForDNSAndIP(t *testing.T) {
	caCert, caKey, caPEM := testCA(t)
	authority := &Authority{cert: caCert, key: caKey, certPEM: caPEM}
	bundle, err := authority.IssueServer("epsgen-generator-7", "generator.internal", "10.0.0.7:8081")
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(bundle.Cert)
	if block == nil {
		t.Fatal("server certificate is not PEM")
	}
	certificate, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(bundle.CA)
	if _, err := certificate.Verify(x509.VerifyOptions{
		Roots: pool, DNSName: "generator.internal", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}); err != nil {
		t.Fatalf("verify DNS certificate: %v", err)
	}
	if err := certificate.VerifyHostname("10.0.0.7"); err != nil {
		t.Fatalf("verify IP certificate: %v", err)
	}
	if len(bundle.Key) == 0 {
		t.Fatal("server private key is empty")
	}
}

func TestLoadRejectsMismatchedCAKey(t *testing.T) {
	_, _, caPEM := testCA(t)
	_, otherKey, _ := testCA(t)
	dir := t.TempDir()
	certPath := filepath.Join(dir, "ca.crt")
	keyPath := filepath.Join(dir, "ca.key")
	if err := os.WriteFile(certPath, caPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(otherKey)})
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(config.ServicePKIConfig{CACertFile: certPath, CAKeyFile: keyPath}); err == nil {
		t.Fatal("mismatched CA key was accepted")
	}
}

func testCA(t *testing.T) (*x509.Certificate, *rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return certificate, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
