package node

import (
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/dialogwire"
)

// ARK review of merged #26464 (P2, follow-up issue #26490): the pane-less read-only held record lived for the full
// 24h keep window and was never invalidated once Claude delivered or denied the message on the computer, so a later
// unrelated block re-showed a stale card. The log reconciliation prunes records whose transcript shows the message
// taken and drops the newest projected record once its Held-message waiting episode ends.

func heldInvRecord(text string, at time.Time) heldSend {
	return heldSend{
		send:   dialogwire.HeldSend{From: "Release lead", FromRuntime: "Antigravity", FromSession: "agy-lead", Text: text},
		cause:  dialogwire.HeldNoMode,
		held:   true,
		at:     at,
		offset: 1234,
	}
}

// A record whose transcript evidence shows the message taken is pruned.
func TestHeldSendReconcileDropsTakenRecord(t *testing.T) {
	const id = "0d000000-0000-4000-8000-00000000000f"
	now := time.Now()
	l := &heldSendLog{sent: map[string][]heldSend{id: {heldInvRecord("Pause the migration and wait for my backup confirmation.", now)}}}

	l.reconcile(id, now, func(heldSend) bool { return true }, heldEpisode{})
	if _, ok := l.latest(id, now); ok {
		t.Fatal("a record whose message was taken must be reconciled away")
	}
	if l.hasConfirmed(id, now) {
		t.Fatal("hasConfirmed must be false after the taken record is pruned")
	}
}

// The waiting dialog arms the newest record; the first terminal status afterwards (Deliver -> busy turn,
// Deny/expire -> idle) drops that occurrence. A still-waiting status keeps it.
func TestHeldSendReconcileEpisodeLatch(t *testing.T) {
	const id = "0d000000-0000-4000-8000-000000000010"
	now := time.Now()
	l := &heldSendLog{sent: map[string][]heldSend{id: {heldInvRecord("A message the owner answers on the computer.", now)}}}

	l.reconcile(id, now, nil, heldEpisode{Waiting: true})
	got, ok := l.latest(id, now)
	if !ok || !got.armed {
		t.Fatalf("waiting poll must arm and keep the newest record: %+v ok=%v", got, ok)
	}
	l.reconcile(id, now.Add(time.Second), nil, heldEpisode{Waiting: true})
	if _, ok := l.latest(id, now.Add(time.Second)); !ok {
		t.Fatal("record must survive while the dialog is open")
	}
	l.reconcile(id, now.Add(2*time.Second), nil, heldEpisode{Terminal: true})
	if _, ok := l.latest(id, now.Add(2*time.Second)); ok {
		t.Fatal("armed record must be dropped when the waiting episode ends")
	}
}

// A terminal status observed before any waiting observation must not drop a fresh record (send/status race): the
// dialog may not have been observed yet; the transcript-take predicate is the authoritative backstop.
func TestHeldSendReconcileTerminalWithoutArmKeepsRecord(t *testing.T) {
	const id = "0d000000-0000-4000-8000-000000000011"
	now := time.Now()
	l := &heldSendLog{sent: map[string][]heldSend{id: {heldInvRecord("Fresh record, status read raced.", now)}}}
	l.reconcile(id, now, nil, heldEpisode{Terminal: true})
	if _, ok := l.latest(id, now); !ok {
		t.Fatal("an un-armed record must not be dropped on a single terminal read")
	}
}

// Episode invalidation targets only the newest (projected) record: an older queued hold survives the newest dialog
// ending and is armed only once it becomes newest and is observed waiting itself. Other sessions are untouched.
func TestHeldSendReconcileScopedToNewestAndSession(t *testing.T) {
	const id = "0d000000-0000-4000-8000-000000000012"
	const other = "0d000000-0000-4000-8000-000000000013"
	now := time.Now()
	l := &heldSendLog{sent: map[string][]heldSend{
		id: {
			heldInvRecord("older queued hold", now.Add(-time.Hour)),
			heldInvRecord("newest dialog hold", now),
		},
		other: {heldInvRecord("other session hold", now)},
	}}
	l.reconcile(id, now, nil, heldEpisode{Waiting: true})
	l.reconcile(id, now.Add(time.Second), nil, heldEpisode{Terminal: true})
	got, ok := l.latest(id, now.Add(time.Second))
	if !ok || got.send.Text != "older queued hold" {
		t.Fatalf("only the answered newest record should drop; latest=%+v ok=%v", got, ok)
	}
	if got.armed {
		t.Fatal("the older record must not inherit the newest's armed latch")
	}
	if _, ok := l.latest(other, now); !ok {
		t.Fatal("other session's record must survive")
	}
	l.reconcile(id, now.Add(2*time.Second), nil, heldEpisode{Waiting: true})
	l.reconcile(id, now.Add(3*time.Second), nil, heldEpisode{Terminal: true})
	if _, ok := l.latest(id, now.Add(3*time.Second)); ok {
		t.Fatal("the older record should drop after its own episode ends")
	}
}

// Status mapping for the Claude session file states.
func TestHeldEpisodeFromProcStatus(t *testing.T) {
	for status, want := range map[string]heldEpisode{
		"waiting": {Waiting: true},
		"busy":    {Terminal: true},
		"idle":    {Terminal: true},
		"shell":   {Terminal: true},
		"":        {},
		"spare":   {},
	} {
		if got := heldEpisodeFromStatus(status); got != want {
			t.Errorf("status %q -> %+v, want %+v", status, got, want)
		}
	}
}

// Node-level reconciliation wires the transcript needle predicate to peerSeen past the send offset: a queue
// operation carrying the message after the offset prunes the record.
func TestReconcileHeldSendsUsesTranscriptTake(t *testing.T) {
	n, home := testNode(t)
	const id = "0d000000-0000-4000-8000-000000000014"
	text := "Pause the migration and wait for my backup confirmation."
	p := writeTranscript(t, home, home, id, time.Now(),
		`{"type":"system","content":"Held peer message — from Release lead (peer claims name: Persona); review"}`)
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	offset := st.Size()
	appendLines(t, p, `{"type":"queue-operation","operation":"enqueue","timestamp":"2026-12-09T02:30:00Z","content":"`+text+`"}`)
	n.heldSends.add(id, text, dialogwire.HeldSend{From: "Release lead"}, dialogwire.HeldNoMode, true, time.Now(), offset)

	n.reconcileHeldSends(id, claudeProc{SessionID: id, Status: "busy"})
	if _, ok := n.heldSends.latest(id, time.Now()); ok {
		t.Fatal("reconcileHeldSends must drop the record once the transcript shows it taken")
	}
}

// Handler-level regression for the ARK scenario: the pane-less screen fallback projects the confirmed held record
// while the dialog is open (status waiting), and stops projecting it after the computer answers (status idle and
// the armed episode ends) — the node stops emitting the stale payload, so the hub card withdraws on its next sync.
func TestSessionScreenDropsHeldAfterEpisodeEnds(t *testing.T) {
	n, home := testNode(t)
	noPaneEnv(t)
	const id = "0d000000-0000-4000-8000-000000000015"
	from := dialogwire.HeldSend{From: "Release lead", FromRuntime: "Antigravity", FromSession: "agy-lead"}
	text := "A stale card must not reappear after the computer handles the message."
	writeOutsideClaude(t, home, id, "claude-desktop-3p", "waiting", nil, nil)
	n.heldSends.add(id, text, from, dialogwire.HeldNoMode, true, time.Now(), 0)

	screen := func() map[string]any {
		res, err := request(t, n, "session.screen", map[string]any{"session_id": id, "lines": 60, "dialog": true})
		if err != nil {
			t.Fatalf("session.screen: %v", err)
		}
		return res
	}
	if _, ok := screen()["held"]; !ok {
		t.Fatal("the open waiting episode must still project the read-only held payload")
	}
	// Owner answers on the computer: the dialog closes and the process status returns to idle.
	writeOutsideClaude(t, home, id, "claude-desktop-3p", "idle", nil, nil)
	if res := screen(); func() bool { _, ok := res["held"]; return ok }() {
		t.Fatalf("stale held payload projected after the episode ended: %+v", res)
	}
}
