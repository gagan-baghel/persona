package node

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// #21579: an owner send that restarts the Claude process mid-compaction stops the compacting process, but the
// session record stays compaction=running because the replacement process carries no compaction flags. sweepCompactions
// must end that orphaned record (defense in depth; the send path itself keeps a compaction alive, see
// TestAssistantSendKeepsCompactingProcessForRestart). A live process that still owns the compaction is left alone,
// and a newer compaction with a different StartedAt is never ended by the older sweep observation.
func TestSweepCompactionsEndsOrphanedRecordFromReplacedProcess(t *testing.T) {
	n := assistantNode(t)
	const id = "11111111-2222-3333-4444-555555555555"
	oldStart := time.Now().Add(-2 * time.Minute).UTC()

	// The record says a compaction is running; the registered process is the replacement: alive, but with none of
	// the compaction flags (the restarted process never ran /compact).
	n.state.put(id, sessionState{Compaction: &proto.Compaction{State: proto.CompactionRunning, StartedAt: oldStart}})
	replacement := &assistantProc{id: id, agent: "claude", exited: make(chan struct{})}
	n.processes.Register(id, "", replacement)

	n.sweepCompactions()

	st, _ := n.state.get(id)
	if st.Compaction == nil || st.Compaction.State != proto.CompactionFailed {
		t.Fatalf("orphaned running record = %+v, want CompactionFailed", st.Compaction)
	}
	if st.Compaction.FinishedAt == nil || st.Compaction.Error == "" {
		t.Fatalf("orphaned compaction ended without a reason: %+v", st.Compaction)
	}

	// A live process that still owns the compaction keeps the record running.
	const id2 = "22222222-3333-4444-5555-666666666666"
	liveStart := time.Now().Add(-5 * time.Second).UTC()
	n.state.put(id2, sessionState{Compaction: &proto.Compaction{State: proto.CompactionRunning, StartedAt: liveStart}})
	owning := &assistantProc{id: id2, agent: "claude", exited: make(chan struct{}), compacting: true, manual: true}
	n.processes.Register(id2, "", owning)
	n.sweepCompactions()
	st2, _ := n.state.get(id2)
	if st2.Compaction == nil || st2.Compaction.State != proto.CompactionRunning {
		t.Fatalf("owned compaction = %+v, want still running", st2.Compaction)
	}

	// A sweep observation of an old generation must not end a newer compaction that replaced the record.
	const id3 = "33333333-4444-5555-6666-777777777777"
	newStart := time.Now().UTC()
	n.state.put(id3, sessionState{Compaction: &proto.Compaction{State: proto.CompactionRunning, StartedAt: newStart}})
	// The current process owns the NEW compaction even though a stale sweep snapshot remembered the old one.
	newOwner := &assistantProc{id: id3, agent: "claude", exited: make(chan struct{}), compacting: true}
	n.processes.Register(id3, "", newOwner)
	n.sweepCompactions()
	st3, _ := n.state.get(id3)
	if st3.Compaction == nil || !st3.Compaction.StartedAt.Equal(newStart) || st3.Compaction.State != proto.CompactionRunning {
		t.Fatalf("newer compaction disturbed: %+v", st3.Compaction)
	}

	// Completion race (#21590 ARK P2): the owning process's result reader clears the compaction flags under p.mu
	// and only afterwards calls compactionEnded to move the record out of Running. A sweep landing in that gap
	// must NOT fail the compaction: the live process is the same generation that owns the record's StartedAt.
	const id4 = "44444444-5555-6666-7777-888888888888"
	finishStart := time.Now().Add(-30 * time.Second).UTC()
	n.state.put(id4, sessionState{Compaction: &proto.Compaction{State: proto.CompactionRunning, StartedAt: finishStart}})
	finishing := &assistantProc{id: id4, agent: "claude", exited: make(chan struct{}),
		compactionStartedAt: finishStart} // flags already cleared by the result reader
	n.processes.Register(id4, "", finishing)
	n.sweepCompactions()
	st4, _ := n.state.get(id4)
	if st4.Compaction == nil || st4.Compaction.State != proto.CompactionRunning {
		t.Fatalf("completion-window compaction was falsely failed: %+v", st4.Compaction)
	}
}
