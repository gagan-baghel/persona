package idleclose

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func TestCandidateIDs(t *testing.T) {
	row := proto.Session{SessionID: "row-1"}
	row.SetAliases([]string{"alias-a", "row-1", " alias-b "})
	raw := proto.Session{SessionID: "live-1"}
	raw.SetAliases([]string{"alias-a", "live-alias"})

	got := CandidateIDs("req-1", row, true, raw, true)
	want := []string{"req-1", "row-1", "alias-a", "alias-b", "live-1", "live-alias"}
	if len(got) != len(want) {
		t.Fatalf("CandidateIDs = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("CandidateIDs = %#v, want %#v (first mismatch at %d)", got, want, i)
		}
	}
}

func TestCandidateIDsSkipsMissingRows(t *testing.T) {
	row := proto.Session{SessionID: "row-1"}
	got := CandidateIDs("req-1", row, false, proto.Session{}, false)
	if want := []string{"req-1"}; len(got) != len(want) || got[0] != want[0] {
		t.Fatalf("found=false listed=false => %#v, want %#v", got, want)
	}

	// An empty/blank request id is dropped, but row ids still contribute.
	got = CandidateIDs("   ", proto.Session{SessionID: "row-1"}, true, proto.Session{}, false)
	if want := []string{"row-1"}; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("blank sid => %#v, want %#v", got, want)
	}
}

func TestHasUnresolvedCard(t *testing.T) {
	cases := []struct {
		name string
		s    proto.Session
		want bool
	}{
		{"plain idle", proto.Session{Status: proto.StatusIdle}, false},
		{"pending interactions", proto.Session{PendingInteractions: 2}, true},
		{"blocked status", proto.Session{Status: proto.StatusBlocked}, true},
		{"needs-you state", proto.Session{State: proto.StateNeedsYou}, true},
		{"working", proto.Session{Status: proto.StatusWorking}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasUnresolvedCard(tc.s); got != tc.want {
				t.Fatalf("HasUnresolvedCard = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestLiveStatusSafe(t *testing.T) {
	cases := []struct {
		name string
		s    proto.Session
		want bool
	}{
		{"idle", proto.Session{Status: proto.StatusIdle}, true},
		{"done", proto.Session{Status: proto.StatusDone}, true},
		{"working", proto.Session{Status: proto.StatusWorking}, false},
		{"blocked", proto.Session{Status: proto.StatusBlocked}, false},
		{"unknown status", proto.Session{Status: proto.StatusUnknown}, false},
		{"empty status", proto.Session{}, false},
		{"unknown state rejects even idle", proto.Session{Status: proto.StatusIdle, State: proto.StateUnknown}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := LiveStatusSafe(tc.s); got != tc.want {
				t.Fatalf("LiveStatusSafe = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsConfirmedOffline(t *testing.T) {
	bareOffline := proto.Session{Status: proto.StatusOffline}
	withPane := proto.Session{Status: proto.StatusOffline, PaneID: "pane"}
	withHost := proto.Session{Status: proto.StatusOffline, Host: "host"}
	online := proto.Session{Status: proto.StatusIdle}

	if !IsConfirmedOffline(bareOffline, bareOffline, false) {
		t.Fatal("bare inventory row should be confirmed offline when not listed")
	}
	if !IsConfirmedOffline(bareOffline, bareOffline, true) {
		t.Fatal("bare row and bare live row should be confirmed offline")
	}
	if IsConfirmedOffline(withPane, bareOffline, false) {
		t.Fatal("inventory row with a pane is not confirmed offline")
	}
	if IsConfirmedOffline(withHost, bareOffline, false) {
		t.Fatal("inventory row with a host is not confirmed offline")
	}
	if IsConfirmedOffline(bareOffline, withPane, true) {
		t.Fatal("listed live row with a pane is not confirmed offline")
	}
	if IsConfirmedOffline(bareOffline, withHost, true) {
		t.Fatal("listed live row with a host is not confirmed offline")
	}
	if IsConfirmedOffline(bareOffline, online, true) {
		t.Fatal("listed live row that is online is not confirmed offline")
	}
}

func TestIsExternalOrDesktop(t *testing.T) {
	if IsExternalOrDesktop(proto.Session{}) {
		t.Fatal("plain Persona session is neither external nor desktop")
	}
	if !IsExternalOrDesktop(proto.Session{SourceKind: "codex_history"}) {
		t.Fatal("any SourceKind marks an external session")
	}
	if !IsExternalOrDesktop(proto.Session{AgentSurface: transcript.SurfaceDesktop}) {
		t.Fatal("desktop surface is excluded")
	}
}

// TestBusyForIdleArchiveCoversCloseAndWakeTerms pins the equivalence with the
// root's historical sessionBusyForIdleArchive composition. Every term from
// agentCloseBusy/agentArchiveBusy/wakePending must be represented.
func TestBusyForIdleArchiveCoversCloseAndWakeTerms(t *testing.T) {
	busy := []struct {
		name string
		s    proto.Session
	}{
		{"working status", proto.Session{Status: proto.StatusWorking}},
		{"blocked status", proto.Session{Status: proto.StatusBlocked}},
		{"unknown status", proto.Session{Status: proto.StatusUnknown}},
		{"working state", proto.Session{State: proto.StateWorking}},
		{"needs you state", proto.Session{State: proto.StateNeedsYou}},
		{"pending card", proto.Session{PendingInteractions: 1}},
		{"loop", proto.Session{Loop: &proto.LoopInfo{}}},
		{"queued", proto.Session{Queued: []string{"next"}}},
		{"port", proto.Session{Ports: []proto.Port{{}}}},
		{"starting", proto.Session{Starting: true}},
		{"background working", proto.Session{BackgroundWorking: true}},
		{"background waiting", proto.Session{BackgroundWaiting: true}},
		{"wake pending work", proto.Session{Work: &proto.WorkState{WakeAt: time.Now().Add(time.Hour)}}},
		{"work blocked", proto.Session{Work: &proto.WorkState{Phase: proto.WorkBlocked}}},
	}
	for _, tc := range busy {
		t.Run(tc.name, func(t *testing.T) {
			if !BusyForIdleArchive(tc.s) {
				t.Fatalf("BusyForIdleArchive(%s) = false, want true", tc.name)
			}
		})
	}

	idle := proto.Session{Status: proto.StatusIdle}
	if BusyForIdleArchive(idle) {
		t.Fatal("plain idle session must not be busy for idle archive")
	}
}
