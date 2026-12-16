package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
)

const (
	envelopeVersion = 1
	keyBytes        = 32
)

const DefaultStateDir = "/var/lib/epsgen"

var (
	ErrNoKeyring     = errors.New("encryption keyring is not configured")
	ErrBadCiphertext = errors.New("ciphertext is malformed or was encrypted with a different key")
)

type Keyring struct {
	aead cipher.AEAD
}

func Load() (*Keyring, error) {
	if raw := strings.TrimSpace(os.Getenv("EPSGEN_SECRET_KEY")); raw != "" {
		key, err := decodeKey(raw)
		if err != nil {
			return nil, fmt.Errorf("EPSGEN_SECRET_KEY: %w", err)
		}
		log.Printf("secrets: using encryption key from EPSGEN_SECRET_KEY")
		return newKeyring(key)
	}

	path := keyFilePath()
	key, err := readKeyFile(path)
	switch {
	case err == nil:
		log.Printf("secrets: using encryption key from %s", path)
		return newKeyring(key)
	case os.IsNotExist(err):
		return nil, fmt.Errorf("%w: EPSGEN_SECRET_KEY is unset and no key file at %s", ErrNoKeyring, path)
	default:
		return nil, err
	}
}

func keyFilePath() string {
	if raw := strings.TrimSpace(os.Getenv("EPSGEN_SECRET_KEY_FILE")); raw != "" {
		return raw
	}
	dir := strings.TrimSpace(os.Getenv("EPSGEN_STATE_DIR"))
	if dir == "" {
		dir = DefaultStateDir
	}
	return filepath.Join(dir, "secret.key")
}

func readKeyFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	key, err := decodeKey(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, fmt.Errorf("read key file %s: %w", path, err)
	}
	return key, nil
}

func decodeKey(raw string) ([]byte, error) {
	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == keyBytes {
		return decoded, nil
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := encoding.DecodeString(raw); err == nil && len(decoded) == keyBytes {
			return decoded, nil
		}
	}
	return nil, fmt.Errorf("key must be %d bytes encoded as hex or base64", keyBytes)
}

func newKeyring(key []byte) (*Keyring, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init gcm: %w", err)
	}
	return &Keyring{aead: aead}, nil
}

func NewForTesting(key []byte) (*Keyring, error) {
	return newKeyring(key)
}

func (k *Keyring) Seal(plaintext []byte) ([]byte, error) {
	if k == nil || k.aead == nil {
		return nil, ErrNoKeyring
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	out := make([]byte, 0, 1+len(nonce)+len(plaintext)+k.aead.Overhead())
	out = append(out, envelopeVersion)
	out = append(out, nonce...)
	return k.aead.Seal(out, nonce, plaintext, nil), nil
}

func (k *Keyring) SealChunk(plaintext []byte) ([]byte, error) {
	if k == nil || k.aead == nil {
		return nil, ErrNoKeyring
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate nonce: %w", err)
	}
	out := make([]byte, 0, len(nonce)+len(plaintext)+k.aead.Overhead())
	out = append(out, nonce...)
	return k.aead.Seal(out, nonce, plaintext, nil), nil
}

func (k *Keyring) OpenChunk(sealed []byte) ([]byte, error) {
	if k == nil || k.aead == nil {
		return nil, ErrNoKeyring
	}
	nonceSize := k.aead.NonceSize()
	if len(sealed) < nonceSize+k.aead.Overhead() {
		return nil, ErrBadCiphertext
	}
	plaintext, err := k.aead.Open(nil, sealed[:nonceSize], sealed[nonceSize:], nil)
	if err != nil {
		return nil, ErrBadCiphertext
	}
	return plaintext, nil
}

func (k *Keyring) Open(envelope []byte) ([]byte, error) {
	if k == nil || k.aead == nil {
		return nil, ErrNoKeyring
	}
	nonceSize := k.aead.NonceSize()
	if len(envelope) < 1+nonceSize+k.aead.Overhead() {
		return nil, ErrBadCiphertext
	}
	if envelope[0] != envelopeVersion {
		return nil, fmt.Errorf("%w: unsupported envelope version %d", ErrBadCiphertext, envelope[0])
	}
	nonce := envelope[1 : 1+nonceSize]
	plaintext, err := k.aead.Open(nil, nonce, envelope[1+nonceSize:], nil)
	if err != nil {
		return nil, ErrBadCiphertext
	}
	return plaintext, nil
}
