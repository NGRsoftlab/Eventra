package sshclient

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

const maxArchiveDepth = 40

var ErrSessionClosed = errors.New("ssh session is closed")

type FileEntry struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Mode     string    `json:"mode"`
	ModeBits uint32    `json:"mode_bits"`
	IsDir    bool      `json:"is_dir"`
	IsLink   bool      `json:"is_link"`
	UID      uint32    `json:"uid"`
	GID      uint32    `json:"gid"`
	ModTime  time.Time `json:"mod_time"`
}

type Listing struct {
	Path    string      `json:"path"`
	Parent  string      `json:"parent"`
	Entries []FileEntry `json:"entries"`
}

func (s *Session) sftpClient() (*sftp.Client, error) {
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	if s.isClosed() {
		return nil, ErrSessionClosed
	}
	if s.sftp != nil {
		return s.sftp, nil
	}
	client, err := sftp.NewClient(s.client)
	if err != nil {
		return nil, fmt.Errorf("open sftp subsystem: %w", err)
	}
	s.sftp = client
	return client, nil
}

func (s *Session) closeSFTP() {
	s.sftpMu.Lock()
	defer s.sftpMu.Unlock()
	if s.sftp != nil {
		_ = s.sftp.Close()
		s.sftp = nil
	}
}

func (s *Session) resolve(client *sftp.Client, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "~" {
		home, err := client.Getwd()
		if err != nil {
			return "/", nil
		}
		return home, nil
	}
	if !strings.HasPrefix(raw, "/") {
		home, err := client.Getwd()
		if err != nil {
			return "", fmt.Errorf("resolve %q: %w", raw, err)
		}
		raw = path.Join(home, raw)
	}
	return path.Clean(raw), nil
}

func (s *Session) List(raw string) (Listing, error) {
	client, err := s.sftpClient()
	if err != nil {
		return Listing{}, err
	}
	dir, err := s.resolve(client, raw)
	if err != nil {
		return Listing{}, err
	}
	infos, err := client.ReadDir(dir)
	if err != nil {
		return Listing{}, err
	}

	entries := make([]FileEntry, 0, len(infos))
	for _, info := range infos {
		entries = append(entries, fileEntry(info))
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := path.Dir(dir)
	if parent == dir {
		parent = ""
	}
	return Listing{Path: dir, Parent: parent, Entries: entries}, nil
}

func fileEntry(info fs.FileInfo) FileEntry {
	entry := FileEntry{
		Name:     info.Name(),
		Size:     info.Size(),
		Mode:     info.Mode().String(),
		ModeBits: uint32(info.Mode().Perm()),
		IsDir:    info.IsDir(),
		IsLink:   info.Mode()&fs.ModeSymlink != 0,
		ModTime:  info.ModTime().UTC(),
	}
	if stat, ok := info.Sys().(*sftp.FileStat); ok && stat != nil {
		entry.UID = stat.UID
		entry.GID = stat.GID
	}
	return entry
}

func (s *Session) Stat(raw string) (FileEntry, string, error) {
	client, err := s.sftpClient()
	if err != nil {
		return FileEntry{}, "", err
	}
	target, err := s.resolve(client, raw)
	if err != nil {
		return FileEntry{}, "", err
	}
	info, err := client.Stat(target)
	if err != nil {
		return FileEntry{}, "", err
	}
	return fileEntry(info), target, nil
}

func (s *Session) Open(raw string) (io.ReadCloser, FileEntry, error) {
	client, err := s.sftpClient()
	if err != nil {
		return nil, FileEntry{}, err
	}
	target, err := s.resolve(client, raw)
	if err != nil {
		return nil, FileEntry{}, err
	}
	info, err := client.Stat(target)
	if err != nil {
		return nil, FileEntry{}, err
	}
	if info.IsDir() {
		return nil, FileEntry{}, fmt.Errorf("%s is a directory", target)
	}
	file, err := client.Open(target)
	if err != nil {
		return nil, FileEntry{}, err
	}
	return file, fileEntry(info), nil
}

func (s *Session) Create(raw string, source io.Reader) (int64, string, error) {
	client, err := s.sftpClient()
	if err != nil {
		return 0, "", err
	}
	target, err := s.resolve(client, raw)
	if err != nil {
		return 0, "", err
	}
	file, err := client.Create(target)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = file.Close() }()
	written, err := io.Copy(file, source)
	if err != nil {
		return written, target, err
	}
	return written, target, nil
}

func (s *Session) ArchiveDirectory(raw string, out io.Writer) (string, int64, error) {
	client, err := s.sftpClient()
	if err != nil {
		return "", 0, err
	}
	root, err := s.resolve(client, raw)
	if err != nil {
		return "", 0, err
	}
	info, err := client.Stat(root)
	if err != nil {
		return "", 0, err
	}
	if !info.IsDir() {
		return "", 0, fmt.Errorf("%s is not a directory", root)
	}

	counter := &countingWriter{inner: out}
	gzipWriter := gzip.NewWriter(counter)
	tarWriter := tar.NewWriter(gzipWriter)

	base := path.Base(root)
	if base == "/" || base == "." {
		base = "root"
	}
	if err := archiveInto(client, tarWriter, root, base, 0); err != nil {
		_ = tarWriter.Close()
		_ = gzipWriter.Close()
		return base, counter.written, err
	}
	if err := tarWriter.Close(); err != nil {
		_ = gzipWriter.Close()
		return base, counter.written, err
	}
	if err := gzipWriter.Close(); err != nil {
		return base, counter.written, err
	}
	return base, counter.written, nil
}

func archiveInto(client *sftp.Client, out *tar.Writer, dir string, prefix string, depth int) error {
	if depth > maxArchiveDepth {
		return fmt.Errorf("directory tree is deeper than %d levels", maxArchiveDepth)
	}
	infos, err := client.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, info := range infos {
		remote := path.Join(dir, info.Name())
		name := path.Join(prefix, info.Name())

		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := client.ReadLink(remote)
			if err != nil {
				continue
			}
			header := &tar.Header{
				Typeflag: tar.TypeSymlink,
				Name:     name,
				Linkname: target,
				Mode:     int64(info.Mode().Perm()),
				ModTime:  info.ModTime(),
			}
			if err := out.WriteHeader(header); err != nil {
				return err
			}
		case info.IsDir():
			header := &tar.Header{
				Typeflag: tar.TypeDir,
				Name:     name + "/",
				Mode:     int64(info.Mode().Perm()),
				ModTime:  info.ModTime(),
			}
			if err := out.WriteHeader(header); err != nil {
				return err
			}
			if err := archiveInto(client, out, remote, name, depth+1); err != nil {
				return err
			}
		case info.Mode().IsRegular():
			header := &tar.Header{
				Typeflag: tar.TypeReg,
				Name:     name,
				Size:     info.Size(),
				Mode:     int64(info.Mode().Perm()),
				ModTime:  info.ModTime(),
			}
			if err := out.WriteHeader(header); err != nil {
				return err
			}
			file, err := client.Open(remote)
			if err != nil {
				return err
			}
			copied, err := io.Copy(out, file)
			_ = file.Close()
			if err != nil {
				return err
			}
			if copied < info.Size() {
				if _, err := out.Write(make([]byte, info.Size()-copied)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

type countingWriter struct {
	inner   io.Writer
	written int64
}

func (w *countingWriter) Write(payload []byte) (int, error) {
	n, err := w.inner.Write(payload)
	w.written += int64(n)
	return n, err
}

func (s *Session) Mkdir(raw string) (string, error) {
	client, err := s.sftpClient()
	if err != nil {
		return "", err
	}
	target, err := s.resolve(client, raw)
	if err != nil {
		return "", err
	}
	return target, client.Mkdir(target)
}

func (s *Session) Rename(from, to string) (string, string, error) {
	client, err := s.sftpClient()
	if err != nil {
		return "", "", err
	}
	source, err := s.resolve(client, from)
	if err != nil {
		return "", "", err
	}
	destination, err := s.resolve(client, to)
	if err != nil {
		return "", "", err
	}
	return source, destination, client.Rename(source, destination)
}

func (s *Session) Remove(raw string) (string, error) {
	client, err := s.sftpClient()
	if err != nil {
		return "", err
	}
	target, err := s.resolve(client, raw)
	if err != nil {
		return "", err
	}
	info, err := client.Stat(target)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return target, client.RemoveDirectory(target)
	}
	return target, client.Remove(target)
}

func (s *Session) Chmod(raw string, mode uint32) (string, error) {
	client, err := s.sftpClient()
	if err != nil {
		return "", err
	}
	target, err := s.resolve(client, raw)
	if err != nil {
		return "", err
	}
	return target, client.Chmod(target, fs.FileMode(mode).Perm())
}
