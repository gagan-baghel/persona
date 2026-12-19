package runtimesdk

import (
	"encoding/json"
	"testing"
)

// The node relays an extension process over a private runtime.sock and injects
// PERSONA_RUNTIME_TICKET. The client must present that ticket in
// runtime.hello so the node's fail-closed grant check accepts the canonical
// runtime id instead of forcing an ext:<id>/ namespace.
func TestHelloCarriesRelayTicket(t *testing.T) {
	t.Setenv("PERSONA_RUNTIME_TICKET", "ticket-from-env")

	c, err := NewClient(Config{Runtime: "traex"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if c.cfg.RelayTicket != "ticket-from-env" {
		t.Fatalf("cfg.RelayTicket = %q, want ticket-from-env", c.cfg.RelayTicket)
	}
	req := c.buildHelloRequest()
	if req.RelayTicket != "ticket-from-env" {
		t.Fatalf("hello RelayTicket = %q, want ticket-from-env", req.RelayTicket)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["relay_ticket"] != "ticket-from-env" {
		t.Fatalf("hello wire relay_ticket = %v, want ticket-from-env", wire["relay_ticket"])
	}
}

// An explicit Config.RelayTicket wins over the environment, and an empty
// ticket stays omitted on direct/daemon connections.
func TestHelloRelayTicketPrecedenceAndOmit(t *testing.T) {
	t.Setenv("PERSONA_RUNTIME_TICKET", "ticket-from-env")

	c, err := NewClient(Config{Runtime: "traex", RelayTicket: "explicit"})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.buildHelloRequest().RelayTicket; got != "explicit" {
		t.Fatalf("explicit ticket = %q, want explicit", got)
	}

	t.Setenv("PERSONA_RUNTIME_TICKET", "")
	d, err := NewClient(Config{Runtime: "traex"})
	if err != nil {
		t.Fatal(err)
	}
	req := d.buildHelloRequest()
	if req.RelayTicket != "" {
		t.Fatalf("empty ticket = %q, want empty", req.RelayTicket)
	}
	raw, _ := json.Marshal(req)
	var wire map[string]any
	_ = json.Unmarshal(raw, &wire)
	if _, ok := wire["relay_ticket"]; ok {
		t.Fatalf("relay_ticket must be omitted when empty: %s", raw)
	}
}
