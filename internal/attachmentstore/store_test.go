package attachmentstore

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"epsgen/internal/secrets"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		t.Fatalf("read key: %v", err)
	}
	keyring, err := secrets.NewForTesting(key)
	if err != nil {
		t.Fatalf("new keyring: %v", err)
	}
	store, err := New(t.TempDir(), keyring)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	return store
}

func TestPutOpenRoundTripAcrossChunkBoundaries(t *testing.T) {
	store := testStore(t)
	sizes := []int{1, 100, ChunkSize - 1, ChunkSize, ChunkSize + 7, 3*ChunkSize + 5}
	for _, size := range sizes {
		payload := make([]byte, size)
		if _, err := io.ReadFull(rand.Reader, payload); err != nil {
			t.Fatalf("read payload: %v", err)
		}
		blob, err := store.Put(bytes.NewReader(payload))
		if err != nil {
			t.Fatalf("put %d bytes: %v", size, err)
		}
		if blob.Size != int64(size) {
			t.Fatalf("size = %d, want %d", blob.Size, size)
		}
		reader, err := store.Open(blob.Digest)
		if err != nil {
			t.Fatalf("open %d bytes: %v", size, err)
		}
		restored, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatalf("read %d bytes: %v", size, err)
		}
		if !bytes.Equal(restored, payload) {
			t.Fatalf("round trip mismatch for %d bytes", size)
		}
	}
}

func TestPutStoresCiphertextOnly(t *testing.T) {
	store := testStore(t)
	payload := bytes.Repeat([]byte("confidential-report"), 32)
	blob, err := store.Put(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	path, err := store.path(blob.Digest)
	if err != nil {
		t.Fatalf("path: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read blob: %v", err)
	}
	if bytes.Contains(raw, payload) {
		t.Fatal("blob on disk contains the plaintext")
	}
	if !bytes.HasPrefix(raw, []byte(Magic)) {
		t.Fatal("blob on disk has no header")
	}
}

func TestPutDeduplicatesIdenticalContent(t *testing.T) {
	store := testStore(t)
	payload := []byte("same file twice")
	first, err := store.Put(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("first put: %v", err)
	}
	second, err := store.Put(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("second put: %v", err)
	}
	if first.Digest != second.Digest {
		t.Fatalf("digests differ: %s != %s", first.Digest, second.Digest)
	}
	items, err := store.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("blobs on disk = %d, want 1", len(items))
	}
}

func TestOpenRejectsUnknownAndCorruptedBlob(t *testing.T) {
	store := testStore(t)
	if _, err := store.Open("0000000000000000000000000000000000000000000000000000000000000000"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown blob error = %v, want ErrNotFound", err)
	}
	if _, err := store.Open("../escape"); err == nil {
		t.Fatal("digest with a path separator was accepted")
	}

	blob, err := store.Put(bytes.NewReader([]byte("payload")))
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	path, err := store.path(blob.Digest)
	if err != nil {
		t.Fatalf("path: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read blob: %v", err)
	}
	raw[len(raw)-1] ^= 0xff
	if err := os.WriteFile(path, raw, filePerm); err != nil {
		t.Fatalf("rewrite blob: %v", err)
	}
	reader, err := store.Open(blob.Digest)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := io.ReadAll(reader); !errors.Is(err, ErrCorrupted) {
		_ = reader.Close()
		t.Fatalf("tampered blob error = %v, want ErrCorrupted", err)
	}
	_ = reader.Close()
}

func TestRemoveAndTempCleanup(t *testing.T) {
	store := testStore(t)
	blob, err := store.Put(bytes.NewReader([]byte("payload")))
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if err := store.Remove(blob.Digest); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := store.Open(blob.Digest); !errors.Is(err, ErrNotFound) {
		t.Fatalf("open after remove = %v, want ErrNotFound", err)
	}
	if err := store.Remove(blob.Digest); err != nil {
		t.Fatalf("second remove: %v", err)
	}

	leftover := filepath.Join(store.Dir(), tempPrefix+"stale")
	if err := os.WriteFile(leftover, []byte("partial"), filePerm); err != nil {
		t.Fatalf("write leftover: %v", err)
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(leftover, old, old); err != nil {
		t.Fatalf("age leftover: %v", err)
	}
	removed, err := store.RemoveTempBefore(time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("remove temp: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
}

func TestStoreWithoutConfigurationIsUnavailable(t *testing.T) {
	store, err := New("", nil)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	if !errors.Is(store.Ready(), ErrUnavailable) {
		t.Fatalf("ready = %v, want ErrUnavailable", store.Ready())
	}
	if _, err := store.Put(bytes.NewReader([]byte("payload"))); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("put = %v, want ErrUnavailable", err)
	}
}
