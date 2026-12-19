package node

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/dialogwire"
)

// #25972: a Claude session Persona cannot read a terminal pane from (desktop app / IDE) has no screen dialog, so the
// screen-matched held path (`heldSends.on` against parsed dialog rows) never fires. When the node itself sent the
// peer message and Claude's transcript wrote the "Held peer message" notice (the record's held flag), session.screen
// with dialog=true and an empty/offline read returns the newest confirmed HeldSend as a read-only `held` payload:
// sender, full text, the hold cause and a stable occurrence rev, with no Deliver/Deny keys. The assistant card then
// renders the no-Deliver/Deny read-only form.
func TestSessionScreenReturnsLatestHeldForPaneLessSession(t *testing.T) {
	n, _ := testNode(t)
	const id = "0d000000-0000-4000-8000-00000000000c"
	from := dialogwire.HeldSend{From: "Release lead", FromRuntime: "Antigravity", FromSession: "agy-lead"}
	now := time.Now()
	n.heldSends.add(id, "older held message", from, dialogwire.HeldMismatch, true, now.Add(-time.Hour), 0)
	const newest = "Pause the migration and wait for my backup confirmation."
	n.heldSends.add(id, newest, from, dialogwire.HeldNoMode, true, now, 0)

	// No terminal pane / no screen text: readScreen returns offline/empty; the handler must still surface the held send.
	res, err := request(t, n, "session.screen", map[string]any{
		"session_id": id,
		"lines":      60,
		"dialog":     true,
	})
	if err != nil {
		t.Fatalf("session.screen: %v", err)
	}
	heldRaw, ok := res["held"]
	if !ok || heldRaw == nil {
		t.Fatalf("session.screen did not return read-only held payload: %+v", res)
	}
	held, ok := heldRaw.(map[string]any)
	if !ok {
		t.Fatalf("held payload type %T: %+v", heldRaw, heldRaw)
	}
	if held["text"] != newest || held["from"] != "Release lead" || held["from_runtime"] != "Antigravity" || held["from_session"] != "agy-lead" {
		t.Fatalf("held payload = %+v, want newest full HeldSend", held)
	}
	if held["cause"] != string(dialogwire.HeldNoMode) {
		t.Fatalf("held cause = %v, want %q", held["cause"], dialogwire.HeldNoMode)
	}
	rev, _ := res["dialog_rev"].(string)
	if len(rev) != 16 || rev[:2] != "ro" {
		t.Fatalf("dialog_rev = %q, want ro + 14 hex chars", rev)
	}
	if _, hasRevInHeld := held["rev"]; hasRevInHeld {
		t.Fatalf("rev must ride dialog_rev, not the held payload: %+v", held)
	}
	// Read-only projection carries no dialog option keys (Deliver/Deny are absent), so the web card shows the
	// "handle it on the computer" form rather than action buttons.
	if _, hasDeliver := held["deliver"]; hasDeliver {
		t.Fatalf("read-only held must not carry a deliver key: %+v", held)
	}
	if _, hasDeny := held["deny"]; hasDeny {
		t.Fatalf("read-only held must not carry a deny key: %+v", held)
	}
}

// A kept send without Claude's held-notice evidence (the inbox read it but the session only did not take it within
// the confirm window: peer_unconfirmed, possibly dropped) must not become the read-only held card: showing it as held
// would assert a wait on the computer the transcript does not evidence.
func TestSessionScreenHidesUnconfirmedKeptSendForPaneLessSession(t *testing.T) {
	n, _ := testNode(t)
	const id = "0d000000-0000-4000-8000-00000000000e"
	from := dialogwire.HeldSend{From: "Release lead"}
	n.heldSends.add(id, "A message that may have been dropped", from, "", false, time.Now(), 0)
	res, err := request(t, n, "session.screen", map[string]any{"session_id": id, "lines": 60, "dialog": true})
	if err != nil {
		t.Fatalf("session.screen: %v", err)
	}
	if _, ok := res["held"]; ok {
		t.Fatalf("unconfirmed kept send must not project a held payload: %+v", res)
	}
}

// Without a kept held message the pane-less screen response stays ordinary (no held key).
func TestSessionScreenNoHeldForPaneLessSession(t *testing.T) {
	n, _ := testNode(t)
	const id = "0d000000-0000-4000-8000-00000000000d"
	res, err := request(t, n, "session.screen", map[string]any{"session_id": id, "lines": 60, "dialog": true})
	if err != nil {
		t.Fatalf("session.screen: %v", err)
	}
	if _, ok := res["held"]; ok {
		t.Fatalf("expected no held payload for a session with no kept send: %+v", res)
	}
}

// The transcript notice parser names the same three hold causes the on-screen dialog shows, accepts the
// Persona-signed notice the fake inbox writes, and ignores a notice signed by another peer or an unrelated line.
func TestPeerHeldNoticeCause(t *testing.T) {
	cases := []struct {
		name    string
		content string // the system notice's Content (JSON-encoded as a transcript line)
		raw     string // when set, the exact transcript line instead of a {"type":"system",...} envelope
		want    dialogwire.HeldCause
		wantOK  bool
	}{
		{"generic review line", "Held peer message — from an unidentified session [verified pid 1] (peer claims name: Persona); preview: «x» — not delivered to Claude (1 held). Review it below.", "", "", true},
		{"no mode asserted", "Held peer message — from Release lead (peer claims name: Persona); The sender did not attest its permission mode, and this session bypasses prompts. Review it below.", "", dialogwire.HeldNoMode, true},
		{"mode mismatch", "Held peer message — from Release lead (peer claims name: Persona); The sending session's permission mode class doesn't match this session's. Review it below.", "", dialogwire.HeldMismatch, true},
		{"setting hold", `Held peer message — from Release lead (peer claims name: Persona); This project sets "crossSessionInbound" to "hold".`, "", dialogwire.HeldSetting, true},
		{"other peer signature", "Held peer message — from someone (peer claims name: Other); The sender did not attest its permission mode.", "", dialogwire.HeldNoMode, false},
		{"unrelated system line", "", `{"type":"system","content":"something else"}`, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "transcript.jsonl")
			line := tc.raw
			if line == "" {
				b, err := json.Marshal(map[string]string{"type": "system", "content": tc.content})
				if err != nil {
					t.Fatal(err)
				}
				line = string(b)
			}
			if err := os.WriteFile(path, []byte(line+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, ok := peerHeldNotice(path, 0)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want %v (cause %q)", ok, tc.wantOK, got)
			}
			if ok && got != tc.want {
				t.Fatalf("cause=%q want %q", got, tc.want)
			}
		})
	}
}
