package sshclient

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"sync"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"epsgen/internal/safego"
)

const (
	MaxCommandOutputBytes = 256 << 10
	uploadChunkSize       = 1 << 20
)

var ErrCommandFailed = errors.New("remote command failed")

type CommandResult struct {
	Command  string
	Stdout   string
	Stderr   string
	ExitCode int
}

func (r CommandResult) Failed() bool { return r.ExitCode != 0 }

func (r CommandResult) Err() error {
	if !r.Failed() {
		return nil
	}
	detail := strings.TrimSpace(r.Stderr)
	if detail == "" {
		detail = strings.TrimSpace(r.Stdout)
	}
	if detail == "" {
		return fmt.Errorf("%w: %s exited with %d", ErrCommandFailed, r.Command, r.ExitCode)
	}
	return fmt.Errorf("%w: %s exited with %d: %s", ErrCommandFailed, r.Command, r.ExitCode, detail)
}

type CommandRequest struct {
	Command string
	Stdin   string
	OnLine  func(stream string, line string)
}

func (c *Connection) Run(ctx context.Context, command string) (CommandResult, error) {
	return c.Exec(ctx, CommandRequest{Command: command})
}

func (c *Connection) Exec(ctx context.Context, req CommandRequest) (CommandResult, error) {
	if c == nil || c.Client == nil {
		return CommandResult{}, ErrSessionClosed
	}
	command := strings.TrimSpace(req.Command)
	if command == "" {
		return CommandResult{}, errors.New("command is required")
	}

	session, err := c.Client.NewSession()
	if err != nil {
		return CommandResult{}, fmt.Errorf("open ssh session: %w", err)
	}
	defer func() { _ = session.Close() }()

	stdout := newCapture(MaxCommandOutputBytes, "stdout", req.OnLine)
	stderr := newCapture(MaxCommandOutputBytes, "stderr", req.OnLine)
	session.Stdout = stdout
	session.Stderr = stderr
	if req.Stdin != "" {
		session.Stdin = strings.NewReader(req.Stdin)
	}

	if err := session.Start(command); err != nil {
		return CommandResult{}, fmt.Errorf("start %q: %w", command, err)
	}

	done := make(chan error, 1)
	safego.GoWith("sshclient command wait", func() {
		done <- session.Wait()
	}, func(err error) {
		done <- err
	})

	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		<-done
		return CommandResult{}, ctx.Err()
	case waitErr := <-done:
		stdout.flush()
		stderr.flush()
		result := CommandResult{
			Command: command,
			Stdout:  stdout.String(),
			Stderr:  stderr.String(),
		}
		if waitErr == nil {
			return result, nil
		}
		var exitErr *ssh.ExitError
		if errors.As(waitErr, &exitErr) {
			result.ExitCode = exitErr.ExitStatus()
			return result, nil
		}
		return result, fmt.Errorf("run %q: %w", command, waitErr)
	}
}

func (c *Connection) Upload(ctx context.Context, remotePath string, source io.Reader, mode uint32) (int64, error) {
	if c == nil || c.Client == nil {
		return 0, ErrSessionClosed
	}
	client, err := sftp.NewClient(c.Client)
	if err != nil {
		return 0, fmt.Errorf("open sftp subsystem: %w", err)
	}
	defer func() { _ = client.Close() }()

	if dir := path.Dir(remotePath); dir != "" && dir != "." && dir != "/" {
		if err := client.MkdirAll(dir); err != nil {
			return 0, fmt.Errorf("create %s: %w", dir, err)
		}
	}
	file, err := client.Create(remotePath)
	if err != nil {
		return 0, fmt.Errorf("create %s: %w", remotePath, err)
	}
	written, copyErr := copyContext(ctx, file, source)
	closeErr := file.Close()
	if copyErr != nil {
		_ = client.Remove(remotePath)
		return written, fmt.Errorf("write %s: %w", remotePath, copyErr)
	}
	if closeErr != nil {
		_ = client.Remove(remotePath)
		return written, fmt.Errorf("close %s: %w", remotePath, closeErr)
	}
	if mode != 0 {
		if err := client.Chmod(remotePath, fileMode(mode)); err != nil {
			return written, fmt.Errorf("chmod %s: %w", remotePath, err)
		}
	}
	return written, nil
}

func fileMode(mode uint32) fs.FileMode {
	return fs.FileMode(mode) & fs.ModePerm
}

func (c *Connection) Close() error {
	if c == nil || c.Client == nil {
		return nil
	}
	return c.Client.Close()
}

func copyContext(ctx context.Context, dst io.Writer, src io.Reader) (int64, error) {
	buffer := make([]byte, uploadChunkSize)
	var total int64
	for {
		if err := ctx.Err(); err != nil {
			return total, err
		}
		read, readErr := src.Read(buffer)
		if read > 0 {
			written, writeErr := dst.Write(buffer[:read])
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
		}
		if readErr == io.EOF {
			return total, nil
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

type capture struct {
	mu        sync.Mutex
	limit     int
	stream    string
	onLine    func(string, string)
	buffer    bytes.Buffer
	truncated bool
	pending   bytes.Buffer
}

func newCapture(limit int, stream string, onLine func(string, string)) *capture {
	return &capture{limit: limit, stream: stream, onLine: onLine}
}

func (c *capture) Write(payload []byte) (int, error) {
	c.mu.Lock()
	if room := c.limit - c.buffer.Len(); room > 0 {
		if len(payload) <= room {
			c.buffer.Write(payload)
		} else {
			c.buffer.Write(payload[:room])
			c.truncated = true
		}
	} else {
		c.truncated = true
	}
	lines := c.split(payload)
	c.mu.Unlock()
	c.emit(lines)
	return len(payload), nil
}

func (c *capture) split(payload []byte) []string {
	if c.onLine == nil {
		return nil
	}
	c.pending.Write(payload)
	var lines []string
	reader := bufio.NewReader(&c.pending)
	var rest bytes.Buffer
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			rest.WriteString(line)
			break
		}
		lines = append(lines, strings.TrimRight(line, "\r\n"))
	}
	c.pending.Reset()
	c.pending.Write(rest.Bytes())
	return lines
}

func (c *capture) emit(lines []string) {
	if c.onLine == nil {
		return
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		c.onLine(c.stream, line)
	}
}

func (c *capture) flush() {
	if c.onLine == nil {
		return
	}
	c.mu.Lock()
	rest := strings.TrimRight(c.pending.String(), "\r\n")
	c.pending.Reset()
	c.mu.Unlock()
	if strings.TrimSpace(rest) != "" {
		c.onLine(c.stream, rest)
	}
}

func (c *capture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.truncated {
		return c.buffer.String() + "\n… output truncated"
	}
	return c.buffer.String()
}
