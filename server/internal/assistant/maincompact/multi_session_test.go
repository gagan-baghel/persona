package maincompact

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// The book tracks the main conversation and several direction leads at once; the old
// single-slot eviction dropped every other ref on each new Note/TryCompact.
func TestBookKeepsMultipleSessions(t *testing.T) {
	b, _, _ := newTestBook()
	ctx := context.Background()
	policy := defaultPolicy()

	main := NewRef("server", "main-multi-1111")
	lead1 := NewRef("server", "lead-multi-2222")
	lead2 := NewRef("server", "lead-multi-3333")

	row := func(id string, tokens int32, rev int64) proto.Session {
		return proto.Session{
			SessionID: id, Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: rev, ContextTokens: tokens, ContextWindow: 1_048_576,
		}
	}
	hMain := newFakeHost()
	hMain.setSession(row(main.Session(), 350_000, 10))
	hLead1 := newFakeHost()
	hLead1.setSession(row(lead1.Session(), 360_000, 10))
	hLead2 := newFakeHost()
	hLead2.setSession(row(lead2.Session(), 370_000, 10))

	b.NoteTurnEnded(main)
	b.NoteTurnEnded(lead1)
	b.NoteTurnEnded(lead2)

	if _, ok := b.StateSnapshot(main); !ok {
		t.Fatal("main state was evicted by a later lead")
	}
	if _, ok := b.StateSnapshot(lead1); !ok {
		t.Fatal("lead1 state was evicted by a later lead")
	}

	if _, _ = b.TryCompact(ctx, hMain, main, policy, false); hMain.compacts.Load() != 1 {
		t.Fatalf("main compacted=%d want 1", hMain.compacts.Load())
	}
	if _, _ = b.TryCompact(ctx, hLead1, lead1, policy, false); hLead1.compacts.Load() != 1 {
		t.Fatalf("lead1 compacted=%d want 1", hLead1.compacts.Load())
	}
	if _, _ = b.TryCompact(ctx, hLead2, lead2, policy, false); hLead2.compacts.Load() != 1 {
		t.Fatalf("lead2 compacted=%d want 1", hLead2.compacts.Load())
	}
}

// The map stays bounded as the tracked set changes.
func TestBookEvictsBeyondBound(t *testing.T) {
	var b Book
	for i := 0; i < maxTrackedSessions+10; i++ {
		b.NoteInput(NewRef("server", fmt.Sprintf("session-%04d", i)))
	}
	b.mu.Lock()
	n := len(b.bySession)
	b.mu.Unlock()
	if n > maxTrackedSessions {
		t.Fatalf("tracked sessions=%d exceed bound %d", n, maxTrackedSessions)
	}
}

func TestTakeAuditDistinguishesFailureAndReplay(t *testing.T) {
	b := &Book{}
	ref := NewRef("box", "main")
	now := time.Now()
	observe := func(state string, at time.Time) {
		b.ObserveSessions(ref, []proto.Session{{SessionID: "main", Compaction: &proto.Compaction{State: state, StartedAt: at}}})
	}
	observe(proto.CompactionRunning, now)
	observe(proto.CompactionFailed, now)
	if _, ok := b.TakeAudit(ref); ok {
		t.Fatal("failed")
	}
	next := now.Add(time.Minute)
	observe(proto.CompactionDone, next)
	if since, ok := b.TakeAudit(ref); !ok || !since.Equal(next) {
		t.Fatal(since, ok)
	}
	observe(proto.CompactionDone, next)
	if _, ok := b.TakeAudit(ref); ok {
		t.Fatal("replay")
	}
}

func TestNativeContextDropRequestsOneProbe(t *testing.T) {
	b, now, advance := newTestBook()
	ref := NewRef("box", "main")
	before := *now
	row := proto.Session{SessionID: "main", ContextTokens: 100000, Status: proto.StatusDone, UpdatedAt: before}
	b.ObserveSessions(ref, []proto.Session{row})
	if _, ready := b.TakeAudit(ref); ready {
		t.Fatal("initial observation")
	}
	advance(time.Minute)
	row.ContextTokens = 20000
	row.UpdatedAt = *now
	b.ObserveSessions(ref, []proto.Session{row})
	if since, ready := b.TakeAudit(ref); !ready || !since.Equal(before) {
		t.Fatal(since, ready)
	}
	b.ObserveSessions(ref, []proto.Session{row})
	if _, ready := b.TakeAudit(ref); ready {
		t.Fatal("replayed sample")
	}
}

func TestNativeDropWithoutTimestampSkipsAudit(t *testing.T) {
	b, _, _ := newTestBook()
	ref := NewRef("box", "main")
	b.mu.Lock()
	b.stateLocked(ref).peakTokens = 100000
	b.mu.Unlock()
	b.ObserveSessions(ref, []proto.Session{{SessionID: "main", ContextTokens: 20000, Status: proto.StatusDone}})
	if _, ok := b.TakeAudit(ref); ok {
		t.Fatal("unbounded historical probe")
	}
}
