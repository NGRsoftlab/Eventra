//go:build !linux

package protocol

import "fmt"

func openWireLoadSink(name string, _ int) (WireLoadSink, error) {
	return nil, fmt.Errorf("wire_load: interface %s: генерация кадров в карту поддерживается только на Linux", name)
}
