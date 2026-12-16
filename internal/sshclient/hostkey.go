package sshclient

import (
	"context"
	"errors"
	"fmt"
	"net"

	"golang.org/x/crypto/ssh"
)

var (
	ErrKnownHostNotFound = errors.New("pinned host key not found")
	ErrKnownHostExists   = errors.New("host key is already pinned")
)

type KnownHost struct {
	ID          int64
	OwnerID     int64
	Host        string
	Port        int
	KeyType     string
	Fingerprint string
}

type KnownHostStore interface {
	GetKnownHost(ctx context.Context, owner int64, host string, port int) (KnownHost, error)
	PinKnownHost(ctx context.Context, record KnownHost) (KnownHost, error)
}

type Actor struct {
	UserID   int64
	Username string
}

type HostKeyMismatchError struct {
	Host        string
	Port        int
	KeyType     string
	Pinned      string
	Offered     string
	PinnedKeyID int64
}

func (e *HostKeyMismatchError) Error() string {
	return fmt.Sprintf("host key for %s changed: pinned %s, offered %s",
		net.JoinHostPort(e.Host, fmt.Sprint(e.Port)), e.Pinned, e.Offered)
}

func (d *Dialer) hostKeyCallback(ctx context.Context, target Target, actor Actor, seen *hostKeySighting) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fingerprint := ssh.FingerprintSHA256(key)
		seen.KeyType = key.Type()
		seen.Fingerprint = fingerprint

		pinned, err := d.store.GetKnownHost(ctx, actor.UserID, target.Host, target.Port)
		switch {
		case err == nil:
			if pinned.Fingerprint == fingerprint {
				return nil
			}
			return mismatch(target, pinned, fingerprint, key.Type())
		case !errors.Is(err, ErrKnownHostNotFound):
			return fmt.Errorf("read pinned host key: %w", err)
		}

		stored, err := d.store.PinKnownHost(ctx, KnownHost{
			OwnerID:     actor.UserID,
			Host:        target.Host,
			Port:        target.Port,
			KeyType:     key.Type(),
			Fingerprint: fingerprint,
		})
		if errors.Is(err, ErrKnownHostExists) {
			pinned, getErr := d.store.GetKnownHost(ctx, actor.UserID, target.Host, target.Port)
			if getErr != nil {
				return fmt.Errorf("read pinned host key: %w", getErr)
			}
			if pinned.Fingerprint == fingerprint {
				return nil
			}
			return mismatch(target, pinned, fingerprint, key.Type())
		}
		if err != nil {
			return fmt.Errorf("pin host key: %w", err)
		}
		seen.Pinned = true
		seen.PinnedID = stored.ID
		return nil
	}
}

func mismatch(target Target, pinned KnownHost, offered string, keyType string) *HostKeyMismatchError {
	return &HostKeyMismatchError{
		Host:        target.Host,
		Port:        target.Port,
		KeyType:     keyType,
		Pinned:      pinned.Fingerprint,
		Offered:     offered,
		PinnedKeyID: pinned.ID,
	}
}
