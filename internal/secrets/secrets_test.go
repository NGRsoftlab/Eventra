package secrets

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func testKeyring(t *testing.T) *Keyring {
	t.Helper()
	key := make([]byte, keyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		t.Fatalf("read random key: %v", err)
	}
	keyring, err := NewForTesting(key)
	if err != nil {
		t.Fatalf("new keyring: %v", err)
	}
	return keyring
}

func TestSealOpenRoundTrip(t *testing.T) {
	keyring := testKeyring(t)
	plaintext := []byte(`{"auth":{"token":"super-secret"}}`)

	sealed, err := keyring.Seal(plaintext)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if bytes.Contains(sealed, []byte("super-secret")) {
		t.Fatal("ciphertext still contains the plaintext token")
	}

	opened, err := keyring.Open(sealed)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if !bytes.Equal(opened, plaintext) {
		t.Fatalf("round trip = %q, want %q", opened, plaintext)
	}
}

func TestSealChunkRoundTrip(t *testing.T) {
	keyring := testKeyring(t)
	plaintext := bytes.Repeat([]byte("attachment payload "), 64)

	sealed, err := keyring.SealChunk(plaintext)
	if err != nil {
		t.Fatalf("seal chunk: %v", err)
	}
	if bytes.Contains(sealed, plaintext) {
		t.Fatal("ciphertext still contains the plaintext")
	}

	opened, err := keyring.OpenChunk(sealed)
	if err != nil {
		t.Fatalf("open chunk: %v", err)
	}
	if !bytes.Equal(opened, plaintext) {
		t.Fatal("chunk round trip mismatch")
	}
}

func TestOpenChunkRejectsMalformedCiphertext(t *testing.T) {
	keyring := testKeyring(t)
	if _, err := keyring.OpenChunk([]byte{1, 2, 3}); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("short chunk error = %v, want ErrBadCiphertext", err)
	}
	sealed, err := keyring.SealChunk([]byte("payload"))
	if err != nil {
		t.Fatalf("seal chunk: %v", err)
	}
	sealed[len(sealed)-1] ^= 0xff
	if _, err := keyring.OpenChunk(sealed); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("tampered chunk error = %v, want ErrBadCiphertext", err)
	}
}

func TestSealUsesFreshNonce(t *testing.T) {
	keyring := testKeyring(t)
	plaintext := []byte("same value twice")

	first, err := keyring.Seal(plaintext)
	if err != nil {
		t.Fatalf("first seal: %v", err)
	}
	second, err := keyring.Seal(plaintext)
	if err != nil {
		t.Fatalf("second seal: %v", err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("two seals of the same plaintext are identical, nonce is being reused")
	}
}

func TestOpenRejectsTamperedCiphertext(t *testing.T) {
	keyring := testKeyring(t)
	sealed, err := keyring.Seal([]byte("value"))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}

	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := keyring.Open(tampered); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("open tampered = %v, want ErrBadCiphertext", err)
	}

	wrongVersion := append([]byte(nil), sealed...)
	wrongVersion[0] = 0x09
	if _, err := keyring.Open(wrongVersion); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("open wrong version = %v, want ErrBadCiphertext", err)
	}

	if _, err := keyring.Open([]byte("short")); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("open short = %v, want ErrBadCiphertext", err)
	}
}

func TestOpenRejectsForeignKey(t *testing.T) {
	sealed, err := testKeyring(t).Seal([]byte("value"))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if _, err := testKeyring(t).Open(sealed); !errors.Is(err, ErrBadCiphertext) {
		t.Fatalf("open with a different key = %v, want ErrBadCiphertext", err)
	}
}

func TestNilKeyringReportsMissingConfiguration(t *testing.T) {
	var keyring *Keyring
	if _, err := keyring.Seal([]byte("value")); !errors.Is(err, ErrNoKeyring) {
		t.Fatalf("seal on nil keyring = %v, want ErrNoKeyring", err)
	}
	if _, err := keyring.Open([]byte("value")); !errors.Is(err, ErrNoKeyring) {
		t.Fatalf("open on nil keyring = %v, want ErrNoKeyring", err)
	}
}

func TestLoadPrefersEnvOverFile(t *testing.T) {
	key := make([]byte, keyBytes)
	for i := range key {
		key[i] = byte(i)
	}
	dir := t.TempDir()
	t.Setenv("EPSGEN_SECRET_KEY", hex.EncodeToString(key))
	t.Setenv("EPSGEN_SECRET_KEY_FILE", filepath.Join(dir, "secret.key"))

	keyring, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	sealed, err := keyring.Seal([]byte("value"))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}

	expected, err := NewForTesting(key)
	if err != nil {
		t.Fatalf("new keyring: %v", err)
	}
	if _, err := expected.Open(sealed); err != nil {
		t.Fatalf("env key was not the one used: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "secret.key")); !os.IsNotExist(err) {
		t.Fatal("a key file was created even though the env supplied a key")
	}
}

func TestLoadReadsKeyFileWithoutCreatingIt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.key")
	key := make([]byte, keyBytes)
	for i := range key {
		key[i] = byte(i + 7)
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		t.Fatalf("write key file: %v", err)
	}
	t.Setenv("EPSGEN_SECRET_KEY", "")
	t.Setenv("EPSGEN_SECRET_KEY_FILE", path)

	keyring, err := Load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	sealed, err := keyring.Seal([]byte("value"))
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	expected, err := NewForTesting(key)
	if err != nil {
		t.Fatalf("new keyring: %v", err)
	}
	if _, err := expected.Open(sealed); err != nil {
		t.Fatalf("key file was not the one used: %v", err)
	}
}

func TestLoadFailsWhenNoKeyIsProvisioned(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing", "secret.key")
	t.Setenv("EPSGEN_SECRET_KEY", "")
	t.Setenv("EPSGEN_SECRET_KEY_FILE", path)

	if _, err := Load(); !errors.Is(err, ErrNoKeyring) {
		t.Fatalf("load without a provisioned key = %v, want ErrNoKeyring", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatal("Load created the key directory, provisioning is the installer's job")
	}
}

func TestKeyFilePathIgnoresHomeAndUsesStateDir(t *testing.T) {
	t.Setenv("EPSGEN_SECRET_KEY_FILE", "")
	t.Setenv("EPSGEN_STATE_DIR", "")
	t.Setenv("EPSGEN_HOME", "/workspace")
	if got := keyFilePath(); got != filepath.Join(DefaultStateDir, "secret.key") {
		t.Fatalf("keyFilePath() = %q, want it under %s regardless of EPSGEN_HOME", got, DefaultStateDir)
	}

	t.Setenv("EPSGEN_STATE_DIR", "/srv/state")
	if got := keyFilePath(); got != filepath.Join("/srv/state", "secret.key") {
		t.Fatalf("EPSGEN_STATE_DIR ignored: %q", got)
	}

	t.Setenv("EPSGEN_SECRET_KEY_FILE", "/explicit/key")
	if got := keyFilePath(); got != "/explicit/key" {
		t.Fatalf("EPSGEN_SECRET_KEY_FILE did not win: %q", got)
	}
}

func TestDecodeKeyAcceptsHexAndBase64AndRejectsWrongLength(t *testing.T) {
	key := make([]byte, keyBytes)
	for i := range key {
		key[i] = byte(i + 1)
	}
	for name, encoded := range map[string]string{
		"hex":    hex.EncodeToString(key),
		"base64": "AQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyA=",
	} {
		decoded, err := decodeKey(encoded)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(decoded, key) {
			t.Fatalf("%s decoded to %x", name, decoded)
		}
	}
	if _, err := decodeKey("abcd"); err == nil {
		t.Fatal("a 2-byte key was accepted")
	}
}
