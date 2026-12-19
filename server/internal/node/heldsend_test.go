package node

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/dialogwire"
)

// A screen card's read of a held-message dialog gets the message the node sent that the dialog shows (#25941): the
// newest kept one whose first words are in its message rows. Another session's, one whose words are not on the screen,
// an expired one and a screen without the dialog get nothing.
func TestHeldSendOnScreen(t *testing.T) {
	raw, err := os.ReadFile("../screen/testdata/claude-2.1.337-held-message-120.txt")
	if err != nil {
		t.Fatal(err)
	}
	screenText := string(raw)
	const id = "0d000000-0000-4000-8000-00000000000a"
	from := dialogwire.HeldSend{From: "Release lead", FromRuntime: "Antigravity", FromSession: "agy-lead"}
	var l heldSendLog
	if _, ok := l.on(id, screenText); ok {
		t.Fatal("nothing kept, something found")
	}
	now := time.Now()
	l.add(id, "Drop the staging database tonight", from, "", false, now, 0)
	if _, ok := l.on(id, screenText); ok {
		t.Fatal("a message the dialog does not show was taken for it")
	}
	const text = "Pause the database migration you are running now and wait until I confirm the backup is done (about 20 more minutes).\n\nThen paste the rollback script."
	l.add(id, text, from, dialogwire.HeldNoMode, true, now, 0)
	l.add("another-session", text, dialogwire.HeldSend{From: "Someone else"}, "", false, now, 0)
	got, ok := l.on(id, screenText)
	if !ok || got.Text != text || got.From != "Release lead" || got.FromRuntime != "Antigravity" || got.FromSession != "agy-lead" {
		t.Fatalf("on: %+v %v", got, ok)
	}
	if _, ok := l.on(id, "⏺ Done.\n\n❯ "); ok {
		t.Fatal("a screen without the dialog")
	}
	var old heldSendLog
	old.add(id, text, from, "", false, now.Add(-heldSendKeep-time.Minute), 0)
	if _, ok := old.on(id, screenText); ok {
		t.Fatal("an expired message")
	}
}

// A Claude session Persona cannot read a terminal pane from (the desktop app or an IDE extension) never shows the
// held-message dialog on a screen read, so the screen-matched `on` path cannot feed its card (#25972). The node still
// keeps the message it sent with the sender and full text; `latest` hands the newest live one to the read-only card
// projection without requiring a dialog match. Expired entries and other sessions are not returned.
func TestHeldSendLatestForReadOnlyCard(t *testing.T) {
	const id = "0d000000-0000-4000-8000-00000000000b"
	from := dialogwire.HeldSend{From: "Release lead", FromRuntime: "Antigravity", FromSession: "agy-lead"}
	now := time.Now()

	var l heldSendLog
	if _, ok := l.latest(id, now); ok {
		t.Fatal("empty log returned a held send")
	}

	l.add(id, "older message", from, dialogwire.HeldMismatch, true, now.Add(-time.Hour), 0)
	newest := "Pause the migration and wait for my backup confirmation."
	l.add(id, newest, from, dialogwire.HeldNoMode, true, now, 0)
	l.add("other-session", "someone else's message", dialogwire.HeldSend{From: "Someone else"}, "", false, now, 0)

	got, ok := l.latest(id, now)
	if !ok {
		t.Fatal("latest live held send not found")
	}
	if got.send.Text != newest || got.send.From != "Release lead" || got.send.FromRuntime != "Antigravity" || got.send.FromSession != "agy-lead" {
		t.Fatalf("latest = %+v, want the newest full HeldSend", got)
	}
	if got.cause != dialogwire.HeldNoMode || !got.held {
		t.Fatalf("latest record lost cause/evidence: cause=%q held=%v", got.cause, got.held)
	}
	if rev := got.cardRev(); len(rev) != 16 || !strings.HasPrefix(rev, "ro") {
		t.Fatalf("cardRev = %q, want ro + 14 hex chars", rev)
	}
	// The same occurrence is stable across reads; a different text/time is a new revision.
	if got.cardRev() != got.cardRev() {
		t.Fatal("cardRev not stable for one record")
	}

	// The newest entry past the keep window is skipped; an older live one is still returned.
	var aged heldSendLog
	aged.add(id, "still live", from, "", true, now.Add(-time.Minute), 0)
	aged.add(id, "expired newest", from, "", true, now.Add(-heldSendKeep-time.Minute), 0)
	got, ok = aged.latest(id, now)
	if !ok || got.send.Text != "still live" {
		t.Fatalf("latest should skip the expired newest and return the older live one: %+v %v", got, ok)
	}
}
