package node

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"epsgen/internal/safego"
	"epsgen/internal/uplink"
)

const (
	minBackoff = 500 * time.Millisecond
	maxBackoff = 15 * time.Second
	stableFor  = 30 * time.Second
)

type Role interface {
	Hello() (uplink.Hello, error)
	Attach(peer *uplink.Peer, welcome uplink.Welcome)
	Serve(ctx context.Context, peer *uplink.Peer, welcome uplink.Welcome)
}

type Options struct {
	ConsoleURL string
	TLS        *tls.Config
	Label      string
}

func Run(ctx context.Context, opts Options, role Role) {
	endpoint, err := Endpoint(opts.ConsoleURL)
	if err != nil {
		log.Printf("%s: uplink disabled: %v", opts.Label, err)
		return
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: opts.TLS}}
	backoff := minBackoff
	for ctx.Err() == nil {
		started := time.Now()
		err := session(ctx, endpoint, client, role, opts.Label)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > stableFor {
			backoff = minBackoff
		}
		delay := retryDelay(backoff)
		log.Printf("%s: uplink to %s ended: %v (retry in %s)", opts.Label, endpoint, err, delay)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		if backoff *= 2; backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func retryDelay(backoff time.Duration) time.Duration {
	if backoff <= 0 {
		return 0
	}
	half := backoff / 2
	return half + time.Duration(rand.Int64N(int64(backoff-half)+1))
}

func Endpoint(consoleURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(consoleURL))
	if err != nil {
		return "", fmt.Errorf("parse console url: %w", err)
	}
	switch parsed.Scheme {
	case "https", "wss":
		parsed.Scheme = "wss"
	default:
		return "", fmt.Errorf("console url %q must use https", consoleURL)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("console url %q has no host", consoleURL)
	}
	parsed.Path = uplink.Path
	parsed.RawQuery = ""
	return parsed.String(), nil
}

func session(ctx context.Context, endpoint string, client *http.Client, role Role, label string) error {
	hello, err := role.Hello()
	if err != nil {
		return err
	}
	handshakeCtx, cancel := context.WithTimeout(ctx, uplink.HandshakeTimeout)
	defer cancel()
	conn, response, err := websocket.Dial(handshakeCtx, endpoint, &websocket.DialOptions{
		HTTPClient:   client,
		Subprotocols: []string{uplink.Subprotocol},
	})
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		return err
	}
	if conn.Subprotocol() != uplink.Subprotocol {
		_ = conn.CloseNow()
		return fmt.Errorf("console negotiated subprotocol %q, expected %q", conn.Subprotocol(), uplink.Subprotocol)
	}
	raw, err := uplink.Marshal(uplink.TypeHello, 0, hello)
	if err != nil {
		_ = conn.CloseNow()
		return err
	}
	if err := conn.Write(handshakeCtx, websocket.MessageText, raw); err != nil {
		_ = conn.CloseNow()
		return err
	}
	envelope, err := uplink.ReadEnvelope(handshakeCtx, conn, uplink.TypeWelcome)
	if err != nil {
		_ = conn.CloseNow()
		var refused *uplink.Error
		if errors.As(err, &refused) {
			return fmt.Errorf("console refused the node: %w", err)
		}
		return err
	}
	var welcome uplink.Welcome
	if err := uplink.Decode(envelope.Payload, &welcome); err != nil {
		_ = conn.CloseNow()
		return fmt.Errorf("decode welcome: %w", err)
	}
	if welcome.Version != "" && welcome.Version != uplink.ProtocolVersion {
		_ = conn.CloseNow()
		return fmt.Errorf("console selected protocol version %q, expected %q", welcome.Version, uplink.ProtocolVersion)
	}
	log.Printf("%s: uplink to %s is up session=%s host_id=%d", label, endpoint, welcome.Session, welcome.HostID)

	peer := uplink.NewPeer(conn)
	role.Attach(peer, welcome)
	peer.KeepAlive(uplink.DefaultPingInterval)
	serveCtx, stopServe := context.WithCancel(ctx)
	defer stopServe()
	safego.Go("node role", func() { role.Serve(serveCtx, peer, welcome) })
	return peer.Run(ctx)
}
