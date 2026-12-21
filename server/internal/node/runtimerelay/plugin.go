package runtimerelay

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
)

// Environment and endpoint names the node and the extension program agree on.
const (
	// SocketEnv carries the per-plugin relay endpoint (Unix path or Windows pipe).
	SocketEnv = "PERSONA_RUNTIME_SOCKET"
	// TicketEnv carries the short-lived run ticket presented in runtime.hello.
	TicketEnv = "PERSONA_RUNTIME_TICKET"
	// SocketName is the relay endpoint inside the plugin run directory.
	SocketName = "runtime.sock"
)

// StartForPlugin starts the standard per-plugin relay at <runDir>/runtime.sock.
// target dials the node RuntimeHost endpoint for every accepted connection; the
// node wiring supplies a trusted, extension-tagged in-process pipe (or a path
// dialer via DialEndpoint). An empty target is a deterministic error.
// The returned environment entries are appended to the program's env.
func StartForPlugin(extID, installID string, revision int64, runDir string, target func(context.Context) (net.Conn, error)) (*Relay, []string, error) {
	if target == nil {
		return nil, nil, fmt.Errorf("runtimerelay: missing runtime host dialer for %s", extID)
	}
	sock := filepath.Join(runDir, SocketName)
	r, ticket, err := Start(NewConfig(extID, installID, sock, revision, target))
	if err != nil {
		return nil, nil, err
	}
	return r, []string{SocketEnv + "=" + sock, TicketEnv + "=" + ticket}, nil
}
