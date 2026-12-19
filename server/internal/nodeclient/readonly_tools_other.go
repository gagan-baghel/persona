//go:build !windows

package nodeclient

import (
	"context"
	"net"
)

func retryReadonlyToolDial(_ context.Context, _ string, _ any, errorValue error) (net.Conn, error) {
	return nil, errorValue
}
