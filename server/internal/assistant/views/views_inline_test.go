package views

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/histguard"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type inlineMemStore struct {
	platformtest.MemStore
	mu     sync.Mutex
	blocks map[string]map[string]db.AssistantViewBlockRow
}

func (s *inlineMemStore) RegisterAssistantViewBlock(_ context.Context, row db.AssistantViewBlockRow) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.blocks == nil {
		s.blocks = map[string]map[string]db.AssistantViewBlockRow{}
	}
	if s.blocks[row.Conversation] == nil {
		s.blocks[row.Conversation] = map[string]db.AssistantViewBlockRow{}
	}
	if _, exists := s.blocks[row.Conversation][row.Key]; exists {
		return false, nil
	}
	s.blocks[row.Conversation][row.Key] = row
	return true, nil
}

func (s *inlineMemStore) AssistantViewBlockKeys(_ context.Context, conversation string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.blocks[conversation]))
	for k := range s.blocks[conversation] {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

func (s *inlineMemStore) RecordAssistantViewErrors(context.Context, string, string, string, []string, time.Time) error {
	return nil
}

type inlineCallHost struct {
	*fakeHub
	store   platform.Store
	onItems func(ctx context.Context, params any) ([]proto.Item, error)
}

func (h *inlineCallHost) Store() platform.Store { return h.store }

func (h *inlineCallHost) ConversationAvailable(context.Context, string, string) error { return nil }

func (h *inlineCallHost) Call(ctx context.Context, device, method string, params, out any) error {
	if method == assistantwire.DeviceSessionItems && h.onItems != nil {
		items, err := h.onItems(ctx, params)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(map[string]any{"items": items, "history": "h1"})
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	return h.fakeHub.Call(ctx, device, method, params, out)
}

const testInlineCard = "```persona-view\n" +
	`{"fallback":"Pick","sections":[{"items":[{"type":"row","title":"Go","action":{"id":"go","reply":"Go"}}]}]}` + "\n```"

func TestIsAntigravityInlineSessionMatchesDesktopVariants(t *testing.T) {
	for _, tc := range []struct {
		name string
		sid  string
		sess proto.Session
		want bool
	}{
		{"agy prefix", "agy-123", proto.Session{}, true},
		{"desktop-agy prefix", "desktop-agy-123", proto.Session{}, true},
		{"agy agent", "conv-1", proto.Session{Agent: "agy"}, true},
		{"antigravity-desktop agent", "conv-1", proto.Session{Agent: "antigravity-desktop"}, true},
		{"antigravity-desktop launcher", "conv-1", proto.Session{Launcher: "antigravity-desktop"}, true},
		{"claude session", "conv-1", proto.Session{Agent: "claude", Launcher: "claude"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAntigravityInlineSession(tc.sid, tc.sess); got != tc.want {
				t.Fatalf("IsAntigravityInlineSession(%q, %+v) = %v, want %v", tc.sid, tc.sess, got, tc.want)
			}
		})
	}
}

func TestWorkingInlineReconcileThrottlesActiveTurnAndArmsRetriesOnlyOnNewCard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := newFakeHub().withMachine()
		st := &inlineMemStore{}
		const sid = "agy-throttle-test"
		ref := assistantwire.SessionRef{MachineID: "server", SessionID: sid}
		f.base.SetSessions("server", proto.Session{
			SessionID: sid, Agent: "agy", Assistant: true, Status: proto.StatusWorking, Rev: 1,
		})

		t0 := time.Now().UTC()
		var mu sync.Mutex
		items := []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, TS: t0, Text: "turn 1"},
			{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0.Add(time.Second), Text: "working"},
		}
		var calls atomic.Int32
		host := &inlineCallHost{
			fakeHub: f,
			store:   st,
			onItems: func(ctx context.Context, _ any) ([]proto.Item, error) {
				if ctx.Value(histguard.InlineViewSourceKey{}) == nil {
					t.Errorf("expected InlineViewSourceKey on AGY reconcile")
				}
				calls.Add(1)
				mu.Lock()
				defer mu.Unlock()
				return slices.Clone(items), nil
			},
		}
		comp := New(host)
		advance := func(d time.Duration) {
			<-time.After(d)
			synctest.Wait()
		}

		// Sustained 1 tick/sec for 60s during a single active turn with no inline views:
		// initial tick + initial +4s/+20s retries, then cooldown bounds periodic checks.
		for range 60 {
			comp.ReconcileWorkingInlineTurn(ctx, ref, true, false)
			advance(time.Second)
		}
		if gotCalls := calls.Load(); gotCalls > 8 {
			t.Fatalf("60s working turn issued %d reconciles, want <= 8", gotCalls)
		}

		// At T=60s a trailing cooldown timer is armed for T=65s.
		// Path A (P1-2): live push already registered provisional ID t1@temp#0/0 in Postgres before queued Turn 2 starts.
		// Even though RegisterAssistantViewBlock returns created=false, seeing the new settled candidate ID t1@temp#0
		// must arm +4s/+20s retries so the flushed final ID t1@final#1/0 is still caught.
		preRegistered := proto.Item{ID: "t1@temp#0", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0.Add(time.Second), Text: testInlineCard}
		comp.RegisterInlineViews(ctx, assistantwire.SessionItems{MachineID: "server", SessionID: sid, Items: []proto.Item{preRegistered}})
		mu.Lock()
		items = []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, TS: t0, Text: "turn 1"},
			preRegistered,
			{ID: "u2#0", Seq: 3, Role: "user", Kind: proto.KindText, TS: t0.Add(2 * time.Second), Text: "queued turn 2"},
			{ID: "t2@live#0", Seq: 4, Role: "assistant", Kind: proto.KindText, TS: t0.Add(3 * time.Second), Text: testInlineCard},
		}
		mu.Unlock()
		comp.ReconcileWorkingInlineTurn(ctx, ref, true, false)
		advance(5 * time.Second)

		keys, _ := st.AssistantViewBlockKeys(ctx, sid)
		if !slices.Equal(keys, []string{"t1@temp#0/0"}) {
			t.Fatalf("after queued turn scan with pre-registered provisional card: keys=%v", keys)
		}

		mu.Lock()
		items[1].ID = "t1@final#1"
		mu.Unlock()
		advance(4 * time.Second)

		keys, _ = st.AssistantViewBlockKeys(ctx, sid)
		if !slices.Equal(keys, []string{"t1@final#1/0", "t1@temp#0/0"}) {
			t.Fatalf("Path A missed final AGY export after pre-registered provisional card: keys=%v", keys)
		}

		// Drain +20s timer cleanly before bubble exits.
		advance(16 * time.Second)
	})
}

func TestWorkingInlineReconcileTurnBoundaryCoversDelayedAGYExport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f := newFakeHub().withMachine()
		st := &inlineMemStore{}
		const sid = "desktop-agy-boundary"
		ref := assistantwire.SessionRef{MachineID: "server", SessionID: sid}
		f.base.SetSessions("server", proto.Session{
			SessionID: sid, Agent: "antigravity-desktop", Assistant: true, Status: proto.StatusWorking, Rev: 1,
		})

		t0 := time.Now().UTC()
		var mu sync.Mutex
		items := []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, TS: t0, Text: "turn 1"},
			{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0.Add(time.Second), Text: "working"},
		}
		host := &inlineCallHost{
			fakeHub: f,
			store:   st,
			onItems: func(context.Context, any) ([]proto.Item, error) {
				mu.Lock()
				defer mu.Unlock()
				return slices.Clone(items), nil
			},
		}
		comp := New(host)
		advance := func(d time.Duration) {
			<-time.After(d)
			synctest.Wait()
		}

		// Initial working scan sets settledClean=true after observing no settled cards, and drains +4s/+20s.
		comp.ReconcileWorkingInlineTurn(ctx, ref, true, false)
		advance(25 * time.Second)

		// Path B (P1-2): explicit turn boundary (e.g. WokeByTask or Done->Working) fires BEFORE AGY flushes
		// Turn 1's transcript. Even though settledClean was true and SettledTurnItems is initially empty,
		// turnBoundary=true clears settledClean, bypasses cooldown, and pre-arms +4s/+20s retries.
		comp.ReconcileWorkingInlineTurn(ctx, ref, true, true)
		synctest.Wait()

		// 3s later AGY flushes Turn 1's exported card + Turn 2's prompt.
		advance(3 * time.Second)
		mu.Lock()
		items = []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, TS: t0, Text: "turn 1"},
			{ID: "t1@final#1", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0.Add(time.Second), Text: testInlineCard},
			{ID: "u2#0", Seq: 3, Role: "user", Kind: proto.KindText, Wake: true, TS: t0.Add(2 * time.Second), Text: "wake"},
		}
		mu.Unlock()
		advance(1 * time.Second) // +4s retry fires

		keys, _ := st.AssistantViewBlockKeys(ctx, sid)
		if !slices.Equal(keys, []string{"t1@final#1/0"}) {
			t.Fatalf("Path B missed delayed export after turn boundary: keys=%v, want [t1@final#1/0]", keys)
		}

		// Drain +20s timer cleanly before bubble exits.
		advance(16 * time.Second)
	})
}

func TestWorkingInlineTimerStoppedOnContextCancelAndClear(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		f := newFakeHub().withMachine()
		st := &inlineMemStore{}
		const sid = "claude-cancel-timer"
		ref := assistantwire.SessionRef{MachineID: "server", SessionID: sid}
		f.base.SetSessions("server", proto.Session{
			SessionID: sid, Agent: "claude", Assistant: true, Status: proto.StatusWorking, Rev: 1,
		})
		var calls atomic.Int32
		host := &inlineCallHost{
			fakeHub: f,
			store:   st,
			onItems: func(context.Context, any) ([]proto.Item, error) {
				calls.Add(1)
				return nil, nil
			},
		}
		comp := New(host)
		// Run 1st working scan, then queue a cooldown timer via a 2nd tick, then cancel ctx.
		comp.ReconcileWorkingInlineTurn(ctx, ref, false, false)
		synctest.Wait()
		comp.ReconcileWorkingInlineTurn(ctx, ref, false, false)
		synctest.Wait()
		cancel()
		synctest.Wait()

		comp.inlineReconcile.mu.Lock()
		timerCount := len(comp.inlineReconcile.workingTimer)
		comp.inlineReconcile.mu.Unlock()
		if timerCount != 0 {
			t.Fatalf("workingTimer not stopped on ctx cancel: %d active", timerCount)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("calls after cancel = %d, want 1", got)
		}
	})
}

func TestNonAntigravityReconcileUsesDurableHistoryPath(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	st := &inlineMemStore{}
	const sid = "claude-session"
	f.base.SetSessions("server", proto.Session{
		SessionID: sid, Agent: "claude", Assistant: true, Status: proto.StatusWorking, Rev: 1,
	})
	var sawSourceKey atomic.Bool
	host := &inlineCallHost{
		fakeHub: f,
		store:   st,
		onItems: func(ctx context.Context, _ any) ([]proto.Item, error) {
			if ctx.Value(histguard.InlineViewSourceKey{}) != nil {
				sawSourceKey.Store(true)
			}
			return nil, nil
		},
	}
	comp := New(host)
	comp.ReconcileInlineTurn(ctx, assistantwire.SessionRef{MachineID: "server", SessionID: sid})
	if sawSourceKey.Load() {
		t.Fatal("non-AGY reconcile must not set InlineViewSourceKey (should allow durable Postgres history and shared reads)")
	}
}
