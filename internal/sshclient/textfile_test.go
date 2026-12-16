package sshclient

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadTextReturnsContentAndVersion(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	if err := os.WriteFile(filepath.Join(root, "nginx.conf"), []byte("server {\r\n  listen 80;\r\n}\r\n"), 0o640); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	entry, target, content, err := session.ReadText(path.Join(base, "nginx.conf"), 1<<20)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if target != path.Join(base, "nginx.conf") {
		t.Fatalf("target = %q", target)
	}
	if string(content) != "server {\r\n  listen 80;\r\n}\r\n" {
		t.Fatalf("content = %q", content)
	}
	if entry.Size != int64(len(content)) || entry.ModTime.IsZero() {
		t.Fatalf("entry = %+v", entry)
	}
}

func TestReadTextRejectsBinaryLargeAndDirectories(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	if err := os.WriteFile(filepath.Join(root, "blob.bin"), []byte{0x7f, 'E', 'L', 'F', 0, 1}, 0o644); err != nil {
		t.Fatalf("seed binary: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "big.log"), []byte(strings.Repeat("x", 2048)), 0o644); err != nil {
		t.Fatalf("seed large: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir"), 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}

	if _, _, _, err := session.ReadText(path.Join(base, "blob.bin"), 1024); !errors.Is(err, ErrFileNotText) {
		t.Fatalf("binary read err = %v, want ErrFileNotText", err)
	}
	if _, _, _, err := session.ReadText(path.Join(base, "big.log"), 1024); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("large read err = %v, want ErrFileTooLarge", err)
	}
	if _, _, _, err := session.ReadText(path.Join(base, "dir"), 1024); err == nil {
		t.Fatal("reading a directory succeeded")
	}
}

func TestWriteTextRewritesExistingFileInPlace(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	local := filepath.Join(root, "app.env")
	if err := os.WriteFile(local, []byte("MODE=old-and-longer\n"), 0o600); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	entry, _, _, err := session.ReadText(path.Join(base, "app.env"), 1<<20)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	saved, _, err := session.WriteText(path.Join(base, "app.env"), []byte("MODE=new\n"),
		&FileVersion{ModTime: entry.ModTime, Size: entry.Size})
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	got, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(got) != "MODE=new\n" {
		t.Fatalf("content = %q, old tail was not truncated", got)
	}
	if saved.Size != int64(len("MODE=new\n")) {
		t.Fatalf("saved size = %d", saved.Size)
	}
}

func TestWriteTextRefusesChangedVersionUnlessForced(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	local := filepath.Join(root, "hosts")
	if err := os.WriteFile(local, []byte("127.0.0.1 localhost\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	entry, _, _, err := session.ReadText(path.Join(base, "hosts"), 1<<20)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if err := os.WriteFile(local, []byte("127.0.0.1 localhost\n10.0.0.5 stand\n"), 0o644); err != nil {
		t.Fatalf("concurrent change: %v", err)
	}
	later := entry.ModTime.Add(5 * time.Second)
	if err := os.Chtimes(local, later, later); err != nil {
		t.Fatalf("touch: %v", err)
	}

	stale := &FileVersion{ModTime: entry.ModTime, Size: entry.Size}
	if _, _, err := session.WriteText(path.Join(base, "hosts"), []byte("mine\n"), stale); !errors.Is(err, ErrFileChanged) {
		t.Fatalf("stale write err = %v, want ErrFileChanged", err)
	}
	if got, _ := os.ReadFile(local); !strings.Contains(string(got), "stand") {
		t.Fatalf("refused write still changed the file: %q", got)
	}

	if _, _, err := session.WriteText(path.Join(base, "hosts"), []byte("mine\n"), nil); err != nil {
		t.Fatalf("forced write: %v", err)
	}
	if got, _ := os.ReadFile(local); string(got) != "mine\n" {
		t.Fatalf("forced content = %q", got)
	}
}

func TestWriteTextDoesNotCreateMissingFiles(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	if _, _, err := session.WriteText(path.Join(base, "absent.txt"), []byte("x"), nil); err == nil {
		t.Fatal("write created a missing file")
	}
	if _, err := os.Stat(filepath.Join(root, "absent.txt")); !os.IsNotExist(err) {
		t.Fatalf("absent.txt exists after refused write: %v", err)
	}
}
