package devicewire

import (
	"encoding/base64"
	"time"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	CapabilityTerminalOutput = "terminal_local_output"

	MethodTerminalOutput       = "devices.terminal_output"
	MethodTerminalOutputGrant  = "terminal.output.grant"
	MethodTerminalOutputUpdate = "terminal.output.lease"

	TerminalOutputLease   = 15 * time.Second
	TerminalOutputRenewal = 5 * time.Second
)

var TerminalOutputMethod = buswire.Method[TerminalOutputCall, TerminalOutputGranted]{Name: MethodTerminalOutput}

// TerminalFrame is the canonical Node event, also sent on an admitted local output socket.
type TerminalFrame struct {
	SessionID wireids.SessionID `json:"session_id"`
	Epoch     string            `json:"epoch"`
	Seq       int               `json:"seq"`
	Full      bool              `json:"full"`
	Cols      int               `json:"cols"`
	Rows      int               `json:"rows"`
	Data      string            `json:"data"`
}

// TerminalOutputCall pins dispatch to the Manager's currently adopted Node connection.
// Exactly one operation is present.
type TerminalOutputCall struct {
	ConnectedAt time.Time                  `json:"connected_at"`
	Grant       *TerminalOutputGrant       `json:"grant,omitempty"`
	Lease       *TerminalOutputLeaseUpdate `json:"lease,omitempty"`
}

// TerminalOutputWatchID identifies one negotiated terminal watch.
type TerminalOutputWatchID string

// TerminalOutputGrant binds an independently opened local socket to this watch.
type TerminalOutputGrant struct {
	MachineID wireids.MachineID     `json:"machine_id"`
	SessionID wireids.SessionID     `json:"session_id"`
	WatchID   TerminalOutputWatchID `json:"watch_id"`
	Nonce     string                `json:"nonce"`
	Proof     string                `json:"proof"`
}

// TerminalOutputLeaseUpdate renews or revokes an existing admission.
type TerminalOutputLeaseUpdate struct {
	MachineID wireids.MachineID     `json:"machine_id"`
	SessionID wireids.SessionID     `json:"session_id"`
	WatchID   TerminalOutputWatchID `json:"watch_id"`
	Nonce     string                `json:"nonce"`
	Proof     string                `json:"proof"`
	Revoke    bool                  `json:"revoke,omitempty"`
}

type TerminalOutputGranted struct {
	Admitted bool `json:"admitted"`
}

func ValidTerminalOutputSecret(value string) bool {
	if len(value) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(value)
	return err == nil && len(decoded) == 32
}
