package hostupdate

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifyLocalPackage(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	packagePath := filepath.Join(dir, "epsgen_1.0.2_amd64.deb")
	contents := []byte("signed package contents")
	if err := os.WriteFile(packagePath, contents, 0600); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(contents)
	manifest := Manifest{
		Version: "1.0.2",
		Package: filepath.Base(packagePath),
		SHA256:  hex.EncodeToString(hash[:]),
		Size:    int64(len(contents)),
	}
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, "manifest.json")
	signaturePath := manifestPath + ".sig"
	if err := os.WriteFile(manifestPath, manifestBytes, 0600); err != nil {
		t.Fatal(err)
	}
	signature := hex.EncodeToString(ed25519.Sign(privateKey, manifestBytes))
	if err := os.WriteFile(signaturePath, []byte(signature), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyLocalPackage(manifestPath, signaturePath, hex.EncodeToString(publicKey), packagePath); err != nil {
		t.Fatalf("valid package rejected: %v", err)
	}
	if err := os.WriteFile(packagePath, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyLocalPackage(manifestPath, signaturePath, hex.EncodeToString(publicKey), packagePath); err == nil {
		t.Fatal("tampered package accepted")
	}
}

func TestVerifyLocalPackageRejectsBadSignature(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	packagePath := filepath.Join(dir, "package.deb")
	if err := os.WriteFile(packagePath, []byte("package"), 0600); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(manifestPath, []byte(`{"version":"1.0.2"}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPublic, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifestBytes, _ := os.ReadFile(manifestPath)
	signaturePath := manifestPath + ".sig"
	if err := os.WriteFile(signaturePath, []byte(hex.EncodeToString(ed25519.Sign(privateKey, manifestBytes))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyLocalPackage(manifestPath, signaturePath, hex.EncodeToString(otherPublic), packagePath); err == nil {
		t.Fatal("signature from another key accepted")
	}
}
