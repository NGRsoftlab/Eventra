//go:build !linux

package protocol

import (
	"context"
	"fmt"
)

type rawUDPSender struct{}

func newRawUDPSender(target string) (*rawUDPSender, error) {
	return nil, fmt.Errorf("raw UDP source IP spoofing is supported only on Linux")
}

func (s *rawUDPSender) Send(ctx context.Context, payload []byte, sourceIP string, sourcePort int) error {
	return fmt.Errorf("raw UDP source IP spoofing is supported only on Linux")
}

func (s *rawUDPSender) Close() error {
	return nil
}
