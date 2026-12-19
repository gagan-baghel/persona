//go:build windows

package runtimerelay

import (
	"context"
	"fmt"
	"net"

	"github.com/tailscale/go-winio"
)

// maxPipeName is a conservative Windows named-pipe name bound.
const maxPipeName = 256

func validateEndpointPath(path string) error {
	if len(path) > maxPipeName {
		return fmt.Errorf("runtimerelay: pipe name %d bytes exceeds %d", len(path), maxPipeName)
	}
	return nil
}

// listenEndpoint opens a Windows named pipe. The node root supplies the
// \\.\pipe\persona-runtime-... name; the pipe inherits the creating user's
// security context and is removed by the OS when the listener closes.
func listenEndpoint(path string) (net.Listener, error) {
	return winio.ListenPipe(path, nil)
}

func hardenEndpoint(string) error { return nil }

func removeEndpoint(string) {}

// DialEndpoint connects to a RuntimeHost Windows named pipe.
func DialEndpoint(ctx context.Context, path string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, path)
}
