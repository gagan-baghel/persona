//go:build !windows

package runtimesdk

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
)

// DefaultSocketPath returns the local personad runtime socket path, honoring
// PERSONA_RUNTIME_SOCKET first, then PERSONA_HOME (the node's runtime home),
// and finally ~/.persona/runtime.sock.
func DefaultSocketPath() string {
	if override := strings.TrimSpace(os.Getenv("PERSONA_RUNTIME_SOCKET")); override != "" {
		return override
	}
	dir := personaStateDir()
	if dir == "" {
		return "runtime.sock"
	}
	return filepath.Join(dir, "runtime.sock")
}

func dialDefault(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", addr)
}

func socketExists(addr string) bool {
	if addr == "" {
		return false
	}
	_, err := os.Stat(addr)
	return err == nil
}
