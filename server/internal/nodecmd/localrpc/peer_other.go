//go:build !linux && !darwin

package localrpc

import "net"

// PeerPID: not known here. No command line counts as the assistant (cliCall); an MCP server must name a session the
// node knows as the assistant's (mcpAssistantOf).
func PeerPID(net.Conn) (int, error) { return 0, ErrNoPeer }

// SameUser: not known here, so never.
func SameUser(net.Conn) bool { return false }
