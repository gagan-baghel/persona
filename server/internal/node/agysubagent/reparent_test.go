package agysubagent_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/node/agysubagent"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestReparentSessionsAttachesSubagentsToLiveHerdrPane(t *testing.T) {
	const (
		conv       = "11111111-2222-4333-8444-555555555551"
		subConv    = "11111111-2222-4333-8444-555555555552"
		deepConv   = "11111111-2222-4333-8444-555555555553"
		askingConv = "11111111-2222-4333-8444-555555555554"
	)
	agyID := "agy-" + conv
	subID := "agy-" + subConv
	deepID := "agy-" + deepConv
	askingID := "agy-" + askingConv

	asking := proto.Session{SessionID: askingID, Status: proto.StatusBlocked}
	asking.SetAskingParentSessionID(agyID)

	sessions := []proto.Session{
		{SessionID: "agy-w1-p1", Status: proto.StatusWorking, PaneID: "p1"},
		{SessionID: subID, Status: proto.StatusWorking, IsSubagent: true, ParentSessionID: agyID},
		{SessionID: deepID, Status: proto.StatusWorking, IsSubagent: true, ParentSessionID: subID, RootSessionID: agyID},
		asking,
	}

	agysubagent.ReparentSessions(sessions, nil, map[string]string{
		"agy-w1-p1": agyID,
	})

	if sessions[1].ParentSessionID != "agy-w1-p1" {
		t.Fatalf("subagent ParentSessionID = %q, want agy-w1-p1", sessions[1].ParentSessionID)
	}
	if sessions[2].ParentSessionID != subID || sessions[2].RootSessionID != "agy-w1-p1" {
		t.Fatalf("deep subagent parent=%q root=%q, want parent=%q root=agy-w1-p1", sessions[2].ParentSessionID, sessions[2].RootSessionID, subID)
	}
	if got := sessions[3].AskingParentSessionID(); got != "agy-w1-p1" {
		t.Fatalf("asking subagent AskingParentSessionID = %q, want agy-w1-p1", got)
	}
}

func TestReparentSessionsPrecedenceBetweenHerdrPaneAndClaims(t *testing.T) {
	const conv = "22222222-3333-4444-8555-666666666661"
	agyID := "agy-" + conv

	// Live pane wins over an offline runtime claim.
	sessions := []proto.Session{
		{SessionID: "agy-w2-p1", Status: proto.StatusWorking, PaneID: "p1"},
		{SessionID: "paseo-1", Status: proto.StatusOffline},
		{SessionID: "agy-sub", Status: proto.StatusWorking, IsSubagent: true, ParentSessionID: agyID},
	}
	agysubagent.ReparentSessions(
		sessions,
		map[string]agysubagent.Claim{conv: agysubagent.NewClaim("paseo-1", false)},
		map[string]string{"agy-w2-p1": agyID},
	)
	if sessions[2].ParentSessionID != "agy-w2-p1" {
		t.Fatalf("offline claim overrode live pane: got %q, want agy-w2-p1", sessions[2].ParentSessionID)
	}

	// Live runtime claim wins over a pane.
	sessions[1].Status = proto.StatusWorking
	sessions[2].ParentSessionID = agyID
	agysubagent.ReparentSessions(
		sessions,
		map[string]agysubagent.Claim{conv: agysubagent.NewClaim("paseo-1", true)},
		map[string]string{"agy-w2-p1": agyID},
	)
	if sessions[2].ParentSessionID != "paseo-1" {
		t.Fatalf("live claim did not override pane: got %q, want paseo-1", sessions[2].ParentSessionID)
	}

	// Companion row still present: leave ParentSessionID on agy-<conv>.
	sessionsWithCompanion := []proto.Session{
		{SessionID: "agy-w2-p1", Status: proto.StatusWorking, PaneID: "p1"},
		{SessionID: agyID, Status: proto.StatusWorking},
		{SessionID: "agy-sub", Status: proto.StatusWorking, IsSubagent: true, ParentSessionID: agyID},
	}
	agysubagent.ReparentSessions(sessionsWithCompanion, nil, map[string]string{"agy-w2-p1": agyID})
	if sessionsWithCompanion[2].ParentSessionID != agyID {
		t.Fatalf("reparented when companion row was still present: got %q, want %q", sessionsWithCompanion[2].ParentSessionID, agyID)
	}

	// Absent pane in agyRuntimeIDs must not block fallback to a present offline runtime claim.
	sessionsAbsentPane := []proto.Session{
		{SessionID: "paseo-1", Status: proto.StatusOffline},
		{SessionID: "agy-sub", Status: proto.StatusWorking, IsSubagent: true, ParentSessionID: agyID},
	}
	agysubagent.ReparentSessions(
		sessionsAbsentPane,
		map[string]agysubagent.Claim{conv: agysubagent.NewClaim("paseo-1", false)},
		map[string]string{"agy-w2-gone": agyID},
	)
	if sessionsAbsentPane[1].ParentSessionID != "paseo-1" {
		t.Fatalf("absent pane blocked offline runtime claim: got %q, want paseo-1", sessionsAbsentPane[1].ParentSessionID)
	}
}
