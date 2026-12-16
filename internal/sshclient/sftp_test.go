package sshclient

import (
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openSFTPSession(t *testing.T) (*Session, string) {
	t.Helper()
	root := t.TempDir()
	server := startShellServerWithSFTP(t, "secret", "ready\r\n", root)
	manager := newTestManager(t, 5, time.Minute)
	session, err := manager.Open(context.Background(), OpenRequest{
		Target: server.target("secret"),
		Actor:  Actor{UserID: 1, Username: "tester"},
	})
	if err != nil {
		t.Fatalf("open session: %v", err)
	}
	return session, root
}

func remoteRoot(t *testing.T, session *Session, root string) string {
	t.Helper()
	listing, err := session.List("")
	if err != nil {
		t.Fatalf("list working directory: %v", err)
	}
	if listing.Path == "" {
		t.Fatalf("server reported an empty working directory for %s", root)
	}
	return listing.Path
}

func TestSFTPListsDirectoriesFirstThenFiles(t *testing.T) {
	session, root := openSFTPSession(t)
	if err := os.WriteFile(filepath.Join(root, "beta.txt"), []byte("b"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "Alpha.txt"), []byte("a"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	if err := os.Mkdir(filepath.Join(root, "zeta-dir"), 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}

	listing, err := session.List(remoteRoot(t, session, root))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	names := make([]string, 0, len(listing.Entries))
	for _, entry := range listing.Entries {
		names = append(names, entry.Name)
	}
	if len(names) != 3 {
		t.Fatalf("entries = %v, want three", names)
	}
	if names[0] != "zeta-dir" {
		t.Fatalf("directory did not sort first: %v", names)
	}
	if names[1] != "Alpha.txt" || names[2] != "beta.txt" {
		t.Fatalf("files are not in case-insensitive order: %v", names)
	}
	if !listing.Entries[0].IsDir {
		t.Fatal("directory entry is not marked as one")
	}
}

func TestSFTPUploadAndDownloadRoundTrip(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	payload := strings.Repeat("epsgen-payload-", 5000)

	written, target, err := session.Create(path.Join(base, "upload.bin"), strings.NewReader(payload))
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if written != int64(len(payload)) {
		t.Fatalf("wrote %d bytes, want %d", written, len(payload))
	}

	onDisk, err := os.ReadFile(filepath.Join(root, "upload.bin"))
	if err != nil {
		t.Fatalf("read uploaded file: %v", err)
	}
	if string(onDisk) != payload {
		t.Fatalf("uploaded content differs (%d vs %d bytes)", len(onDisk), len(payload))
	}

	reader, info, err := session.Open(target)
	if err != nil {
		t.Fatalf("open for download: %v", err)
	}
	defer func() { _ = reader.Close() }()
	if info.Size != int64(len(payload)) {
		t.Fatalf("reported size %d, want %d", info.Size, len(payload))
	}
	downloaded, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if string(downloaded) != payload {
		t.Fatal("downloaded content differs from what was uploaded")
	}
}

func TestSFTPRefusesToDownloadADirectory(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	if err := os.Mkdir(filepath.Join(root, "adir"), 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}

	if _, _, err := session.Open(path.Join(base, "adir")); err == nil {
		t.Fatal("opening a directory as a file succeeded")
	}
}

func TestSFTPMkdirRenameAndDelete(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)

	if _, err := session.Mkdir(path.Join(base, "created")); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if info, err := os.Stat(filepath.Join(root, "created")); err != nil || !info.IsDir() {
		t.Fatalf("directory was not created: %v", err)
	}

	if _, _, err := session.Rename(path.Join(base, "created"), path.Join(base, "renamed")); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "renamed")); err != nil {
		t.Fatalf("renamed directory missing: %v", err)
	}

	if _, err := session.Remove(path.Join(base, "renamed")); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "renamed")); !os.IsNotExist(err) {
		t.Fatalf("directory survived removal: %v", err)
	}
}

func TestSFTPRemoveDoesNotRecurse(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	if err := os.Mkdir(filepath.Join(root, "full"), 0o755); err != nil {
		t.Fatalf("seed dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "full", "keep.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	if _, err := session.Remove(path.Join(base, "full")); err == nil {
		t.Fatal("removing a non-empty directory succeeded")
	}
	if _, err := os.Stat(filepath.Join(root, "full", "keep.txt")); err != nil {
		t.Fatalf("contents were destroyed: %v", err)
	}
}

func TestSFTPOperationsFailAfterTheSessionCloses(t *testing.T) {
	session, root := openSFTPSession(t)
	base := remoteRoot(t, session, root)
	session.finish("closed by test")

	if _, err := session.List(base); err == nil {
		t.Fatal("listing succeeded on a closed session")
	}
}
