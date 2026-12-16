//go:build !linux

package protocol

import "fmt"

func openWirePacketLink(name string) (wireLink, error) {
	return nil, fmt.Errorf("wire: writing frames to %s is supported only on Linux", name)
}
