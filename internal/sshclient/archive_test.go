package sshclient

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func readArchive(t *testing.T, payload []byte) map[string]string {
	t.Helper()
	gzipReader, err := gzip.NewReader(bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer func() { _ = gzipReader.Close() }()

	found := map[string]string{}
	reader := tar.NewReader(gzipReader)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			found[header.Name] = "<dir>"
		case tar.TypeSymlink:
			found[header.Name] = "<link>" + header.Linkname
		default:
			body, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("read %s: %v", header.Name, err)
			}
			found[header.Name] = string(body)
		}
	}
	return found
}

func TestArchiveDirectoryStreamsNestedTree(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)

	if err := os.MkdirAll(filepath.Join(root, "logs", "old"), 0o755); err != nil {
		t.Fatalf("seed dirs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "logs", "app.log"), []byte("current"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "logs", "old", "app.1.log"), []byte("rotated"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	var buffer bytes.Buffer
	name, written, err := session.ArchiveDirectory(path.Join(base, "logs"), &buffer)
	if err != nil {
		t.Fatalf("archive: %v", err)
	}
	if name != "logs" {
		t.Fatalf("archive name = %q, want logs", name)
	}
	if written != int64(buffer.Len()) {
		t.Fatalf("reported %d bytes, buffer holds %d", written, buffer.Len())
	}

	found := readArchive(t, buffer.Bytes())
	if found["logs/app.log"] != "current" {
		t.Fatalf("logs/app.log = %q", found["logs/app.log"])
	}
	if found["logs/old/app.1.log"] != "rotated" {
		t.Fatalf("logs/old/app.1.log = %q", found["logs/old/app.1.log"])
	}
	if found["logs/old/"] != "<dir>" {
		t.Fatalf("nested directory entry missing: %v", found)
	}
}

func TestArchiveDirectoryStoresSymlinksWithoutFollowing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks on Windows needs elevated rights")
	}
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)

	if err := os.Mkdir(filepath.Join(root, "tree"), 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "tree", "real.txt"), []byte("data"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "tree"), filepath.Join(root, "tree", "loop")); err != nil {
		t.Fatalf("seed symlink: %v", err)
	}

	var buffer bytes.Buffer
	if _, _, err := session.ArchiveDirectory(path.Join(base, "tree"), &buffer); err != nil {
		t.Fatalf("archive: %v", err)
	}

	found := readArchive(t, buffer.Bytes())
	if found["tree/real.txt"] != "data" {
		t.Fatalf("regular file missing: %v", found)
	}
	if !strings.HasPrefix(found["tree/loop"], "<link>") {
		t.Fatalf("symlink was not stored as a link: %q", found["tree/loop"])
	}
	for name := range found {
		if strings.Count(name, "loop") > 1 {
			t.Fatalf("archive followed the symlink loop: %s", name)
		}
	}
}

func TestArchiveDirectoryRejectsFiles(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	if err := os.WriteFile(filepath.Join(root, "plain.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	var buffer bytes.Buffer
	if _, _, err := session.ArchiveDirectory(path.Join(base, "plain.txt"), &buffer); err == nil {
		t.Fatal("archiving a regular file succeeded")
	}
}

func TestArchiveDirectoryHandlesEmptyDirectory(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	if err := os.Mkdir(filepath.Join(root, "empty"), 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}

	var buffer bytes.Buffer
	if _, _, err := session.ArchiveDirectory(path.Join(base, "empty"), &buffer); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if len(readArchive(t, buffer.Bytes())) != 0 {
		t.Fatal("empty directory produced entries")
	}
}
