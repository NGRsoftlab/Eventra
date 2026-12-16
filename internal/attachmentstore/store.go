package attachmentstore

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ChunkSize  = 1 << 20
	Magic      = "EPSATT01"
	dirPerm    = 0o700
	filePerm   = 0o600
	tempPrefix = ".incoming-"
	maxSealed  = ChunkSize + 4096
)

var (
	ErrUnavailable = errors.New("attachment store: storage is not configured")
	ErrNotFound    = errors.New("attachment store: blob not found")
	ErrCorrupted   = errors.New("attachment store: blob is corrupted")
)

type Cipher interface {
	SealChunk(plaintext []byte) ([]byte, error)
	OpenChunk(sealed []byte) ([]byte, error)
}

type Blob struct {
	Digest string
	Size   int64
}

type BlobInfo struct {
	Digest  string
	ModTime time.Time
}

type Store struct {
	dir    string
	cipher Cipher
}

func New(dir string, cipher Cipher) (*Store, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return &Store{}, nil
	}
	if cipher == nil {
		return &Store{}, nil
	}
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return nil, fmt.Errorf("attachment store: create %s: %w", dir, err)
	}
	return &Store{dir: dir, cipher: cipher}, nil
}

func (s *Store) Ready() error {
	if s == nil || s.dir == "" || s.cipher == nil {
		return ErrUnavailable
	}
	return nil
}

func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

func (s *Store) Put(reader io.Reader) (Blob, error) {
	if err := s.Ready(); err != nil {
		return Blob{}, err
	}
	if reader == nil {
		return Blob{}, fmt.Errorf("attachment store: reader is required")
	}
	temp, err := os.CreateTemp(s.dir, tempPrefix+"*")
	if err != nil {
		return Blob{}, fmt.Errorf("attachment store: create temporary blob: %w", err)
	}
	tempName := temp.Name()
	defer func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}()
	if err := temp.Chmod(filePerm); err != nil {
		return Blob{}, fmt.Errorf("attachment store: restrict temporary blob: %w", err)
	}

	digest := sha256.New()
	header := make([]byte, len(Magic))
	copy(header, Magic)
	if _, err := temp.Write(header); err != nil {
		return Blob{}, fmt.Errorf("attachment store: write blob header: %w", err)
	}

	buffer := make([]byte, ChunkSize)
	var size int64
	for {
		read, readErr := io.ReadFull(reader, buffer)
		if read > 0 {
			digest.Write(buffer[:read])
			size += int64(read)
			sealed, err := s.cipher.SealChunk(buffer[:read])
			if err != nil {
				return Blob{}, fmt.Errorf("attachment store: seal chunk: %w", err)
			}
			if err := writeChunk(temp, sealed); err != nil {
				return Blob{}, err
			}
		}
		switch {
		case readErr == nil:
			continue
		case errors.Is(readErr, io.EOF), errors.Is(readErr, io.ErrUnexpectedEOF):
			if err := temp.Sync(); err != nil {
				return Blob{}, fmt.Errorf("attachment store: flush blob: %w", err)
			}
			if err := temp.Close(); err != nil {
				return Blob{}, fmt.Errorf("attachment store: close blob: %w", err)
			}
			blob := Blob{Digest: hex.EncodeToString(digest.Sum(nil)), Size: size}
			if err := s.place(tempName, blob.Digest); err != nil {
				return Blob{}, err
			}
			return blob, nil
		default:
			return Blob{}, fmt.Errorf("attachment store: read source: %w", readErr)
		}
	}
}

func (s *Store) PutBytes(data []byte) (Blob, error) {
	return s.Put(bytes.NewReader(data))
}

func (s *Store) Open(digest string) (io.ReadCloser, error) {
	if err := s.Ready(); err != nil {
		return nil, err
	}
	path, err := s.path(digest)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("attachment store: open blob: %w", err)
	}
	header := make([]byte, len(Magic))
	if _, err := io.ReadFull(file, header); err != nil || !bytes.Equal(header, []byte(Magic)) {
		_ = file.Close()
		return nil, ErrCorrupted
	}
	return &chunkReader{file: file, cipher: s.cipher}, nil
}

func (s *Store) Remove(digest string) error {
	if s == nil || s.dir == "" {
		return nil
	}
	path, err := s.path(digest)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("attachment store: remove blob: %w", err)
	}
	return nil
}

func (s *Store) List() ([]BlobInfo, error) {
	if s == nil || s.dir == "" {
		return nil, nil
	}
	buckets, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("attachment store: list blobs: %w", err)
	}
	items := make([]BlobInfo, 0, len(buckets))
	for _, bucket := range buckets {
		if !bucket.IsDir() || len(bucket.Name()) != 2 {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(s.dir, bucket.Name()))
		if err != nil {
			return nil, fmt.Errorf("attachment store: list blob bucket: %w", err)
		}
		for _, entry := range entries {
			if entry.IsDir() || len(entry.Name()) != 64 {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, fmt.Errorf("attachment store: stat blob: %w", err)
			}
			items = append(items, BlobInfo{Digest: entry.Name(), ModTime: info.ModTime()})
		}
	}
	return items, nil
}

func (s *Store) RemoveTempBefore(before time.Time) (int, error) {
	if s == nil || s.dir == "" {
		return 0, nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("attachment store: list temporary blobs: %w", err)
	}
	removed := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), tempPrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return removed, fmt.Errorf("attachment store: stat temporary blob: %w", err)
		}
		if info.ModTime().After(before) {
			continue
		}
		if err := os.Remove(filepath.Join(s.dir, entry.Name())); err != nil && !os.IsNotExist(err) {
			return removed, fmt.Errorf("attachment store: remove temporary blob: %w", err)
		}
		removed++
	}
	return removed, nil
}

func (s *Store) place(tempName string, digest string) error {
	target, err := s.path(digest)
	if err != nil {
		return err
	}
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), dirPerm); err != nil {
		return fmt.Errorf("attachment store: create blob bucket: %w", err)
	}
	if err := os.Rename(tempName, target); err != nil {
		if _, statErr := os.Stat(target); statErr == nil {
			return nil
		}
		return fmt.Errorf("attachment store: store blob: %w", err)
	}
	return nil
}

func (s *Store) path(digest string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(digest))
	if len(clean) != 64 {
		return "", fmt.Errorf("attachment store: invalid blob digest")
	}
	if _, err := hex.DecodeString(clean); err != nil {
		return "", fmt.Errorf("attachment store: invalid blob digest")
	}
	return filepath.Join(s.dir, clean[:2], clean), nil
}

func writeChunk(file *os.File, sealed []byte) error {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(sealed)))
	if _, err := file.Write(length[:]); err != nil {
		return fmt.Errorf("attachment store: write chunk length: %w", err)
	}
	if _, err := file.Write(sealed); err != nil {
		return fmt.Errorf("attachment store: write chunk: %w", err)
	}
	return nil
}

type chunkReader struct {
	file   *os.File
	cipher Cipher
	buffer []byte
}

func (r *chunkReader) Read(target []byte) (int, error) {
	if len(r.buffer) == 0 {
		chunk, err := r.next()
		if err != nil {
			return 0, err
		}
		r.buffer = chunk
	}
	read := copy(target, r.buffer)
	r.buffer = r.buffer[read:]
	return read, nil
}

func (r *chunkReader) Close() error {
	return r.file.Close()
}

func (r *chunkReader) next() ([]byte, error) {
	var length [4]byte
	if _, err := io.ReadFull(r.file, length[:]); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		return nil, ErrCorrupted
	}
	size := int(binary.BigEndian.Uint32(length[:]))
	if size <= 0 || size > maxSealed {
		return nil, ErrCorrupted
	}
	sealed := make([]byte, size)
	if _, err := io.ReadFull(r.file, sealed); err != nil {
		return nil, ErrCorrupted
	}
	plaintext, err := r.cipher.OpenChunk(sealed)
	if err != nil {
		return nil, ErrCorrupted
	}
	return plaintext, nil
}
