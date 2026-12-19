//go:build !windows

package node

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/dialogwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// #25972: a pane-less desktop/IDE Claude with a transcript-confirmed held peer message gets Approve on its session
// row even though it has no terminal and no active AskUserQuestion/plugin card. The web's answer gate uses that
// capability to admit the read-only held card's only action, Dismiss ("Handle on the computer"); Deliver/Deny stay
// on the computer and the card carries no such options.
func TestOutsideClaudeWithConfirmedHeldSendAdvertisesApprove(t *testing.T) {
	n, f, home := herdrNode(t)
	noPaneEnv(t)
	f.reply("session.snapshot", snapshot(nil, nil, nil, nil))
	p := bgTranscript(t, home, home, sidA, "Desktop Claude")
	inbox := newFakeInbox(t, p)
	writeOutsideClaude(t, home, sidA, "claude-desktop-3p", "waiting", inbox, nil)

	// Before any kept held record: the row is blocked (waiting status) but Approve comes only from the existing
	// outside-ask/plugin paths, not from a held message.
	before := byID(listSessions(t, n))[sidA]
	if before.Capabilities == nil {
		t.Fatal("capabilities missing")
	}

	from := dialogwire.HeldSend{From: "Release lead", FromRuntime: "Antigravity", FromSession: "agy-lead"}
	n.heldSends.add(sidA, "Pause the migration and wait for my backup confirmation.", from, dialogwire.HeldNoMode, true, time.Now(), 0)

	after := byID(listSessions(t, n))[sidA]
	if after.SourceKind != proto.SourceClaudeDesktop || after.PaneID != "" {
		t.Fatalf("fixture row changed shape: %+v", after)
	}
	if after.Capabilities == nil || !after.Capabilities.Approve || after.Capabilities.Terminal {
		t.Fatalf("confirmed held send must grant Approve without Terminal: caps=%+v", after.Capabilities)
	}

	// An unconfirmed kept send (no held notice evidence) must not grant the capability.
	const sidB = "0d000000-0000-4000-8000-00000000000b"
	pB := bgTranscript(t, home, home, sidB, "IDE Claude")
	inboxB := newFakeInbox(t, pB)
	writeOutsideClaude(t, home, sidB, "claude-desktop-3p", "idle", inboxB, nil)
	n.heldSends.add(sidB, "Maybe dropped", dialogwire.HeldSend{From: "Lead"}, "", false, time.Now(), 0)
	rowB := byID(listSessions(t, n))[sidB]
	if rowB.Capabilities != nil && rowB.Capabilities.Approve {
		t.Fatalf("unconfirmed held send must not grant Approve: %+v", rowB.Capabilities)
	}
}
