package sshclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

const DefaultConnectTimeout = 10 * time.Second

var ErrAuthFailed = errors.New("ssh authentication failed")

type Target struct {
	Host     string
	Port     int
	Username string
	Password string
}

func (t Target) Address() string {
	return net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
}

type Dialer struct {
	store   KnownHostStore
	timeout atomic.Int64
}

func NewDialer(store KnownHostStore, timeout time.Duration) *Dialer {
	dialer := &Dialer{store: store}
	dialer.SetConnectTimeout(timeout)
	return dialer
}

func (d *Dialer) SetConnectTimeout(timeout time.Duration) {
	if timeout <= 0 {
		timeout = DefaultConnectTimeout
	}
	d.timeout.Store(int64(timeout))
}

func (d *Dialer) ConnectTimeout() time.Duration {
	return time.Duration(d.timeout.Load())
}

type hostKeySighting struct {
	KeyType     string
	Fingerprint string
	Pinned      bool
	PinnedID    int64
}

type Connection struct {
	Client        *ssh.Client
	Fingerprint   string
	KeyType       string
	Pinned        bool
	ServerVersion string
}

func (d *Dialer) Dial(ctx context.Context, target Target, actor Actor) (*Connection, error) {
	address := target.Address()
	timeout := d.ConnectTimeout()
	dialCtx := ctx
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		dialCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	var dialer net.Dialer
	conn, err := dialer.DialContext(dialCtx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", address, err)
	}

	if deadline, ok := dialCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	seen := &hostKeySighting{}
	config := &ssh.ClientConfig{
		User:            target.Username,
		Auth:            passwordAuth(target.Password),
		HostKeyCallback: d.hostKeyCallback(ctx, target, actor, seen),
		Timeout:         timeout,
	}

	sshConn, channels, requests, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		_ = conn.Close()
		var mismatchErr *HostKeyMismatchError
		if errors.As(err, &mismatchErr) {
			return nil, mismatchErr
		}
		if isAuthFailure(err) {
			return nil, fmt.Errorf("%w: %v", ErrAuthFailed, err)
		}
		return nil, fmt.Errorf("ssh handshake with %s: %w", address, err)
	}
	_ = conn.SetDeadline(time.Time{})

	return &Connection{
		Client:        ssh.NewClient(sshConn, channels, requests),
		Fingerprint:   seen.Fingerprint,
		KeyType:       seen.KeyType,
		Pinned:        seen.Pinned,
		ServerVersion: string(sshConn.ServerVersion()),
	}, nil
}

func passwordAuth(password string) []ssh.AuthMethod {
	return []ssh.AuthMethod{
		ssh.Password(password),
		ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
			answers := make([]string, len(questions))
			for index := range questions {
				answers[index] = password
			}
			return answers, nil
		}),
	}
}

func isAuthFailure(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unable to authenticate")
}
