//go:build !windows

package nodeclient

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/identity"
)

// SocketPath is where hook and mcp subprocesses reach the node.
func SocketPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(identity.SocketDir(home), "node.sock")
}

// LegacySocketPath returns the former top-level node.sock path on platforms that moved the socket
// into a DACL-isolated subdirectory, or "" elsewhere.
func LegacySocketPath() string { return "" }
