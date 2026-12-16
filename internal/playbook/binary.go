package playbook

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"
)

const DefaultBinaryPath = "/usr/lib/epsgen/epsgen-generator"

var ErrBinaryUnavailable = errors.New("playbook: generator binary is not available")

type BinarySource struct {
	path string

	mu      sync.Mutex
	sha     string
	size    int64
	modTime time.Time
}

func NewBinarySource(path string) *BinarySource {
	path = strings.TrimSpace(path)
	if path == "" {
		path = DefaultBinaryPath
	}
	return &BinarySource{path: path}
}

func (s *BinarySource) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

func (s *BinarySource) Available() bool {
	if s == nil {
		return false
	}
	info, err := os.Stat(s.path)
	return err == nil && info.Mode().IsRegular()
}

func (s *BinarySource) Digest() string {
	binary, err := s.Binary()
	if err != nil {
		return ""
	}
	return binary.SHA256
}

func (s *BinarySource) Binary() (Binary, error) {
	if s == nil {
		return Binary{}, ErrBinaryUnavailable
	}
	info, err := os.Stat(s.path)
	if err != nil || !info.Mode().IsRegular() {
		return Binary{}, ErrBinaryUnavailable
	}

	s.mu.Lock()
	fresh := s.sha != "" && s.size == info.Size() && s.modTime.Equal(info.ModTime())
	sha := s.sha
	s.mu.Unlock()

	if !fresh {
		sha, err = digest(s.path)
		if err != nil {
			return Binary{}, err
		}
		s.mu.Lock()
		s.sha = sha
		s.size = info.Size()
		s.modTime = info.ModTime()
		s.mu.Unlock()
	}

	path := s.path
	return Binary{
		SHA256: sha,
		Size:   info.Size(),
		Open:   func() (io.ReadCloser, error) { return os.Open(path) },
	}, nil
}

func digest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
