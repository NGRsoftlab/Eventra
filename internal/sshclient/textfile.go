package sshclient

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unicode/utf8"
)

var (
	ErrFileTooLarge = errors.New("file is too large to edit")
	ErrFileNotText  = errors.New("file is not UTF-8 text")
	ErrFileChanged  = errors.New("file changed on the remote host since it was opened")
)

type FileVersion struct {
	ModTime time.Time
	Size    int64
}

func (s *Session) ReadText(raw string, limit int64) (FileEntry, string, []byte, error) {
	client, err := s.sftpClient()
	if err != nil {
		return FileEntry{}, "", nil, err
	}
	target, err := s.resolve(client, raw)
	if err != nil {
		return FileEntry{}, "", nil, err
	}
	info, err := client.Stat(target)
	if err != nil {
		return FileEntry{}, target, nil, err
	}
	if !info.Mode().IsRegular() {
		return FileEntry{}, target, nil, fmt.Errorf("%s is not a regular file", target)
	}
	if limit > 0 && info.Size() > limit {
		return fileEntry(info), target, nil, ErrFileTooLarge
	}
	file, err := client.Open(target)
	if err != nil {
		return FileEntry{}, target, nil, err
	}
	defer func() { _ = file.Close() }()

	reader := io.Reader(file)
	if limit > 0 {
		reader = io.LimitReader(file, limit+1)
	}
	content, err := io.ReadAll(reader)
	if err != nil {
		return FileEntry{}, target, nil, err
	}
	if limit > 0 && int64(len(content)) > limit {
		return fileEntry(info), target, nil, ErrFileTooLarge
	}
	if !IsText(content) {
		return fileEntry(info), target, nil, ErrFileNotText
	}
	return fileEntry(info), target, content, nil
}

func (s *Session) WriteText(raw string, content []byte, expected *FileVersion) (FileEntry, string, error) {
	if !IsText(content) {
		return FileEntry{}, "", ErrFileNotText
	}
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
		return FileEntry{}, target, err
	}
	if !info.Mode().IsRegular() {
		return FileEntry{}, target, fmt.Errorf("%s is not a regular file", target)
	}
	if expected != nil && (info.Size() != expected.Size || info.ModTime().Unix() != expected.ModTime.Unix()) {
		return fileEntry(info), target, ErrFileChanged
	}

	file, err := client.OpenFile(target, os.O_WRONLY|os.O_TRUNC)
	if err != nil {
		return FileEntry{}, target, err
	}
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		return FileEntry{}, target, err
	}
	if err := file.Close(); err != nil {
		return FileEntry{}, target, err
	}
	saved, err := client.Stat(target)
	if err != nil {
		return FileEntry{}, target, err
	}
	return fileEntry(saved), target, nil
}

func IsText(content []byte) bool {
	return bytes.IndexByte(content, 0) < 0 && utf8.Valid(content)
}
