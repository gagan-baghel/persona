package idleness

import (
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestConversationsCapsRefs(t *testing.T) {
	var list []proto.Session
	for i := range 3*MaxRefs + 1 {
		list = append(list, proto.Session{SessionID: fmt.Sprintf("c%02d", i), Assistant: true, Status: proto.StatusWorking})
	}
	r := Conversations(list)
	if len(r.Blockers()) != 1 || r.Blockers()[0].Count() != len(list) || len(r.Blockers()[0].Refs()) != MaxRefs {
		t.Fatalf("blockers = %+v", r.Blockers())
	}
}

func TestConversationsCountsWorkingAndCompactingUnderBothCodes(t *testing.T) {
	r := Conversations([]proto.Session{{
		SessionID: "a1", Title: "Trip", Assistant: true, Status: proto.StatusWorking,
		Compaction: &proto.Compaction{State: proto.CompactionRunning},
	}})
	if len(r.Blockers()) != 2 || r.Blockers()[0].Code() != ConversationTurn || r.Blockers()[1].Code() != ConversationCompaction {
		t.Fatalf("blockers = %+v, want conversation_turn then conversation_compaction", r.Blockers())
	}
	for _, b := range r.Blockers() {
		if b.Count() != 1 || len(b.Refs()) != 1 || b.Refs()[0].ID() != "a1" {
			t.Fatalf("blocker %+v, want one ref a1", b)
		}
	}
}

func TestConversationCompactionRefsBoundary(t *testing.T) {
	for _, n := range []int{1, MaxRefs, MaxRefs + 1} {
		var list []proto.Session
		for i := range n {
			list = append(list, proto.Session{SessionID: fmt.Sprintf("k%02d", i), Assistant: true,
				Compaction: &proto.Compaction{State: proto.CompactionRunning}})
		}
		r := Conversations(list)
		if len(r.Blockers()) != 1 || r.Blockers()[0].Code() != ConversationCompaction {
			t.Fatalf("n=%d: blockers = %+v", n, r.Blockers())
		}
		wantRefs := min(n, MaxRefs)
		if r.Blockers()[0].Count() != n || len(r.Blockers()[0].Refs()) != wantRefs {
			t.Fatalf("n=%d: count=%d refs=%d, want count %d refs %d", n, r.Blockers()[0].Count(), len(r.Blockers()[0].Refs()), n, wantRefs)
		}
	}
}

func TestReportKeepsOrderAndFirstReason(t *testing.T) {
	var r Report
	if !r.Idle() || r.Reason() != "" {
		t.Fatal("zero report is not idle")
	}
	r.Add(HubRequest, 0, "ignored")
	r.Add(NodeRequest, -1, "ignored")
	if !r.Idle() {
		t.Fatal("nonpositive counts block idle")
	}
	r.Add(HubRequest, 2, "hub request")
	var other Report
	other.Add(TaskStarting, 1, "starting")
	merged := r.Merge(other)
	if merged.Idle() || merged.Reason() != "hub request" || len(merged.Blockers()) != 2 || merged.Blockers()[0].Code() != HubRequest || merged.Blockers()[1].Code() != TaskStarting {
		t.Fatalf("report = %+v", merged)
	}
	if HubRequest.String() != "hub_request" {
		t.Fatal("diagnostic code changed")
	}
}

func TestConversationsFiltersInactiveAndNonAssistant(t *testing.T) {
	r := Conversations([]proto.Session{
		{SessionID: "agent", Status: proto.StatusWorking, Compaction: &proto.Compaction{State: proto.CompactionRunning}},
		{SessionID: "idle", Assistant: true},
		{SessionID: "starting", Title: "Trip", Assistant: true, Starting: true},
	})
	if len(r.Blockers()) != 1 || r.Blockers()[0].Count() != 1 || r.Blockers()[0].Code() != ConversationTurn {
		t.Fatalf("report = %+v", r)
	}
	ref := r.Blockers()[0].Refs()[0]
	if ref.Kind() != "conversation" || ref.ID() != "starting" || ref.Title() != "Trip" {
		t.Fatalf("ref = %+v", ref)
	}
}

type extensions struct{ serving, busy int64 }

func (e extensions) Serving() int64      { return e.serving }
func (e extensions) BusySessions() int64 { return e.busy }

// The extensions' requests and the sessions they report through host.busy are separate blockers, each only when held.
func TestExtensionsReportsRequestsAndBusySessions(t *testing.T) {
	if r := Extensions(extensions{}); !r.Idle() {
		t.Fatalf("idle extensions: %+v", r.Blockers())
	}
	r := Extensions(extensions{busy: 2})
	if b := r.Blockers(); len(b) != 1 || b[0].Code() != ExtensionBusy || b[0].Count() != 2 ||
		r.Reason() != "2 session(s) the extensions say they serve (host.busy)" {
		t.Fatalf("busy: %+v (%q)", b, r.Reason())
	}
	r = Extensions(extensions{serving: 1, busy: 3})
	if b := r.Blockers(); len(b) != 2 || b[0].Code() != ExtensionRequest || b[0].Count() != 1 || b[1].Code() != ExtensionBusy || b[1].Count() != 3 {
		t.Fatalf("both: %+v", b)
	}
}
