//go:build !windows

package runtimerelay

import (
	"context"
	"fmt"
	"net"
	"os"

	"github.com/nwverse/persona/server/internal/osproc"
)

// maxUnixSocketPath keeps the path within the shortest platform sun_path
// limit (macOS is 104 including the NUL terminator; Linux is 108).
const maxUnixSocketPath = 104

func validateEndpointPath(path string) error {
	if len(path) > maxUnixSocketPath {
		return fmt.Errorf("runtimerelay: socket path %d bytes exceeds the %d-byte Unix limit; shorten the node data directory",
			len(path), maxUnixSocketPath)
	}
	return nil
}

func listenEndpoint(path string) (net.Listener, error) {
	// osproc seals accepted connections close-on-exec so a plugin spawned after the
	// listen cannot inherit a live relay connection on macOS (#7765).
	return osproc.Listen("unix", path)
}

func hardenEndpoint(path string) error {
	// Only the node user may connect: the socket carries runtime identity.
	return os.Chmod(path, 0o600)
}

func removeEndpoint(path string) {
	_ = os.Remove(path)
}

// DialEndpoint connects to a RuntimeHost Unix socket.
func DialEndpoint(ctx context.Context, path string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}
