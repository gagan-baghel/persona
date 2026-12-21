package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/proto"
)

// lifecycleHost wraps the fake core Service with thread-safe RunCtx swapping and
// deterministic blocking hooks so every workbench goroutine can be synchronized
// via channels with zero time.Sleep.
type lifecycleHost struct {
	*Service

	ctxMu  sync.RWMutex
	runCtx context.Context

	hookMu       sync.RWMutex
	onPost       func(ctx context.Context) (string, error)
	onUpdateCard func(ctx context.Context) error
	onTasks      func(ctx context.Context) ([]*botcard.Card, []string)
	onDraftReply func(ctx context.Context, id string) (assistantwire.WorkbenchItem, string, error)
	onReplyInbox func(ctx context.Context, id string) (bool, error)

	postCalls   atomic.Int32
	updateCalls atomic.Int32
}

func newLifecycleEnv(t *testing.T) (*lifecycleHost, *Layer, context.CancelFunc) {
	t.Helper()
	f := newFakeHub()
	f.answerApp(AppFeishu, FeishuStatusGet, func(json.RawMessage) (any, error) {
		return assistantwire.FeishuStatus{
			Ready:    true,
			Enabled:  true,
			Owner:    "ou_owner",
			Features: assistantwire.FeishuFeatures{Main: true, Agents: true, Board: true, Workbench: true},
		}, nil
	})
	f.answerApp(AppFeishu, assistantwire.FeishuPin, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
	f.answerApp(AppFeishu, assistantwire.FeishuRecall, func(json.RawMessage) (any, error) { return map[string]any{}, nil })
	f.answerApp(AppFeishu, FeishuPost, func(json.RawMessage) (any, error) { return map[string]any{"message_id": "om_post"}, nil })
	f.answerApp(AppFeishu, FeishuUpdateCard, func(json.RawMessage) (any, error) { return map[string]any{}, nil })

	baseSvc := newTestService(t, f)
	runCtx, cancel := context.WithCancel(context.Background())
	h := &lifecycleHost{Service: baseSvc, runCtx: runCtx}
	l := New(h)
	l.turns.board.now = baseSvc.clock
	t.Cleanup(func() {
		cancel()
		drainCtx, drainCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer drainCancel()
		if err := l.Wait(drainCtx); err != nil {
			t.Errorf("cleanup Layer.Wait failed: %v", err)
		}
	})
	return h, l, cancel
}

func (h *lifecycleHost) RunCtx() context.Context {
	h.ctxMu.RLock()
	defer h.ctxMu.RUnlock()
	return h.runCtx
}

func (h *lifecycleHost) setRunCtx(ctx context.Context) {
	h.ctxMu.Lock()
	h.runCtx = ctx
	h.ctxMu.Unlock()
}

func (h *lifecycleHost) Post(ctx context.Context, to assistantwire.ChannelTarget, replyTo string, card *botcard.Card, fallback, key string) (string, error) {
	h.postCalls.Add(1)
	h.hookMu.RLock()
	fn := h.onPost
	h.hookMu.RUnlock()
	if fn != nil {
		return fn(ctx)
	}
	return h.Service.Post(ctx, to, replyTo, card, fallback, key)
}

func (h *lifecycleHost) UpdateCard(ctx context.Context, messageID string, card *botcard.Card) error {
	h.updateCalls.Add(1)
	h.hookMu.RLock()
	fn := h.onUpdateCard
	h.hookMu.RUnlock()
	if fn != nil {
		return fn(ctx)
	}
	return h.Service.UpdateCard(ctx, messageID, card)
}

func (h *lifecycleHost) TasksOverview(ctx context.Context) ([]*botcard.Card, []string) {
	h.hookMu.RLock()
	fn := h.onTasks
	h.hookMu.RUnlock()
	if fn != nil {
		return fn(ctx)
	}
	return h.Service.TasksOverview(ctx)
}

func (h *lifecycleHost) DraftReply(ctx context.Context, id, instruction string, expectedVersion int, strictVersion bool) (assistantwire.WorkbenchItem, string, error) {
	h.hookMu.RLock()
	fn := h.onDraftReply
	h.hookMu.RUnlock()
	if fn != nil {
		return fn(ctx, id)
	}
	return h.Service.DraftReply(ctx, id, instruction, expectedVersion, strictVersion)
}

func (h *lifecycleHost) ReplyInbox(ctx context.Context, id, text, clientID string, expectedVersion int) (bool, error) {
	h.hookMu.RLock()
	fn := h.onReplyInbox
	h.hookMu.RUnlock()
	if fn != nil {
		return fn(ctx, id)
	}
	return h.Service.ReplyInbox(ctx, id, text, clientID, expectedVersion)
}

func mustRecv[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(5 * time.Second):
		var zero T
		t.Fatalf("timed out waiting for %s", what)
		return zero
	}
}

func seedBoard(l *Layer, msgID string) {
	ctx := context.Background()
	l.chat().setBoardRef(ctx, &botBoardRef{MessageID: msgID, At: l.turns.board.clock()})
}

func wbStateSnapshot(l *Layer) (running bool, gen uint64, loops int) {
	wb := &l.turns.wb
	wb.mu.Lock()
	running, gen = wb.loopRunning, wb.loopGen
	wb.mu.Unlock()
	wb.loops.mu.Lock()
	loops = wb.loops.count
	wb.loops.mu.Unlock()
	return running, gen, loops
}

// (a) Cancelling runCtx deterministically exits workbenchLoop (stopping its ticker)
// and installing a fresh runCtx lets workbenchOn start a new loop, even if the prior
// loop is still unwinding its final refresh.
func TestWorkbenchLifecycleLoopStopsOnCancelAndRestarts(t *testing.T) {
	wbFeatures := assistantwire.FeishuFeatures{Main: true, Agents: true, Board: true, Workbench: true}

	t.Run("cancels cleanly and restarts on fresh runCtx", func(t *testing.T) {
		h, l, cancel1 := newLifecycleEnv(t)
		l.turns.wb.loopEvery = 5 * time.Millisecond
		seedBoard(l, "om_board_1")

		refreshed := make(chan struct{}, 16)
		l.turns.board.done = func() {
			select {
			case refreshed <- struct{}{}:
			default:
			}
		}

		l.WorkbenchOn(wbFeatures, true)
		mustRecv(t, refreshed, "initial workbenchLoop tick")

		// A duplicate call while the same runCtx is live must not spawn a second loop.
		l.WorkbenchOn(wbFeatures, true)
		if running, gen, loops := wbStateSnapshot(l); !running || gen != 1 || loops != 1 {
			t.Fatalf("duplicate workbenchOn state = (running=%v gen=%d loops=%d), want (true, 1, 1)", running, gen, loops)
		}

		// Cancelling runCtx1 causes workbenchLoop to stop its ticker and exit; Layer.Wait drains it.
		cancel1()
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer waitCancel()
		if err := l.Wait(waitCtx); err != nil {
			t.Fatalf("Layer.Wait after runCtx1 cancel: %v", err)
		}
		if running, _, loops := wbStateSnapshot(l); running || loops != 0 {
			t.Fatalf("after cancel1 state = (running=%v loops=%d), want (false, 0)", running, loops)
		}

		// Calling workbenchOn while runCtx1 is still cancelled must not launch a loop.
		l.WorkbenchOn(wbFeatures, true)
		if running, _, loops := wbStateSnapshot(l); running || loops != 0 {
			t.Fatalf("workbenchOn after cancel1 state = (running=%v loops=%d), want (false, 0)", running, loops)
		}

		// Installing a fresh live runCtx2 allows workbenchOn to restart the loop.
		runCtx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()
		h.setRunCtx(runCtx2)
		for len(refreshed) > 0 {
			<-refreshed
		}

		l.WorkbenchOn(wbFeatures, true)
		mustRecv(t, refreshed, "restarted workbenchLoop tick")
		if running, gen, loops := wbStateSnapshot(l); !running || gen != 2 || loops != 1 {
			t.Fatalf("restarted state = (running=%v gen=%d loops=%d), want (true, 2, 1)", running, gen, loops)
		}

		cancel2()
		if err := l.Wait(waitCtx); err != nil {
			t.Fatalf("Layer.Wait after runCtx2 cancel: %v", err)
		}
		if running, _, loops := wbStateSnapshot(l); running || loops != 0 {
			t.Fatalf("after cancel2 state = (running=%v loops=%d), want (false, 0)", running, loops)
		}
	})

	t.Run("restart while prior loop is still unwinding keeps new loop alive", func(t *testing.T) {
		h, l, cancel1 := newLifecycleEnv(t)
		l.turns.wb.loopEvery = 5 * time.Millisecond
		seedBoard(l, "om_board_aba")

		oldEntered := make(chan struct{})
		releaseOld := make(chan struct{})
		newTicked := make(chan struct{}, 4)
		var oldOnce sync.Once
		var phase atomic.Int32 // 0 = old loop, 1 = new loop

		h.hookMu.Lock()
		h.onUpdateCard = func(ctx context.Context) error {
			if phase.Load() == 0 {
				oldOnce.Do(func() { close(oldEntered) })
				<-releaseOld
				return ctx.Err()
			}
			select {
			case newTicked <- struct{}{}:
			default:
			}
			return nil
		}
		h.hookMu.Unlock()

		l.WorkbenchOn(wbFeatures, true)
		mustRecv(t, oldEntered, "old loop entering UpdateCard")

		// Cancel runCtx1 and immediately swap to runCtx2 before the old loop exits its defer.
		cancel1()
		runCtx2, cancel2 := context.WithCancel(context.Background())
		defer cancel2()
		h.setRunCtx(runCtx2)
		phase.Store(1)

		l.WorkbenchOn(wbFeatures, true)
		close(releaseOld)

		// The restarted loop must survive the old loop's defer and tick under runCtx2.
		mustRecv(t, newTicked, "new loop ticking after old loop unwound")
		if running, gen, _ := wbStateSnapshot(l); !running || gen != 2 {
			t.Fatalf("state after overlap restart = (running=%v gen=%d), want (true, 2)", running, gen)
		}

		cancel2()
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer waitCancel()
		if err := l.Wait(waitCtx); err != nil {
			t.Fatalf("Layer.Wait after runCtx2 cancel: %v", err)
		}
		if running, _, loops := wbStateSnapshot(l); running || loops != 0 {
			t.Fatalf("final state = (running=%v loops=%d), want (false, 0)", running, loops)
		}
	})
}

// (b) All 6 finite-duration background callbacks (workbench.go x5, companions.go x1) are
// tracked in s.t.workers (blocking Layer.Wait while active, releasing once done even while
// workbenchLoop is live) and derive their context from runCtx so cancellation immediately
// aborts in-flight work and unblocks Layer.Wait.
func TestWorkbenchLifecycleCallbacksTrackedAndCanceled(t *testing.T) {
	type callbackCase struct {
		name               string
		expectNoPostCancel bool
		setup              func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error)
		trigger            func(t *testing.T, l *Layer)
	}

	makeBlocking := func(entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) func(context.Context) error {
		var once sync.Once
		return func(ctx context.Context) error {
			once.Do(func() { close(entered) })
			select {
			case <-ctx.Done():
				select {
				case gotCanceled <- ctx.Err():
				default:
				}
				return ctx.Err()
			case <-release:
				return nil
			}
		}
	}

	cases := []callbackCase{
		{
			name: "workbenchNav refresh",
			setup: func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) {
				seedBoard(l, "om_board_refresh")
				block := makeBlocking(entered, release, gotCanceled)
				h.hookMu.Lock()
				h.onUpdateCard = block
				h.hookMu.Unlock()
			},
			trigger: func(_ *testing.T, l *Layer) {
				var a botcard.CardAction
				a.Action.Value = map[string]any{"a": "nav", "to": "refresh"}
				l.WorkbenchNav(context.Background(), &a)
			},
		},
		{
			name: "workbenchNav ix",
			setup: func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) {
				h.ch().pending = []proto.Interaction{{
					ID:        "ix_1",
					MachineID: "box",
					SessionID: "sess_1",
					Kind:      proto.IxQuestion,
					Questions: []proto.Question{{Question: "Proceed?"}},
				}}
				block := makeBlocking(entered, release, gotCanceled)
				h.hookMu.Lock()
				h.onPost = func(ctx context.Context) (string, error) {
					return "om_ix_posted", block(ctx)
				}
				h.hookMu.Unlock()
			},
			trigger: func(_ *testing.T, l *Layer) {
				var a botcard.CardAction
				a.Action.Value = map[string]any{"a": "nav", "to": "ix", "id": "ix_1"}
				l.WorkbenchNav(context.Background(), &a)
			},
		},
		{
			name: "workbenchNav tasks",
			setup: func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) {
				block := makeBlocking(entered, release, gotCanceled)
				h.hookMu.Lock()
				h.onTasks = func(ctx context.Context) ([]*botcard.Card, []string) {
					_ = block(ctx)
					return nil, nil
				}
				h.hookMu.Unlock()
			},
			trigger: func(_ *testing.T, l *Layer) {
				var a botcard.CardAction
				a.Action.Value = map[string]any{"a": "nav", "to": "tasks"}
				l.WorkbenchNav(context.Background(), &a)
			},
		},
		{
			name:               "workbenchInboxAction draft",
			expectNoPostCancel: true,
			setup: func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) {
				h.wb().inbox = []assistantwire.WorkbenchItem{{ID: "ib_1", Source: "lark", Sender: "Alice", Title: "Chat", Lark: true}}
				block := makeBlocking(entered, release, gotCanceled)
				h.hookMu.Lock()
				h.onDraftReply = func(ctx context.Context, id string) (assistantwire.WorkbenchItem, string, error) {
					err := block(ctx)
					return assistantwire.WorkbenchItem{ID: id}, "draft reply", err
				}
				h.hookMu.Unlock()
			},
			trigger: func(_ *testing.T, l *Layer) {
				var a botcard.CardAction
				a.Context.MessageID = "om_inbox"
				a.Action.Value = map[string]any{"a": "ib", "op": "draft", "id": "ib_1"}
				l.WorkbenchInboxAction(context.Background(), &a)
			},
		},
		{
			name:               "workbenchInboxAction redraft",
			expectNoPostCancel: true,
			setup: func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) {
				h.wb().inbox = []assistantwire.WorkbenchItem{{ID: "ib_1", Source: "lark", Sender: "Alice", Title: "Chat", Lark: true}}
				block := makeBlocking(entered, release, gotCanceled)
				h.hookMu.Lock()
				h.onDraftReply = func(ctx context.Context, id string) (assistantwire.WorkbenchItem, string, error) {
					err := block(ctx)
					return assistantwire.WorkbenchItem{ID: id}, "revised reply", err
				}
				h.hookMu.Unlock()
			},
			trigger: func(_ *testing.T, l *Layer) {
				var a botcard.CardAction
				a.Context.MessageID = "om_draft"
				a.Action.Value = map[string]any{"a": "ib", "op": "redraft", "id": "ib_1"}
				a.Action.FormValue = map[string]any{"text": "old", "instruction": "shorter"}
				l.WorkbenchInboxAction(context.Background(), &a)
			},
		},
		{
			name:               "workbenchInboxAction send",
			expectNoPostCancel: true,
			setup: func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) {
				h.wb().inbox = []assistantwire.WorkbenchItem{{ID: "ib_1", Source: "lark", Sender: "Alice", Title: "Chat", Lark: true}}
				block := makeBlocking(entered, release, gotCanceled)
				h.hookMu.Lock()
				h.onReplyInbox = func(ctx context.Context, _ string) (bool, error) {
					return false, block(ctx)
				}
				h.hookMu.Unlock()
			},
			trigger: func(_ *testing.T, l *Layer) {
				var a botcard.CardAction
				a.Context.MessageID = "om_draft"
				a.Action.Value = map[string]any{"a": "ib", "op": "send", "id": "ib_1"}
				a.Action.FormValue = map[string]any{"text": "sounds good"}
				l.WorkbenchInboxAction(context.Background(), &a)
			},
		},
		{
			name: "postWorkbench HTTP route",
			setup: func(h *lifecycleHost, l *Layer, entered chan<- struct{}, release <-chan struct{}, gotCanceled chan<- error) {
				block := makeBlocking(entered, release, gotCanceled)
				h.hookMu.Lock()
				h.onPost = func(ctx context.Context) (string, error) {
					return "om_wb_posted", block(ctx)
				}
				h.hookMu.Unlock()
			},
			trigger: func(t *testing.T, l *Layer) {
				t.Helper()
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/feishu/workbench", nil)
				l.chat().postWorkbench(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("postWorkbench status = %d, want 200", rec.Code)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name+"/wait blocks until done", func(t *testing.T) {
			h, l, _ := newLifecycleEnv(t)
			entered := make(chan struct{})
			release := make(chan struct{})
			gotCanceled := make(chan error, 1)
			tc.setup(h, l, entered, release, gotCanceled)

			tc.trigger(t, l)
			mustRecv(t, entered, "callback worker start")

			// With the worker active, Wait with an already-cancelled context must report blocked.
			probeCtx, probeCancel := context.WithCancel(context.Background())
			probeCancel()
			if err := l.Wait(probeCtx); !errors.Is(err, context.Canceled) {
				t.Fatalf("Layer.Wait while callback active = %v, want context.Canceled", err)
			}

			waitDone := make(chan error, 1)
			go func() {
				waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer waitCancel()
				waitDone <- l.Wait(waitCtx)
			}()

			// Releasing the callback lets Layer.Wait finish even while runCtx (and workbenchLoop) stays live.
			close(release)
			if err := mustRecv(t, waitDone, "Layer.Wait release after callback completion"); err != nil {
				t.Fatalf("Layer.Wait after callback done = %v, want nil", err)
			}
		})

		t.Run(tc.name+"/runCtx cancel aborts callback and unblocks wait", func(t *testing.T) {
			h, l, cancel := newLifecycleEnv(t)
			entered := make(chan struct{})
			release := make(chan struct{})
			gotCanceled := make(chan error, 1)
			tc.setup(h, l, entered, release, gotCanceled)

			tc.trigger(t, l)
			mustRecv(t, entered, "callback worker start")

			waitDone := make(chan error, 1)
			go func() {
				waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer waitCancel()
				waitDone <- l.Wait(waitCtx)
			}()

			cancel()
			if err := mustRecv(t, gotCanceled, "callback context cancellation"); !errors.Is(err, context.Canceled) {
				t.Fatalf("callback ctx.Err() = %v, want context.Canceled", err)
			}
			if err := mustRecv(t, waitDone, "Layer.Wait after runCtx cancel"); err != nil {
				t.Fatalf("Layer.Wait after runCtx cancel = %v, want nil", err)
			}
			if tc.expectNoPostCancel {
				if posts, updates := h.postCalls.Load(), h.updateCalls.Load(); posts != 0 || updates != 0 {
					t.Fatalf("cancelled callback wrote cards after shutdown: posts=%d updates=%d", posts, updates)
				}
			}
		})
	}
}

// (c) Once runCtx is cancelled, newly arriving workbench callbacks must be skipped without spawning workers.
func TestWorkbenchLifecycleCallbacksSkippedAfterCancel(t *testing.T) {
	h, l, cancel := newLifecycleEnv(t)
	seedBoard(l, "om_board_skip")
	h.wb().inbox = []assistantwire.WorkbenchItem{{ID: "ib_1", Source: "lark", Sender: "Alice", Title: "Chat", Lark: true}}
	h.ch().pending = []proto.Interaction{{
		ID:        "ix_1",
		MachineID: "box",
		SessionID: "sess_1",
		Kind:      proto.IxQuestion,
		Questions: []proto.Question{{Question: "Proceed?"}},
	}}

	var invoked atomic.Int32
	h.hookMu.Lock()
	h.onPost = func(context.Context) (string, error) { invoked.Add(1); return "", nil }
	h.onUpdateCard = func(context.Context) error { invoked.Add(1); return nil }
	h.onTasks = func(context.Context) ([]*botcard.Card, []string) { invoked.Add(1); return nil, nil }
	h.onDraftReply = func(context.Context, string) (assistantwire.WorkbenchItem, string, error) {
		invoked.Add(1)
		return assistantwire.WorkbenchItem{ID: "ib_1"}, "draft", nil
	}
	h.onReplyInbox = func(context.Context, string) (bool, error) { invoked.Add(1); return false, nil }
	h.hookMu.Unlock()

	// Cancel runCtx before any callback arrives.
	cancel()

	// Pre-warm features is unnecessary; request contexts stay live while runCtx is cancelled.
	for _, val := range []map[string]any{
		{"a": "nav", "to": "refresh"},
		{"a": "nav", "to": "ix", "id": "ix_1"},
		{"a": "nav", "to": "tasks"},
	} {
		var a botcard.CardAction
		a.Action.Value = val
		l.WorkbenchNav(context.Background(), &a)
	}
	for _, op := range []string{"draft", "redraft", "send"} {
		var a botcard.CardAction
		a.Context.MessageID = "om_card"
		a.Action.Value = map[string]any{"a": "ib", "op": op, "id": "ib_1"}
		a.Action.FormValue = map[string]any{"text": "hello"}
		l.WorkbenchInboxAction(context.Background(), &a)
	}
	rec := httptest.NewRecorder()
	l.chat().postWorkbench(rec, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/feishu/workbench", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("postWorkbench status = %d, want 200", rec.Code)
	}

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	if err := l.Wait(waitCtx); err != nil {
		t.Fatalf("Layer.Wait = %v, want nil", err)
	}
	if got := invoked.Load(); got != 0 {
		t.Fatalf("cancelled runCtx still started %d background callbacks, want 0", got)
	}
}

// (d) Tests that never call Service.Run receive context.Background() (Done() == nil) from RunCtx().
// workbenchOn must keep the workbench switch active without leaking a standing loop or deadlocking Layer.Wait.
func TestWorkbenchLifecycleWithoutRunDoesNotDeadlockWait(t *testing.T) {
	h, l, _ := newLifecycleEnv(t)
	h.setRunCtx(context.Background())

	wbFeatures := assistantwire.FeishuFeatures{Main: true, Agents: true, Board: true, Workbench: true}
	l.WorkbenchOn(wbFeatures, true)
	if !l.chat().workbenchActive() {
		t.Fatal("workbenchActive = false after workbenchOn with background RunCtx")
	}
	if running, _, loops := wbStateSnapshot(l); running || loops != 0 {
		t.Fatalf("without Run() loop state = (running=%v loops=%d), want (false, 0)", running, loops)
	}

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	if err := l.Wait(waitCtx); err != nil {
		t.Fatalf("Layer.Wait without Run() = %v, want nil", err)
	}

	// Finite callbacks dispatched without Run() still drain cleanly through Layer.Wait.
	entered := make(chan struct{})
	release := make(chan struct{})
	h.hookMu.Lock()
	h.onTasks = func(context.Context) ([]*botcard.Card, []string) {
		close(entered)
		<-release
		return nil, nil
	}
	h.hookMu.Unlock()

	var a botcard.CardAction
	a.Action.Value = map[string]any{"a": "nav", "to": "tasks"}
	l.WorkbenchNav(context.Background(), &a)
	mustRecv(t, entered, "non-Run callback worker start")

	probeCtx, probeCancel := context.WithCancel(context.Background())
	probeCancel()
	if err := l.Wait(probeCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Layer.Wait while non-Run callback active = %v, want context.Canceled", err)
	}

	close(release)
	if err := l.Wait(waitCtx); err != nil {
		t.Fatalf("Layer.Wait after non-Run callback finished = %v, want nil", err)
	}
}

// (e) boardChanged exits early without arming a timer when runCtx is cancelled, and boardRefresh
// exits early when cancelled beforehand or aborts its derived context when cancelled in flight.
func TestWorkbenchLifecycleBoardChangedAndRefreshRespectRunCtx(t *testing.T) {
	t.Run("boardChanged skips when runCtx is cancelled", func(t *testing.T) {
		h, l, cancel := newLifecycleEnv(t)
		seedBoard(l, "om_board_cancel")

		var armed atomic.Int32
		l.SetBoardTimer(h.clock, func(time.Duration, func()) {
			armed.Add(1)
		}, nil)

		cancel()
		l.BoardChanged()
		if got := armed.Load(); got != 0 {
			t.Fatalf("boardChanged armed %d timers after runCtx cancel, want 0", got)
		}
		l.turns.board.mu.Lock()
		isArmed := l.turns.board.armed
		l.turns.board.mu.Unlock()
		if isArmed {
			t.Fatal("standingBoard.armed = true after cancelled boardChanged")
		}
	})

	t.Run("boardRefresh exits early when runCtx is already cancelled", func(t *testing.T) {
		h, l, cancel := newLifecycleEnv(t)
		seedBoard(l, "om_board_refresh_skip")

		done := make(chan struct{})
		l.SetBoardTimer(h.clock, nil, func() { close(done) })
		l.turns.board.mu.Lock()
		l.turns.board.armed = true
		l.turns.board.mu.Unlock()

		cancel()
		l.RefreshBoard()
		mustRecv(t, done, "boardRefresh done callback")

		l.turns.board.mu.Lock()
		isArmed := l.turns.board.armed
		l.turns.board.mu.Unlock()
		if isArmed {
			t.Fatal("standingBoard.armed stayed true after boardRefresh")
		}
		if posts, updates := h.postCalls.Load(), h.updateCalls.Load(); posts != 0 || updates != 0 {
			t.Fatalf("cancelled boardRefresh still wrote board: posts=%d updates=%d", posts, updates)
		}
	})

	t.Run("boardRefresh propagates runCtx cancellation in flight", func(t *testing.T) {
		h, l, cancel := newLifecycleEnv(t)
		seedBoard(l, "om_board_inflight")

		entered := make(chan struct{})
		gotCanceled := make(chan error, 1)
		done := make(chan struct{})
		l.SetBoardTimer(h.clock, nil, func() { close(done) })

		h.hookMu.Lock()
		h.onUpdateCard = func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			gotCanceled <- ctx.Err()
			return ctx.Err()
		}
		h.hookMu.Unlock()

		go l.RefreshBoard()
		mustRecv(t, entered, "boardRefresh entering UpdateCard")
		cancel()

		if err := mustRecv(t, gotCanceled, "boardRefresh context cancellation"); !errors.Is(err, context.Canceled) {
			t.Fatalf("boardRefresh ctx.Err() = %v, want context.Canceled", err)
		}
		mustRecv(t, done, "boardRefresh completion after cancel")
	})
}

// Concurrent goWorker launches and Layer.Wait calls across shutdown must remain race-free
// and never panic on workerGroup reuse.
func TestWorkbenchLifecycleConcurrentWaitAndGoWorkerRace(t *testing.T) {
	_, l, cancel := newLifecycleEnv(t)
	c := l.chat()

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 16 {
				c.goWorker(time.Second, func(ctx context.Context) {
					select {
					case <-ctx.Done():
					default:
					}
				})
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 16 {
				wctx, wcancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = l.Wait(wctx)
				wcancel()
			}
		}()
	}

	wg.Wait()
	cancel()
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer waitCancel()
	if err := l.Wait(waitCtx); err != nil {
		t.Fatalf("final Layer.Wait = %v, want nil", err)
	}
}

// One inbox preview survives multiple redraws as unrelated workbench rows change.
func TestWorkbenchSensitivePreviewRefresh(t *testing.T) {
	h, l, _ := newLifecycleEnv(t)
	const id = "om_pinned"
	seedBoard(l, id)
	l.SetBoardTimer(h.clock, func(time.Duration, func()) {}, nil)
	preview := strings.Repeat("0", 16)
	w := h.wb()
	w.inbox = []assistantwire.WorkbenchItem{{Source: "larkx", Tier: tierAction, Preview: preview}}
	audit := &botcard.APIError{Op: "update card", Code: 230028}
	safe, _ := sensitiveFallbackCard(h.Lang(t.Context()), "")
	var notices, restored int
	f := h.hub.(*fakeHub)
	f.answerApp(AppFeishu, FeishuUpdateCard, func(raw json.RawMessage) (any, error) {
		var p struct {
			ID   string `json:"message_id"`
			Card string `json:"card"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		if p.ID != id {
			t.Errorf("updated a replacement board %q", p.ID)
		}
		switch {
		case strings.Contains(p.Card, preview):
			return nil, audit
		case p.Card == safe.JSON():
			notices++
		case strings.Contains(p.Card, "synthetic-clean"):
			restored++
		default:
			t.Error("unexpected workbench content")
		}
		return nil, nil
	})
	var pushes int
	f.answerApp(AppFeishu, FeishuPost, func(raw json.RawMessage) (any, error) {
		if strings.Contains(string(raw), preview) {
			return nil, audit
		}
		pushes++
		return map[string]any{"message_id": "om_replacement"}, nil
	})
	for i := range 3 {
		w.counts.Online = i
		l.RefreshBoard()
		l.RefreshBoard() // unchanged rows should skip both edits
	}
	w.inbox[0].Preview = "synthetic-clean"
	l.RefreshBoard()
	if pushes != 0 || notices != 3 || restored != 1 || h.updateCalls.Load() != 7 {
		t.Fatalf("new pushes=%d, safe edits=%d, restored=%d, total edits=%d", pushes, notices, restored, h.updateCalls.Load())
	}
}

func TestWorkbenchSensitiveFallbackEditFailure(t *testing.T) {
	h, l, _ := newLifecycleEnv(t)
	seedBoard(l, "om_pinned")
	h.onUpdateCard = func(context.Context) error {
		return &botcard.APIError{Op: "update card", Code: 230028}
	}
	l.RefreshBoard()
	if h.updateCalls.Load() != 2 || h.postCalls.Load() != 0 || l.turns.board.written.id != "" {
		t.Fatal("a refused fallback must neither replace the board nor mark it updated")
	}
}
