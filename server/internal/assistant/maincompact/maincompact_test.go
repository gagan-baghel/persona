package maincompact

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/transcript"
)

const testDefaultMainCompactWindow = 400_000

type fakeHost struct {
	mu            sync.Mutex
	session       proto.Session
	hasSession    bool
	idle          bool
	items         []proto.Item
	probeFn       func(context.Context, Ref, int) ([]proto.Item, error)
	beforeCompact func()
	compactFn     func(context.Context, Ref) error
	compacts      atomic.Int32
}

func newFakeHost() *fakeHost {
	return &fakeHost{idle: true}
}

func (h *fakeHost) setSession(sess proto.Session) {
	h.mu.Lock()
	h.session = sess
	h.hasSession = true
	h.mu.Unlock()
}

func (h *fakeHost) setItems(items ...proto.Item) {
	h.mu.Lock()
	h.items = append([]proto.Item(nil), items...)
	h.mu.Unlock()
}

func (h *fakeHost) setCompactErr(err error) {
	h.mu.Lock()
	if err == nil {
		h.compactFn = nil
	} else {
		h.compactFn = func(context.Context, Ref) error { return err }
	}
	h.mu.Unlock()
}

func (h *fakeHost) setBeforeCompact(fn func()) {
	h.mu.Lock()
	h.beforeCompact = fn
	h.mu.Unlock()
}

func (h *fakeHost) ReadSession(_ context.Context, _ Ref) (proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.session, h.hasSession
}

func (h *fakeHost) SessionIdle(_ Ref, sess proto.Session, _ Policy, _ bool) bool {
	h.mu.Lock()
	idle := h.idle
	h.mu.Unlock()
	return idle && SessionRowIdle(sess, len(sess.Background) > 0)
}

func (h *fakeHost) ProbeItems(ctx context.Context, ref Ref, limit int) ([]proto.Item, error) {
	h.mu.Lock()
	fn := h.probeFn
	items := append([]proto.Item(nil), h.items...)
	h.mu.Unlock()
	if fn != nil {
		return fn(ctx, ref, limit)
	}
	return items, nil
}

func (h *fakeHost) Compact(ctx context.Context, ref Ref) error {
	h.mu.Lock()
	before := h.beforeCompact
	fn := h.compactFn
	h.mu.Unlock()
	if before != nil {
		before()
	}
	h.compacts.Add(1)
	if fn != nil {
		return fn(ctx, ref)
	}
	return nil
}

func (h *fakeHost) Logf(string, ...any) {}

func newTestBook() (*Book, *time.Time, func(time.Duration)) {
	var b Book
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	b.SetNow(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}
	return &b, &now, advance
}

func makeStepItems(fromSeq, toSeq int, ts time.Time) []proto.Item {
	if toSeq < fromSeq {
		return nil
	}
	items := make([]proto.Item, 0, toSeq-fromSeq+1)
	for seq := fromSeq; seq <= toSeq; seq++ {
		role := "assistant"
		if seq%2 == 1 {
			role = "user"
		}
		items = append(items, proto.Item{
			Seq:  seq,
			TS:   ts,
			Role: role,
			Kind: proto.KindText,
			Text: "step",
		})
	}
	return items
}

func defaultPolicy() Policy {
	return NewPolicy(true, false, 0, testDefaultMainCompactWindow)
}

func TestTokenThresholdMath(t *testing.T) {
	for _, tc := range []struct {
		name           string
		overrideTokens int
		mainWin        int
		window         int
		want           int
	}{
		{"default 400k caps 1M Gemini window", 0, testDefaultMainCompactWindow, 1_048_576, 300_000},
		{"default 400k respects smaller 200k window", 0, testDefaultMainCompactWindow, 200_000, 150_000},
		{"default 400k respects 131k window", 0, testDefaultMainCompactWindow, 131_072, 98_304},
		{"default 400k applies when model window unknown", 0, testDefaultMainCompactWindow, 0, 300_000},
		{"main_compact_window=0 follows 1M model window", 0, 0, 1_048_576, 786_432},
		{"main_compact_window=0 follows 200k model window", 0, 0, 200_000, 150_000},
		{"main_compact_window=0 with unknown model window", 0, 0, 0, 0},
		{"custom main_compact_window=240k on 1M model", 0, 240_000, 1_048_576, 180_000},
		{"custom main_compact_window=240k on 200k model", 0, 240_000, 200_000, 150_000},
		{"saved main_auto_compact_tokens overrides window ratio", 210_000, testDefaultMainCompactWindow, 1_048_576, 210_000},
		{"saved main_auto_compact_tokens=0 restores 75% default", 0, testDefaultMainCompactWindow, 1_048_576, 300_000},
		{"out-of-range main_auto_compact_tokens falls back to 75% default", 5, testDefaultMainCompactWindow, 1_048_576, 300_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TokenThreshold(tc.overrideTokens, tc.mainWin, tc.window); got != tc.want {
				t.Fatalf("TokenThreshold(%d, %d, %d) = %d, want %d", tc.overrideTokens, tc.mainWin, tc.window, got, tc.want)
			}
		})
	}
	if !PlausibleContext(1_020_000, 1_048_576) {
		t.Fatal("1.02M tokens on a 1,048,576 Gemini window must be plausible")
	}
	if PlausibleContext(1_700_000, 1_048_576) || PlausibleContext(1_200_000, 0) {
		t.Fatal("impossible gateway token spike must be rejected")
	}
	if !ValidTokens(0) || !ValidTokens(MinTokens) || !ValidTokens(MaxTokens) || ValidTokens(MinTokens-1) || ValidTokens(MaxTokens+1) {
		t.Fatal("ValidTokens bounds check failed")
	}
}

func TestFallbackStepsBytesAndCompactionBoundary(t *testing.T) {
	ctx := context.Background()

	t.Run("unreported tokens triggers on incremental item volume bytes", func(t *testing.T) {
		ref := NewRef("server", "agy-22222222-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		h.setItems(
			proto.Item{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Analyze logs"},
			proto.Item{Seq: 10, Role: "user", Kind: proto.KindToolResult, Text: "clipped", FullSize: 300 * 1024},
			proto.Item{Seq: 24, Role: "user", Kind: proto.KindToolResult, Text: "clipped", FullSize: 280 * 1024},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 25, ContextTokens: 0, ContextWindow: 1_048_576,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("compacts = %d, want 1 via fallback byte volume", h.compacts.Load())
		}
	})

	t.Run("recent compaction notice in items resets baseline and prevents false trigger", func(t *testing.T) {
		ref := NewRef("server", "agy-33333333-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		h.setItems(
			proto.Item{Seq: 300, Role: "user", Kind: proto.KindToolResult, Text: "old huge output", FullSize: 900 * 1024},
			proto.Item{Seq: 390, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 395, Role: "user", Kind: proto.KindText, Text: "Short follow-up"},
			proto.Item{Seq: 400, Role: "assistant", Kind: proto.KindText, Text: "Short reply"},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 400, ContextTokens: 0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 120_000},
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("compacts = %d, want 0 because recent compaction notice was at seq 390", h.compacts.Load())
		}
	})

	t.Run("unreported tokens triggers on incremental steps", func(t *testing.T) {
		ref := NewRef("server", "agy-44444444-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		h.setItems(makeStepItems(1, 170, time.Time{})...)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 170, ContextTokens: 0,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("compacts = %d, want 1 via fallback step count", h.compacts.Load())
		}
	})

	t.Run("stale frozen tokens fall back to step count while fresh tokens stay authoritative", func(t *testing.T) {
		ref := NewRef("server", "agy-55555555-2222-3333-4444-555555555555")
		b, _, advance := newTestBook()
		h := newFakeHost()
		row := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 10, ContextTokens: 100_000, ContextWindow: 1_048_576,
		}
		b.ObserveSessions(ref, []proto.Session{row})
		row.Rev, row.ContextTokens = 180, 120_000
		h.setSession(row)
		b.ObserveSessions(ref, []proto.Session{row})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("fresh below-threshold tokens falsely triggered fallback: %d", h.compacts.Load())
		}

		// A request sample predating accepted input proves staleness; Rev alone does not.
		row.SetContextSampleTime(time.Date(2026, 11, 24, 11, 59, 0, 0, time.UTC))
		b.NoteInput(ref)
		advance(6 * time.Second)
		row.Rev = 350
		h.setSession(row)
		h.setItems(makeStepItems(181, 350, time.Time{})...)
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("stale frozen tokens failed to trigger fallback: %d", h.compacts.Load())
		}
	})
}

func TestReentrancyCooldownAndRecovery(t *testing.T) {
	ctx := context.Background()
	ref := NewRef("server", "agy-88888888-2222-3333-4444-555555555555")
	b, _, advance := newTestBook()
	h := newFakeHost()

	startedRPC := make(chan struct{}, 1)
	releaseRPC := make(chan struct{})
	var blockOnce sync.Once
	h.setBeforeCompact(func() {
		blockOnce.Do(func() {
			startedRPC <- struct{}{}
			<-releaseRPC
		})
	})

	row := proto.Session{
		SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
		Status: proto.StatusDone, Rev: 50, ContextTokens: 350_000, ContextWindow: 1_048_576,
	}
	h.setSession(row)

	// 1. Re-entrancy guard: a second concurrent check while the first RPC is in flight is ignored.
	doneFirst := make(chan struct{})
	go func() {
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		close(doneFirst)
	}()
	<-startedRPC
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	close(releaseRPC)
	<-doneFirst
	if h.compacts.Load() != 1 {
		t.Fatalf("concurrent checks sent %d compacts, want 1", h.compacts.Load())
	}

	// 2. While waiting for node CompactionDone (still inFlight), another settled check does not re-trigger.
	row.Rev = 52
	row.ContextTokens = 360_000
	h.setSession(row)
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 1 {
		t.Fatalf("in-flight compaction re-triggered: %d", h.compacts.Load())
	}

	// 3. Compaction finishes -> cooldown prevents immediate re-trigger even if tokens exceed threshold again.
	doneStart := b.Now()
	finished, _ := b.ObserveSessions(ref, []proto.Session{{
		SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
		Status: proto.StatusDone, Rev: 53, ContextTokens: 0, ContextWindow: 1_048_576,
		Compaction: &proto.Compaction{State: proto.CompactionDone, StartedAt: doneStart},
	}})
	if !finished {
		t.Fatal("expected compactionFinished=true on CompactionDone")
	}
	row.Rev = 60
	row.ContextTokens = 340_000
	h.setSession(row)
	advance(5 * time.Minute)
	b.NoteTurnEnded(ref)
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 1 {
		t.Fatalf("re-triggered inside cooldown window: %d", h.compacts.Load())
	}

	// 4. After cooldown expires -> busy refusal backs off briefly and allows retry on next turn end.
	advance(DefaultCooldown)
	h.setCompactErr(&rpc.Error{Code: "busy", Message: "busy"})
	b.NoteTurnEnded(ref)
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 2 {
		t.Fatalf("expected busy attempt after cooldown: %d", h.compacts.Load())
	}
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 2 {
		t.Fatalf("retried during busy cooldown: %d", h.compacts.Load())
	}
	advance(DefaultBusyCooldown + time.Second)
	h.setCompactErr(nil)
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 3 {
		t.Fatalf("did not retry after busy cooldown expired: %d", h.compacts.Load())
	}

	// 5. Unknown-method refusal permanently disables auto-compact for this unsupported node/session.
	failStart := b.Now()
	b.ObserveSessions(ref, []proto.Session{{
		SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
		Status: proto.StatusDone, Rev: 61, ContextTokens: 0, ContextWindow: 1_048_576,
		Compaction: &proto.Compaction{State: proto.CompactionDone, StartedAt: failStart},
	}})
	advance(DefaultCooldown + time.Minute)
	h.setCompactErr(errors.New("unknown method assistant.compact"))
	row.Rev = 70
	row.ContextTokens = 350_000
	h.setSession(row)
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 4 {
		t.Fatalf("expected unsupported probe attempt: %d", h.compacts.Load())
	}
	advance(time.Hour)
	row.Rev = 80
	row.ContextTokens = 380_000
	h.setSession(row)
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 4 {
		t.Fatalf("retried after permanent unknown-method refusal: %d", h.compacts.Load())
	}
}

func TestOmittedTokensPreserveBaseline(t *testing.T) {
	ctx := context.Background()

	t.Run("omitted context_tokens keeps lastTokens/peakTokens/baselineSeq intact for primary threshold", func(t *testing.T) {
		ref := NewRef("server", "agy-91111111-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()

		row := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 20, ContextTokens: 220_000, ContextWindow: 1_048_576, Hierarchy: &proto.SessionHierarchy{OutputTokens: 10_000},
		}
		h.setSession(row)
		b.ObserveSessions(ref, []proto.Session{row})

		stripped := row
		stripped.Rev = 22
		stripped.ContextTokens = 0
		stripped.ContextWindow = 0
		h.setSession(stripped)
		b.ObserveSessions(ref, []proto.Session{stripped})

		snap, ok := b.StateSnapshot(ref)
		if !ok || snap.BaselineSeq() != 0 || snap.LastTokens() != 220_000 || snap.PeakTokens() != 220_000 || snap.LastTokenChangeRev() != 20 {
			t.Fatalf("omitted snapshot clobbered state: ok=%v %+v", ok, snap)
		}

		row.Rev = 25
		row.ContextTokens = 320_000
		h.setSession(row)
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("compacts = %d, want 1 after omitted snapshot followed by growth", h.compacts.Load())
		}
	})

	t.Run("over-threshold omitted snapshot still triggers without compaction notice, and suppresses with explicit notice", func(t *testing.T) {
		ref := NewRef("server", "agy-92222222-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		high := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusWorking, Rev: 40, ContextTokens: 320_000, ContextWindow: 1_048_576,
		}
		b.ObserveSessions(ref, []proto.Session{high})
		h.setItems(proto.Item{Seq: 41, Role: "assistant", Kind: proto.KindText, Text: "Done without usage"})
		omitted := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 41, ContextTokens: 0, ContextWindow: 0,
		}
		h.setSession(omitted)
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("omitted snapshot without compaction notice triggered %d times, want 1", h.compacts.Load())
		}

		ref2 := NewRef("server", "agy-93333333-2222-3333-4444-555555555555")
		b2, _, _ := newTestBook()
		h2 := newFakeHost()
		high2 := high
		high2.SessionID = ref2.Session()
		b2.ObserveSessions(ref2, []proto.Session{high2})
		h2.setItems(proto.Item{Seq: 41, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice})
		omitted2 := omitted
		omitted2.SessionID = ref2.Session()
		h2.setSession(omitted2)
		b2.NoteTurnEnded(ref2)
		b2.TryCompact(ctx, h2, ref2, defaultPolicy(), false)
		if h2.compacts.Load() != 0 {
			t.Fatalf("omitted snapshot with explicit compaction notice triggered %d times, want 0", h2.compacts.Load())
		}
	})

	t.Run("repeated omitted snapshots never advance baselineSeq to mask fallback step growth", func(t *testing.T) {
		ref := NewRef("server", "agy-94444444-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		row := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 20, ContextTokens: 180_000, ContextWindow: 1_048_576,
		}
		b.ObserveSessions(ref, []proto.Session{row})
		for _, rev := range []int64{50, 100, 150} {
			stripped := row
			stripped.Rev = rev
			stripped.ContextTokens = 0
			b.ObserveSessions(ref, []proto.Session{stripped})
		}
		final := row
		final.Rev = 170
		final.ContextTokens = 0
		h.setSession(final)
		h.setItems(makeStepItems(1, 170, time.Time{})...)
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("repeated omitted snapshots masked fallback growth: compacts = %d, want 1", h.compacts.Load())
		}
	})
}

func TestCompactionNoticePreservesPostBoundaryOutput(t *testing.T) {
	ctx := context.Background()

	t.Run("reconstructs output baseline from post-boundary item usage and deduplicates usage IDs", func(t *testing.T) {
		ref := NewRef("server", "agy-95555555-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		h.setItems(
			proto.Item{Seq: 50, Role: "assistant", Kind: proto.KindText, Text: "Old reply", Usage: []proto.TokenUsage{{Model: "gemini-2.5-pro", Output: 90_000}}},
			proto.Item{Seq: 60, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 80, Role: "assistant", Kind: proto.KindText, Text: "Post 1", Usage: []proto.TokenUsage{{ID: "req-1", Model: "gemini-2.5-pro", Output: 30_000}}},
			proto.Item{Seq: 81, Role: "assistant", Kind: proto.KindText, Text: "Post 1 dup", Usage: []proto.TokenUsage{{ID: "req-1", Model: "gemini-2.5-pro", Output: 30_000}}},
			proto.Item{Seq: 120, Role: "assistant", Kind: proto.KindFold, Fold: &proto.Fold{
				Items: 3, Usage: []proto.TokenUsage{{Model: "gemini-2.5-pro", Output: 20_000}},
			}},
		)
		row := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 120, ContextTokens: 0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 150_000},
		}
		h.setSession(row)
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("compacted early at 50k post-boundary output: %d", h.compacts.Load())
		}
		snap, ok := b.StateSnapshot(ref)
		if !ok || snap.BaselineOutputTokens() != 100_000 {
			t.Fatalf("baselineOutputTokens = %d (ok=%v), want 100000", snap.BaselineOutputTokens(), ok)
		}

		row.Rev = 130
		row.SetOutputTokens(185_000)
		h.setSession(row)
		h.setItems(
			proto.Item{Seq: 60, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 80, Role: "assistant", Kind: proto.KindText, Text: "Post 1", Usage: []proto.TokenUsage{{ID: "req-1", Model: "gemini-2.5-pro", Output: 30_000}}},
			proto.Item{Seq: 120, Role: "assistant", Kind: proto.KindFold, Fold: &proto.Fold{
				Items: 3, Usage: []proto.TokenUsage{{Model: "gemini-2.5-pro", Output: 20_000}},
			}},
			proto.Item{Seq: 130, Role: "assistant", Kind: proto.KindText, Text: "Post 2", Usage: []proto.TokenUsage{{Model: "gemini-2.5-pro", Output: 35_000}}},
		)
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("compacts = %d, want 1 once post-boundary output reached 85k", h.compacts.Load())
		}
	})

	t.Run("triggers immediately when probed items after compaction notice already exceed 80k output", func(t *testing.T) {
		ref := NewRef("server", "agy-96666666-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		h.setItems(
			proto.Item{Seq: 60, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 90, Role: "assistant", Kind: proto.KindText, Text: "Big post-compact reply 1", Usage: []proto.TokenUsage{{Model: "gemini-2.5-pro", Output: 45_000}}},
			proto.Item{Seq: 120, Role: "assistant", Kind: proto.KindText, Text: "Big post-compact reply 2", Usage: []proto.TokenUsage{{Model: "gemini-2.5-pro", Output: 40_000}}},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 120, ContextTokens: 0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 150_000},
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("compacts = %d, want 1 immediately on 85k post-boundary output", h.compacts.Load())
		}
	})

	t.Run("without per-item usage, boundary discovery subtracts only output observed before the boundary", func(t *testing.T) {
		ref := NewRef("server", "claude-97777777-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		t0 := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
		for _, snap := range []proto.Session{
			{SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude", Status: proto.StatusDone, Rev: 4096, UpdatedAt: t0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 20_000}},
			{SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude", Status: proto.StatusDone, Rev: 9000, UpdatedAt: t0.Add(5 * time.Minute), Hierarchy: &proto.SessionHierarchy{OutputTokens: 30_000}},
		} {
			b.ObserveSessions(ref, []proto.Session{snap})
		}

		h.setItems(
			proto.Item{Seq: 26, TS: t0.Add(6 * time.Minute), Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 27, TS: t0.Add(10 * time.Minute), Role: "assistant", Kind: proto.KindText, Text: "Reply A"},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: 120_000, UpdatedAt: t0.Add(10 * time.Minute), ContextTokens: 0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 105_000},
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("compacts = %d, want 0 at 75k post-boundary output", h.compacts.Load())
		}
		snap, ok := b.StateSnapshot(ref)
		if !ok || snap.BaselineOutputTokens() != 30_000 {
			t.Fatalf("baselineOutputTokens = %d (ok=%v), want 30000 from pre-boundary timestamp sample", snap.BaselineOutputTokens(), ok)
		}

		h.setItems(
			proto.Item{Seq: 26, TS: t0.Add(6 * time.Minute), Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 27, TS: t0.Add(10 * time.Minute), Role: "assistant", Kind: proto.KindText, Text: "Reply A"},
			proto.Item{Seq: 28, TS: t0.Add(15 * time.Minute), Role: "assistant", Kind: proto.KindText, Text: "Reply B"},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: 140_000, UpdatedAt: t0.Add(15 * time.Minute), ContextTokens: 0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 115_000},
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("compacts = %d, want 1 once post-boundary output reached 85k", h.compacts.Load())
		}

		// Case B: probe-recorded Item.Seq output attribution works even when Item.TS is zero.
		ref2 := NewRef("server", "agy-98888888-2222-3333-4444-555555555555")
		b2, _, _ := newTestBook()
		h2 := newFakeHost()
		h2.setItems(proto.Item{Seq: 25, Role: "assistant", Kind: proto.KindText, Text: "Before compact"})
		h2.setSession(proto.Session{
			SessionID: ref2.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 9000, ContextTokens: 0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 30_000},
		})
		b2.NoteTurnEnded(ref2)
		b2.TryCompact(ctx, h2, ref2, defaultPolicy(), false)
		if h2.compacts.Load() != 0 {
			t.Fatalf("pre-compact probe compacted unexpectedly: %d", h2.compacts.Load())
		}
		h2.setItems(
			proto.Item{Seq: 26, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 27, Role: "assistant", Kind: proto.KindText, Text: "After compact"},
		)
		h2.setSession(proto.Session{
			SessionID: ref2.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 140_000, ContextTokens: 0, Hierarchy: &proto.SessionHierarchy{OutputTokens: 115_000},
		})
		b2.NoteTurnEnded(ref2)
		b2.TryCompact(ctx, h2, ref2, defaultPolicy(), false)
		if h2.compacts.Load() != 1 {
			t.Fatalf("compacts2 = %d, want 1 via seq-attributed 85k post-boundary output", h2.compacts.Load())
		}
	})
}

func TestByteSizedRevDoesNotFalseTrigger(t *testing.T) {
	ctx := context.Background()

	t.Run("native Claude byte-sized Rev growth with missing context_tokens does not false-trigger on small turns", func(t *testing.T) {
		ref := NewRef("server", "claude-10000001-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		h.setItems(
			proto.Item{Seq: 1, Role: "user", Kind: proto.KindText, Text: "What is 2+2?"},
			proto.Item{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "4"},
		)
		b.ObserveSessions(ref, []proto.Session{{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: 4096, ContextTokens: 0,
		}})
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: 6500, ContextTokens: 0,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("byte-sized Rev delta (4096->6500) false-triggered compaction: %d", h.compacts.Load())
		}

		h.setItems(
			proto.Item{Seq: 1, Role: "user", Kind: proto.KindText, Text: "What is 2+2?"},
			proto.Item{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "4"},
			proto.Item{Seq: 3, Role: "user", Kind: proto.KindText, Text: "And 3+3?"},
			proto.Item{Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "6"},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: 9000, ContextTokens: 0,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("second byte-sized Rev delta (6500->9000) false-triggered compaction: %d", h.compacts.Load())
		}
	})

	t.Run("native Codex byte-sized Rev with frozen below-threshold context_tokens does not false-trigger", func(t *testing.T) {
		ref := NewRef("server", "codex-10000002-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		t0 := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

		b.ObserveSessions(ref, []proto.Session{{
			SessionID: ref.Session(), Assistant: true, Agent: "codex", Launcher: "codex",
			Status: proto.StatusDone, Rev: 4096, UpdatedAt: t0, ContextTokens: 90_000, ContextWindow: 400_000,
		}})
		items := makeStepItems(1, 170, t0)
		items = append(items,
			proto.Item{Seq: 171, TS: t0.Add(2 * time.Minute), Role: "user", Kind: proto.KindText, Text: "Quick ping"},
			proto.Item{Seq: 172, TS: t0.Add(2 * time.Minute), Role: "assistant", Kind: proto.KindText, Text: "Pong"},
		)
		h.setItems(items...)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "codex", Launcher: "codex",
			Status: proto.StatusDone, Rev: 6500, UpdatedAt: t0.Add(2 * time.Minute), ContextTokens: 90_000, ContextWindow: 400_000,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("frozen tokens with 2 new items and byte-sized Rev (4096->6500) false-triggered: %d", h.compacts.Load())
		}

		h.setItems(makeStepItems(171, 335, t0.Add(5*time.Minute))...)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "codex", Launcher: "codex",
			Status: proto.StatusDone, Rev: 95_000, UpdatedAt: t0.Add(10 * time.Minute), ContextTokens: 90_000, ContextWindow: 400_000,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("compacts = %d, valid context must suppress post-freeze step fallback", h.compacts.Load())
		}
	})

	t.Run("byte-sized Rev compaction notice clears retained over-threshold tokens without comparing Seq to Rev", func(t *testing.T) {
		ref := NewRef("server", "claude-10000003-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		b.ObserveSessions(ref, []proto.Session{{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusWorking, Rev: 40_000, ContextTokens: 320_000, ContextWindow: 400_000,
		}})
		h.setItems(
			proto.Item{Seq: 20, Role: "system", Kind: proto.KindNotice, Text: transcript.CompactedNotice},
			proto.Item{Seq: 21, Role: "user", Kind: proto.KindText, Text: "Hi"},
			proto.Item{Seq: 22, Role: "assistant", Kind: proto.KindText, Text: "Hello"},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: 42_000, ContextTokens: 0, ContextWindow: 400_000,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 0 {
			t.Fatalf("compaction notice at Seq 20 under Rev 40000 failed to suppress duplicate compact: %d", h.compacts.Load())
		}
	})

	t.Run("byte-sized Rev still triggers on real 160+ steps (including folded runs) and 512 KiB item bytes", func(t *testing.T) {
		ref := NewRef("server", "claude-10000004-2222-3333-4444-555555555555")
		b, _, _ := newTestBook()
		h := newFakeHost()
		h.setItems(
			proto.Item{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Run build"},
			proto.Item{Seq: 2, Role: "assistant", Kind: proto.KindFold, Fold: &proto.Fold{Items: 160, ThroughSeq: 161}},
			proto.Item{Seq: 162, Role: "assistant", Kind: proto.KindText, Text: "Done"},
		)
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "claude", Launcher: "claude",
			Status: proto.StatusDone, Rev: 85_000, ContextTokens: 0,
		})
		b.NoteTurnEnded(ref)
		b.TryCompact(ctx, h, ref, defaultPolicy(), false)
		if h.compacts.Load() != 1 {
			t.Fatalf("compacts = %d, want 1 via 162 real post-compact steps (including fold)", h.compacts.Load())
		}

		ref2 := NewRef("server", "codex-10000005-2222-3333-4444-555555555555")
		b2, _, _ := newTestBook()
		h2 := newFakeHost()
		h2.setItems(
			proto.Item{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Inspect dumps"},
			proto.Item{Seq: 2, Role: "user", Kind: proto.KindToolResult, Text: "clipped", FullSize: 300 * 1024},
			proto.Item{Seq: 3, Role: "user", Kind: proto.KindToolResult, Text: "clipped", FullSize: 280 * 1024},
		)
		h2.setSession(proto.Session{
			SessionID: ref2.Session(), Assistant: true, Agent: "codex", Launcher: "codex",
			Status: proto.StatusDone, Rev: 620_000, ContextTokens: 0,
		})
		b2.NoteTurnEnded(ref2)
		b2.TryCompact(ctx, h2, ref2, defaultPolicy(), false)
		if h2.compacts.Load() != 1 {
			t.Fatalf("compacts2 = %d, want 1 via 580 KiB item volume", h2.compacts.Load())
		}
	})
}

func TestReliableContextSuppressesEveryFallback(t *testing.T) {
	for _, tokens := range []int32{197618, 259906} {
		t.Run(fmt.Sprint(tokens), func(t *testing.T) {
			ctx := context.Background()
			ref := NewRef("server", "claude-reliable-context")
			b, _, _ := newTestBook()
			h := newFakeHost()
			row := proto.Session{SessionID: ref.Session(), Assistant: true, Agent: "claude", Status: proto.StatusDone, Rev: 10, ContextTokens: tokens, ContextWindow: 1000000}
			row.SetOutputTokens(1000)
			b.ObserveSessions(ref, []proto.Session{row})
			row.Rev = 9000000
			row.SetOutputTokens(146948)
			items := makeStepItems(1, 170, time.Time{})
			items[0].FullSize = 900 * 1024
			h.setItems(items...)
			h.setSession(row)
			b.NoteTurnEnded(ref)
			b.TryCompact(ctx, h, ref, defaultPolicy(), false)
			if h.compacts.Load() != 0 {
				t.Fatalf("valid context %d triggered compaction via fallback", tokens)
			}
		})
	}
}

func TestRequestSampleFreshness(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	st := &state{tokensValidSinceBaseline: true, lastTokenChangeRev: 10, lastInputAt: now, seenCompactionAt: now.Add(-time.Minute)}
	row := proto.Session{Rev: 100, ContextTokens: 200000, ContextWindow: 1000000}
	for _, tc := range []struct {
		name  string
		at    time.Time
		stale bool
	}{
		{"older peer without sampling evidence", time.Time{}, false},
		{"request after input", now.Add(time.Second), false},
		{"request before input", now.Add(-time.Second), true},
		{"request before compaction", now.Add(-2 * time.Minute), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row.SetContextSampleTime(tc.at)
			reason, probe, stale := evaluateLoad(defaultPolicy(), st, row)
			if reason != "" || probe != tc.stale || stale != tc.stale {
				t.Fatalf("got %q probe=%v stale=%v", reason, probe, stale)
			}
		})
	}
}

func TestFreshContextAfterProbeSuppressesFallback(t *testing.T) {
	ctx := context.Background()
	ref := NewRef("server", "claude-refreshed-after-probe")
	b, _, _ := newTestBook()
	h := newFakeHost()
	row := proto.Session{SessionID: ref.Session(), Assistant: true, Agent: "claude", Status: proto.StatusDone, Rev: 10, ContextWindow: 1000000}
	b.ObserveSessions(ref, []proto.Session{row})
	row.Rev = 20
	row.SetOutputTokens(145948)
	h.setSession(row)
	h.probeFn = func(context.Context, Ref, int) ([]proto.Item, error) {
		updated := row
		updated.ContextTokens = 197618
		updated.SetContextSampleTime(time.Date(2026, 11, 24, 12, 0, 1, 0, time.UTC))
		h.setSession(updated)
		return makeStepItems(1, 170, time.Time{}), nil
	}
	b.NoteTurnEnded(ref)
	b.TryCompact(ctx, h, ref, defaultPolicy(), false)
	if h.compacts.Load() != 0 {
		t.Fatalf("fresh below-threshold context after probe compacted %d times", h.compacts.Load())
	}
}

func TestCodexNativeRequestEvidence(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		firstTotal, nextTotal int
		want                  int32
	}{
		{"quota_replay_stays_stale", 100000, 100000, 1},
		{"equal_context_new_request_is_fresh", 100000, 200000, 0},
		{"older_peer_without_request_identity", 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			ref := NewRef("server", "codex-native-sample")
			b, now, advance := newTestBook()
			h := newFakeHost()
			var meta transcript.Meta
			sample := func(total int, at time.Time) {
				transcript.ParseLine(1, []byte(fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":%d},"last_token_usage":{"input_tokens":90000},"model_context_window":1000000}}}`, at.Format(time.RFC3339), total)), &meta)
			}
			sample(tc.firstTotal, now.Add(-time.Minute))
			row := proto.Session{SessionID: ref.Session(), Assistant: true, Agent: "codex", Launcher: "codex", Status: proto.StatusDone, Rev: 10, ContextTokens: int32(meta.ContextTokens), ContextWindow: 1000000}
			row.SetContextSampleTime(meta.ContextAt)
			row.SetOutputTokens(1000)
			b.ObserveSessions(ref, []proto.Session{row})
			b.NoteInput(ref)
			sample(tc.nextTotal, now.Add(time.Second))
			advance(6 * time.Second)
			row.SetContextSampleTime(meta.ContextAt)
			row.Rev = 9000000
			row.SetOutputTokens(200000)
			h.setSession(row)
			b.NoteTurnEnded(ref)
			b.TryCompact(ctx, h, ref, defaultPolicy(), false)
			if h.compacts.Load() != tc.want {
				t.Fatalf("compacts=%d want=%d; native sample=%v", h.compacts.Load(), tc.want, meta.ContextAt)
			}
		})
	}
}

func TestScheduleTurnEndDelayCap(t *testing.T) {
	var b Book
	var got []time.Duration
	b.SetAfterFunc(func(d time.Duration, fn func()) *time.Timer {
		got = append(got, d)
		return nil
	})
	b.Schedule(60*time.Second, false, func() {})
	b.Schedule(60*time.Second, true, func() {})
	b.Schedule(2*time.Second, true, func() {})
	b.SetTurnEndDelay(3 * time.Second)
	b.Schedule(60*time.Second, true, func() {})

	want := []time.Duration{60 * time.Second, DefaultTurnEndDelay, 2 * time.Second, 3 * time.Second}
	if len(got) != len(want) {
		t.Fatalf("delays = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delay[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestPreemptibleRelayMatrix(t *testing.T) {
	const sup, notice, ask = "supervise", "task_notice", "ask_answer"
	for _, tc := range []struct {
		name   string
		meta   RelayMeta
		queued bool
		want   bool
	}{
		{"queued supervise", NewRelayMeta(false, false, false, false, false, false, false, false, false, sup), true, true},
		{"direct supervise", NewRelayMeta(false, false, false, false, false, false, false, false, false, sup), false, true},
		{"direct notice", NewRelayMeta(false, false, false, false, false, false, false, false, false, notice), false, true},
		{"queued sourced conversation_send", NewRelayMeta(false, false, false, false, false, false, false, false, true, "conversation_send"), true, true},
		{"direct conversation_send never preempted", NewRelayMeta(false, false, false, false, false, false, false, false, true, "conversation_send"), false, false},
		{"direct conversation_new never preempted", NewRelayMeta(false, false, false, false, false, false, false, false, true, "conversation_new"), false, false},
		{"owner flag never preempted", NewRelayMeta(true, false, false, false, false, false, false, false, false, sup), true, false},
		{"withdrawn never preempted", NewRelayMeta(false, true, false, false, false, false, false, false, false, sup), true, false},
		{"interject never preempted", NewRelayMeta(false, false, true, false, false, false, false, false, false, sup), true, false},
		{"continuation never preempted", NewRelayMeta(false, false, false, true, false, false, false, false, false, notice), true, false},
		{"tried never preempted", NewRelayMeta(false, false, false, false, true, false, false, false, false, sup), true, false},
		{"doubted never preempted", NewRelayMeta(false, false, false, false, false, true, false, false, false, sup), true, false},
		{"standalone permission never preempted", NewRelayMeta(false, false, false, false, false, false, true, false, false, "agent_permission"), false, false},
		{"card wake never preempted", NewRelayMeta(false, false, false, false, false, false, false, true, false, notice), true, false},
		{"ask_answer never preempted", NewRelayMeta(false, false, false, false, false, false, false, false, false, ask), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := PreemptibleRelay(tc.meta, tc.queued, sup, notice, ask); got != tc.want {
				t.Fatalf("PreemptibleRelay = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFastTurnInputQuietActivityAndInFlightExpiry(t *testing.T) {
	ctx := context.Background()
	ref := NewRef("server", "agy-fast-turn")
	b, _, advance := newTestBook()
	h := newFakeHost()
	policy := NewPolicy(true, true, 60_000, testDefaultMainCompactWindow)

	// Input accepted without observing StatusWorking blocks compaction within inputQuiet.
	b.NoteInput(ref)
	advance(2 * time.Second)
	doneRow := proto.Session{
		SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
		Status: proto.StatusDone, Rev: 10, ContextTokens: 70_000, ContextWindow: 1_048_576,
	}
	h.setSession(doneRow)
	if hold, tracked := b.TryCompact(ctx, h, ref, policy, true); hold || tracked || h.compacts.Load() != 0 {
		t.Fatalf("inputPending without StatusWorking should block: hold=%v tracked=%v compacts=%d", hold, tracked, h.compacts.Load())
	}

	// Fast turn (<5s) that transitions StatusWorking -> StatusDone clears inputPending on SessionsChanged.
	workingRow := doneRow
	workingRow.Status = proto.StatusWorking
	workingRow.Rev = 11
	b.ObserveSessions(ref, []proto.Session{workingRow})
	advance(time.Second) // 3s total since NoteInput (<5s inputQuiet)
	doneRow.Rev = 12
	b.ObserveSessions(ref, []proto.Session{doneRow})
	h.setSession(doneRow)
	if hold, tracked := b.TryCompact(ctx, h, ref, policy, true); !hold || !tracked || h.compacts.Load() != 1 {
		t.Fatalf("fast turn after Working->Done should compact: hold=%v tracked=%v compacts=%d", hold, tracked, h.compacts.Load())
	}

	// Activity and InFlight reflect running compaction, and InFlight expires at pendingTimeout.
	inFlight, lastIn, _ := b.Activity(ref)
	if !inFlight || lastIn.IsZero() || !b.InFlight(ref) {
		t.Fatalf("expected active compaction: inFlight=%v lastIn=%v InFlight()=%v", inFlight, lastIn, b.InFlight(ref))
	}
	advance(DefaultPendingTimeout)
	if b.InFlight(ref) {
		t.Fatal("InFlight should clear once pendingTimeout elapses")
	}
}

func TestTryCompactPreRelayHoldFailOpenFastSyncAndConcurrency(t *testing.T) {
	ctx := context.Background()
	policy := NewPolicy(true, true, 60_000, testDefaultMainCompactWindow)

	t.Run("RPC failure fails open; compacting error holds untracked", func(t *testing.T) {
		ref := NewRef("server", "agy-failopen")
		b, _, advance := newTestBook()
		h := newFakeHost()
		row := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 20, ContextTokens: 70_000, ContextWindow: 1_048_576,
		}
		h.setSession(row)
		h.setCompactErr(&rpc.Error{Code: "internal", Message: "boom"})
		if hold, tracked := b.TryCompact(ctx, h, ref, policy, true); hold || tracked {
			t.Fatalf("internal error should fail open: hold=%v tracked=%v", hold, tracked)
		}

		advance(DefaultFailureCooldown + time.Second)
		row.Rev = 21
		h.setSession(row)
		h.setCompactErr(&rpc.Error{Code: "compacting", Message: "already compacting"})
		if hold, tracked := b.TryCompact(ctx, h, ref, policy, true); !hold || tracked {
			t.Fatalf("compacting error should return hold=true tracked=false: hold=%v tracked=%v", hold, tracked)
		}
	})

	t.Run("synchronous CompactionDone during Compact RPC returns hold=false tracked=false", func(t *testing.T) {
		ref := NewRef("server", "agy-fastsync")
		b, _, _ := newTestBook()
		h := newFakeHost()
		row := proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 30, ContextTokens: 75_000, ContextWindow: 1_048_576,
		}
		h.setSession(row)
		h.setBeforeCompact(func() {
			done := row
			done.Rev = 31
			done.ContextTokens = 18_000
			done.Compaction = &proto.Compaction{State: proto.CompactionDone, StartedAt: b.Now()}
			b.ObserveSessions(ref, []proto.Session{done})
		})
		if hold, tracked := b.TryCompact(ctx, h, ref, policy, true); hold || tracked || h.compacts.Load() != 1 {
			t.Fatalf("synchronous CompactionDone should not hold: hold=%v tracked=%v compacts=%d", hold, tracked, h.compacts.Load())
		}
	})

	t.Run("concurrent TryCompact starts only one RPC and second caller sees hold=true tracked=true", func(t *testing.T) {
		ref := NewRef("server", "agy-race")
		b, _, _ := newTestBook()
		h := newFakeHost()
		inRPC := make(chan struct{}, 1)
		release := make(chan struct{})
		var once sync.Once
		h.setBeforeCompact(func() {
			once.Do(func() {
				inRPC <- struct{}{}
				<-release
			})
		})
		h.setSession(proto.Session{
			SessionID: ref.Session(), Assistant: true, Agent: "agy", Launcher: "agy",
			Status: proto.StatusDone, Rev: 40, ContextTokens: 80_000, ContextWindow: 1_048_576,
		})
		done1 := make(chan bool, 1)
		go func() {
			hold, tracked := b.TryCompact(ctx, h, ref, policy, true)
			done1 <- hold && tracked
		}()
		<-inRPC
		hold2, tracked2 := b.TryCompact(ctx, h, ref, policy, true)
		if !hold2 || !tracked2 {
			t.Fatalf("second caller: hold=%v tracked=%v, want true true", hold2, tracked2)
		}
		close(release)
		if !<-done1 || h.compacts.Load() != 1 {
			t.Fatalf("concurrent TryCompact compacts=%d, want 1", h.compacts.Load())
		}
	})
}
