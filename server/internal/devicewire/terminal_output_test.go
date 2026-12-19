package devicewire_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestTerminalOutputWire(t *testing.T) {
	at := time.Date(2030, time.January, 1, 0, 0, 0, 0, time.UTC)
	checkMethodWire(t, devicewire.TerminalOutputMethod, "devices.terminal_output",
		devicewire.TerminalOutputCall{ConnectedAt: at, Grant: &devicewire.TerminalOutputGrant{
			MachineID: "m1", SessionID: "s1", WatchID: "watch", Nonce: "nonce", Proof: "proof",
		}},
		`{"connected_at":"2030-01-01T00:00:00Z","grant":{"machine_id":"m1","session_id":"s1","watch_id":"watch","nonce":"nonce","proof":"proof"}}`,
		devicewire.TerminalOutputGranted{Admitted: true}, `{"admitted":true}`)
	checkMethodWire(t, devicewire.TerminalOutputMethod, "devices.terminal_output",
		devicewire.TerminalOutputCall{ConnectedAt: at, Lease: &devicewire.TerminalOutputLeaseUpdate{
			MachineID: "m1", SessionID: "s1", WatchID: "watch", Nonce: "nonce", Proof: "proof", Revoke: true,
		}},
		`{"connected_at":"2030-01-01T00:00:00Z","lease":{"machine_id":"m1","session_id":"s1","watch_id":"watch","nonce":"nonce","proof":"proof","revoke":true}}`,
		devicewire.TerminalOutputGranted{}, `{"admitted":false}`)
}

func TestTerminalOutputNonceEncoding(t *testing.T) {
	nonce := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if !devicewire.ValidTerminalOutputSecret(nonce) {
		t.Fatal("valid canonical nonce refused")
	}
	for _, invalid := range []string{nonce + "=", nonce[:len(nonce)-1], nonce[:len(nonce)-1] + "B"} {
		if devicewire.ValidTerminalOutputSecret(invalid) {
			t.Fatal("noncanonical nonce accepted")
		}
	}
}
