package autocompact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/maincompact"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const box = "box"

// deviceCall is one Call the component made, whole.
type deviceCall struct {
	device, method string
	params         any
	deadline       bool // ctx had a deadline
	live           bool // ctx was not done
}

// fakeHost answers the Host from its fields and records every call it gets: calls names each, in order, with its
// arguments (a Logf with its whole line), and devices keeps each Call whole.
type fakeHost struct {
	mu           sync.Mutex
	policy       maincompact.Policy
	roles        map[string]string // machine + "/" + sid
	session      proto.Session
	hasSession   bool
	background   bool
	nonPreempt   bool
	queued       int
	meeting      bool
	questions    []proto.Interaction
	fleet        bool
	interactions []proto.Interaction
	settle       time.Duration
	callErr      error
	items        []proto.Item

	calls   []string
	devices []deviceCall
}

func (h *fakeHost) note(format string, args ...any) {
	h.calls = append(h.calls, fmt.Sprintf(format, args...))
}

func (h *fakeHost) took() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.calls
	h.calls = nil
	return out
}

func (h *fakeHost) Call(ctx context.Context, device, method string, params, out any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("Call %s %s", device, method)
	_, deadline := ctx.Deadline()
	h.devices = append(h.devices, deviceCall{device: device, method: method, params: params, deadline: deadline, live: ctx.Err() == nil})
	if h.callErr != nil {
		return h.callErr
	}
	if out != nil {
		raw, err := json.Marshal(map[string]any{"items": h.items})
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (h *fakeHost) Logf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("Logf %s", fmt.Sprintf(format, args...))
}

func (h *fakeHost) Settings(context.Context) View {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("Settings")
	policy := h.policy
	return NewView(policy, func(machine, sid string) string {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.note("Role %s %s", machine, sid)
		return h.roles[machine+"/"+sid]
	})
}

func (h *fakeHost) ReadSession(_ context.Context, machine, sid string) (proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("ReadSession %s %s", machine, sid)
	return h.session, h.hasSession
}

func (h *fakeHost) BackgroundRunning(sess proto.Session) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("BackgroundRunning %s", sess.SessionID)
	return h.background
}

func (h *fakeHost) HasNonPreemptibleQueuedRelay(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("HasNonPreemptibleQueuedRelay %s", id)
	return h.nonPreempt
}

func (h *fakeHost) QueuedFor(id string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("QueuedFor %s", id)
	return h.queued
}

func (h *fakeHost) MeetingTurnNow(machine, session string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("MeetingTurnNow %s %s", machine, session)
	return h.meeting
}

func (h *fakeHost) PendingQuestions() []proto.Interaction {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("PendingQuestions")
	return h.questions
}

func (h *fakeHost) FleetOn() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("FleetOn")
	return h.fleet
}

func (h *fakeHost) PendingInteractions() []proto.Interaction {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("PendingInteractions")
	return h.interactions
}

func (h *fakeHost) SettleDelay(context.Context) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("SettleDelay")
	return h.settle
}

func (h *fakeHost) SchedulePendingSupervision() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.note("SchedulePendingSupervision")
}

// scheduled is one function the book was asked to run later, with its delay.
type scheduled struct {
	delay time.Duration
	fn    func()
}

type fixture struct {
	h       *fakeHost
	book    *maincompact.Book
	c       *Component
	now     time.Time
	pending []scheduled
}

// newFixture is a component over a fake Host that tracks box/main (main) and box/lead (leader), with a book on a
// still clock whose delayed functions wait in pending until a test runs them.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{
		h: &fakeHost{
			policy: maincompact.NewPolicy(true, false, 60_000, 400_000),
			roles:  map[string]string{box + "/main": "main", box + "/lead": "leader"},
			settle: 30 * time.Second,
		},
		book: &maincompact.Book{},
		now:  time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC),
	}
	f.book.SetNow(func() time.Time { return f.now })
	f.book.SetAfterFunc(func(d time.Duration, fn func()) *time.Timer {
		f.pending = append(f.pending, scheduled{delay: d, fn: fn})
		return nil
	})
	f.c = New(f.h, f.book)
	return f
}

// overThreshold is an idle assistant row of sid over the 60,000-token override.
func overThreshold(sid string) proto.Session {
	return proto.Session{
		SessionID: sid, Assistant: true, Status: proto.StatusDone, Rev: 20,
		ContextTokens: 70_000, ContextWindow: 1_048_576,
	}
}

func (f *fixture) setSession(sess proto.Session) {
	f.h.mu.Lock()
	f.h.session, f.h.hasSession = sess, true
	f.h.mu.Unlock()
}

func wantCalls(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: Host calls\n got %q\nwant %q", what, got, want)
	}
}

func compactCall(sid string) deviceCall {
	return deviceCall{
		device: box, method: assistantwire.DeviceAssistantCompact,
		params:   map[string]any{"session_id": sid, "compact_origin": "auto"},
		deadline: true, live: true,
	}
}

// idleChecks are the Host calls of one idle check of sid on box that finds it idle, with no fleet and queued relays
// counted (turn-end compaction off).
func idleChecks(sid string) []string {
	return []string{"BackgroundRunning " + sid, "QueuedFor " + sid, "MeetingTurnNow box " + sid, "PendingQuestions", "FleetOn"}
}

// started is the log line of a compaction of sid (role tag) started on an overThreshold row.
func started(tag, sid string) string {
	return fmt.Sprintf("Logf assistant %s %s: automatic idle compaction started (context 70000/1048576 tokens (threshold 60000))", tag, sid)
}

// compacted are the Host calls of a settled turn of sid (role tag) on box that compacts its overThreshold row, with
// turn-end compaction off.
func compacted(sid, tag string) []string {
	calls := append([]string{"Settings", "Role box " + sid, "ReadSession box " + sid}, idleChecks(sid)...)
	return append(calls, "Call box "+assistantwire.DeviceAssistantCompact, started(tag, sid))
}

func TestNoteInputAndTurnEndedFollowTheRole(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)

	f.c.NoteInput("", "main")
	f.c.NoteInput(box, "")
	wantCalls(t, "input without a machine or a session", f.h.took(), nil)

	f.c.NoteInput(box, "side")
	wantCalls(t, "input to a side conversation", f.h.took(), []string{"Settings", "Role box side"})
	if _, in, _ := f.book.Activity(maincompact.NewRef(box, "side")); !in.IsZero() {
		t.Fatalf("a side conversation's input was noted at %v", in)
	}

	f.c.NoteInput(box, "main")
	wantCalls(t, "input to the main conversation", f.h.took(), []string{"Settings", "Role box main"})
	if _, in, _ := f.book.Activity(maincompact.NewRef(box, "main")); !in.Equal(f.now) {
		t.Fatalf("the main conversation's input was noted at %v, want %v", in, f.now)
	}

	f.c.NoteTurnEnded(ctx, box, "side")
	wantCalls(t, "a side conversation's turn end", f.h.took(), []string{"Settings", "Role box side"})
	if _, _, end := f.book.Activity(maincompact.NewRef(box, "side")); !end.IsZero() {
		t.Fatalf("a side conversation's turn end was noted at %v", end)
	}

	f.c.NoteTurnEnded(ctx, box, "lead")
	wantCalls(t, "a lead's turn end", f.h.took(), []string{"Settings", "Role box lead"})
	if _, _, end := f.book.Activity(maincompact.NewRef(box, "lead")); !end.Equal(f.now) {
		t.Fatalf("a lead's turn end was noted at %v, want %v", end, f.now)
	}
}

type ctxKey struct{}

func TestScheduleWaitsTheSettleDelayCappedAtTurnEnd(t *testing.T) {
	for _, tc := range []struct {
		name    string
		turnEnd bool
		settle  time.Duration
		want    time.Duration
	}{
		{"turn-end compaction off", false, 30 * time.Second, 30 * time.Second},
		{"turn-end compaction on", true, 30 * time.Second, maincompact.DefaultTurnEndDelay},
		{"turn-end compaction on, a shorter settle", true, 2 * time.Second, 2 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.h.policy = maincompact.NewPolicy(true, tc.turnEnd, 0, 400_000)
			f.h.settle = tc.settle
			ctx := context.WithValue(context.Background(), ctxKey{}, "mine")
			var got []string
			f.c.Schedule(ctx, func(ctx context.Context, machine, sid string) {
				got = append(got, fmt.Sprintf("%v %s %s", ctx.Value(ctxKey{}), machine, sid))
			}, box, "main")
			wantCalls(t, "schedule", f.h.took(), []string{"SettleDelay", "Settings"})
			if len(f.pending) != 1 || f.pending[0].delay != tc.want {
				t.Fatalf("scheduled %+v, want one run after %v", f.pending, tc.want)
			}
			if len(got) != 0 {
				t.Fatalf("settled ran before its time: %q", got)
			}
			f.pending[0].fn()
			if want := []string{"mine box main"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("settled ran with %q, want %q", got, want)
			}
			wantCalls(t, "the settled run", f.h.took(), nil)
		})
	}
}

func TestTurnSettledCompactsAnOverThresholdIdleConversation(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		sid, tag string
	}{{"main", "main"}, {"lead", "leader"}} {
		t.Run(tc.tag, func(t *testing.T) {
			f := newFixture(t)
			f.setSession(overThreshold(tc.sid))
			f.c.TurnSettled(ctx, box, tc.sid)
			wantCalls(t, "a settled turn", f.h.took(), compacted(tc.sid, tc.tag))
			if want := []deviceCall{compactCall(tc.sid)}; !reflect.DeepEqual(f.h.devices, want) {
				t.Fatalf("device calls %+v, want %+v", f.h.devices, want)
			}
			if !f.book.InFlight(maincompact.NewRef(box, tc.sid)) {
				t.Fatal("the compaction is not tracked in flight")
			}
		})
	}

	t.Run("a side conversation", func(t *testing.T) {
		f := newFixture(t)
		f.setSession(overThreshold("side"))
		f.c.TurnSettled(ctx, box, "side")
		wantCalls(t, "a side conversation's settled turn", f.h.took(), []string{"Settings", "Role box side"})
	})

	t.Run("compaction off", func(t *testing.T) {
		f := newFixture(t)
		f.h.policy = maincompact.NewPolicy(false, false, 60_000, 400_000)
		f.setSession(overThreshold("main"))
		f.c.TurnSettled(ctx, box, "main")
		wantCalls(t, "a settled turn with compaction off", f.h.took(), []string{"Settings", "Role box main"})
		if len(f.h.devices) != 0 {
			t.Fatalf("device calls %+v with compaction off", f.h.devices)
		}
	})

	t.Run("a failed call", func(t *testing.T) {
		f := newFixture(t)
		f.h.callErr = errors.New("node gone")
		f.setSession(overThreshold("main"))
		f.c.TurnSettled(ctx, box, "main")
		wantCalls(t, "a failed call", f.h.took(), append(append([]string{"Settings", "Role box main", "ReadSession box main"},
			idleChecks("main")...), "Call box "+assistantwire.DeviceAssistantCompact, "Logf assistant main main: automatic idle compaction skipped: node gone"))
		if want := []deviceCall{compactCall("main")}; !reflect.DeepEqual(f.h.devices, want) {
			t.Fatalf("device calls %+v, want %+v", f.h.devices, want)
		}
		if f.book.InFlight(maincompact.NewRef(box, "main")) {
			t.Fatal("a failed compaction is tracked in flight")
		}
	})
}

func TestSessionIdleHoldsBackABusyConversation(t *testing.T) {
	queuedPolicy := maincompact.NewPolicy(true, false, 0, 400_000)
	turnEndPolicy := maincompact.NewPolicy(true, true, 0, 400_000)
	idle := overThreshold("main")
	working := idle
	working.Status = proto.StatusWorking
	for _, tc := range []struct {
		name         string
		sess         proto.Session
		policy       maincompact.Policy
		ignoreQueued bool
		set          func(h *fakeHost)
		want         bool
		calls        []string
	}{
		{"idle", idle, queuedPolicy, false, nil, true, idleChecks("main")},
		{"a working row", working, queuedPolicy, false, nil, false, []string{"BackgroundRunning main"}},
		{"background work running", idle, queuedPolicy, false, func(h *fakeHost) { h.background = true }, false,
			[]string{"BackgroundRunning main"}},
		{"a queued relay", idle, queuedPolicy, false, func(h *fakeHost) { h.queued = 1 }, false,
			[]string{"BackgroundRunning main", "QueuedFor main"}},
		{"turn end: a queued relay that may wait", idle, turnEndPolicy, false, func(h *fakeHost) { h.queued = 3 }, true,
			[]string{"BackgroundRunning main", "HasNonPreemptibleQueuedRelay main", "MeetingTurnNow box main", "PendingQuestions", "FleetOn"}},
		{"turn end: a queued relay that may not wait", idle, turnEndPolicy, false, func(h *fakeHost) { h.nonPreempt = true }, false,
			[]string{"BackgroundRunning main", "HasNonPreemptibleQueuedRelay main"}},
		{"relays ignored", idle, turnEndPolicy, true, func(h *fakeHost) { h.queued, h.nonPreempt = 3, true }, true,
			[]string{"BackgroundRunning main", "MeetingTurnNow box main", "PendingQuestions", "FleetOn"}},
		{"a meeting turn", idle, queuedPolicy, false, func(h *fakeHost) { h.meeting = true }, false,
			[]string{"BackgroundRunning main", "QueuedFor main", "MeetingTurnNow box main"}},
		{"a pending question", idle, queuedPolicy, false,
			func(h *fakeHost) { h.questions = []proto.Interaction{{SessionID: "main", MachineID: box}} }, false,
			[]string{"BackgroundRunning main", "QueuedFor main", "MeetingTurnNow box main", "PendingQuestions"}},
		{"a pending fleet interaction", idle, queuedPolicy, false, func(h *fakeHost) {
			h.fleet, h.interactions = true, []proto.Interaction{{SessionID: "main", MachineID: box}}
		}, false, append(idleChecks("main"), "PendingInteractions")},
		{"fleet interactions without the fleet", idle, queuedPolicy, false,
			func(h *fakeHost) { h.interactions = []proto.Interaction{{SessionID: "main", MachineID: box}} }, true, idleChecks("main")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if tc.set != nil {
				tc.set(f.h)
			}
			if got := f.c.mainAutoCompactSessionIdle(box, tc.sess, tc.policy, tc.ignoreQueued); got != tc.want {
				t.Fatalf("idle = %v, want %v", got, tc.want)
			}
			wantCalls(t, tc.name, f.h.took(), tc.calls)
		})
	}
}

func TestHasPendingInteractionMatchesTheSessionOrWhatFoldsUnderIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		ix   proto.Interaction
		want bool
	}{
		{"the session, any machine", proto.Interaction{SessionID: "main"}, true},
		{"the session on box", proto.Interaction{SessionID: "main", MachineID: box}, true},
		{"the session on another machine", proto.Interaction{SessionID: "main", MachineID: "mac"}, false},
		{"another session", proto.Interaction{SessionID: "side", MachineID: box}, false},
		{"folded under it, any machine", proto.Interaction{SessionID: "agent", FoldedUnder: "main"}, true},
		{"folded under it on box", proto.Interaction{SessionID: "agent", MachineID: "mac", FoldedUnder: "main", FoldedUnderMachineID: box}, true},
		{"folded under it on another machine", proto.Interaction{SessionID: "agent", MachineID: box, FoldedUnder: "main", FoldedUnderMachineID: "mac"}, false},
		{"folded under it, from box", proto.Interaction{SessionID: "agent", MachineID: box, FoldedUnder: "main"}, true},
		{"folded under it, from another machine", proto.Interaction{SessionID: "agent", MachineID: "mac", FoldedUnder: "main"}, false},
		{"folded under another session", proto.Interaction{SessionID: "agent", FoldedUnder: "side"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.h.questions = []proto.Interaction{tc.ix}
			if got := f.c.HasPendingInteraction(box, "main"); got != tc.want {
				t.Fatalf("as a question: %v, want %v", got, tc.want)
			}
			want := []string{"PendingQuestions"}
			if !tc.want {
				want = append(want, "FleetOn")
			}
			wantCalls(t, "as a question", f.h.took(), want)

			f.h.questions, f.h.fleet, f.h.interactions = nil, true, []proto.Interaction{tc.ix}
			if got := f.c.HasPendingInteraction(box, "main"); got != tc.want {
				t.Fatalf("as a fleet interaction: %v, want %v", got, tc.want)
			}
			wantCalls(t, "as a fleet interaction", f.h.took(), []string{"PendingQuestions", "FleetOn", "PendingInteractions"})
			f.h.fleet = false
			if f.c.HasPendingInteraction(box, "main") {
				t.Fatal("a fleet interaction counted without the fleet")
			}
			wantCalls(t, "a fleet interaction without the fleet", f.h.took(), []string{"PendingQuestions", "FleetOn"})
		})
	}
}

func TestBeforeRelayWaitsOnlyWithTurnEndCompactionOn(t *testing.T) {
	ctx := context.Background()
	t.Run("turn-end compaction off", func(t *testing.T) {
		f := newFixture(t)
		f.setSession(overThreshold("main"))
		if wait, hold, tracked := f.c.BeforeRelay(ctx, box, "main"); wait != 0 || hold || tracked {
			t.Fatalf("BeforeRelay = %v %v %v, want 0 false false", wait, hold, tracked)
		}
		wantCalls(t, "turn-end compaction off", f.h.took(), []string{"Settings"})
	})
	t.Run("compaction off", func(t *testing.T) {
		f := newFixture(t)
		f.h.policy = maincompact.NewPolicy(false, true, 60_000, 400_000)
		f.setSession(overThreshold("main"))
		if wait, hold, tracked := f.c.BeforeRelay(ctx, box, "main"); wait != 0 || hold || tracked {
			t.Fatalf("BeforeRelay = %v %v %v, want 0 false false", wait, hold, tracked)
		}
		wantCalls(t, "compaction off", f.h.took(), []string{"Settings"})
	})
	t.Run("a side conversation", func(t *testing.T) {
		f := newFixture(t)
		f.h.policy = maincompact.NewPolicy(true, true, 60_000, 400_000)
		f.setSession(overThreshold("side"))
		if wait, hold, tracked := f.c.BeforeRelay(ctx, box, "side"); wait != 0 || hold || tracked {
			t.Fatalf("BeforeRelay = %v %v %v, want 0 false false", wait, hold, tracked)
		}
		wantCalls(t, "a side conversation", f.h.took(), []string{"Settings", "Role box side"})
	})
	t.Run("a busy conversation", func(t *testing.T) {
		f := newFixture(t)
		f.h.policy = maincompact.NewPolicy(true, true, 60_000, 400_000)
		f.h.meeting = true
		f.setSession(overThreshold("main"))
		if wait, hold, tracked := f.c.BeforeRelay(ctx, box, "main"); wait != 0 || hold || tracked {
			t.Fatalf("BeforeRelay = %v %v %v, want 0 false false", wait, hold, tracked)
		}
		wantCalls(t, "a busy conversation", f.h.took(), []string{
			"Settings", "Role box main", "Settings", "Role box main", "ReadSession box main",
			"BackgroundRunning main", "MeetingTurnNow box main",
		})
		if len(f.h.devices) != 0 {
			t.Fatalf("device calls %+v for a busy conversation", f.h.devices)
		}
	})
	t.Run("holds while it compacts", func(t *testing.T) {
		f := newFixture(t)
		f.h.policy = maincompact.NewPolicy(true, true, 60_000, 400_000)
		f.h.queued, f.h.nonPreempt = 2, true // the relays in the queue do not hold back the compaction before one
		f.book.SetRelayWait(7 * time.Second)
		f.setSession(overThreshold("main"))
		if wait, hold, tracked := f.c.BeforeRelay(ctx, box, "main"); wait != 7*time.Second || !hold || !tracked {
			t.Fatalf("BeforeRelay = %v %v %v, want 7s true true", wait, hold, tracked)
		}
		wantCalls(t, "a compaction before a relay", f.h.took(), []string{
			"Settings", "Role box main", "Settings", "Role box main", "ReadSession box main",
			"BackgroundRunning main", "MeetingTurnNow box main", "PendingQuestions", "FleetOn",
			"Call box " + assistantwire.DeviceAssistantCompact, started("main", "main"),
		})
		if want := []deviceCall{compactCall("main")}; !reflect.DeepEqual(f.h.devices, want) {
			t.Fatalf("device calls %+v, want %+v", f.h.devices, want)
		}
	})
}

func TestObserveSessionsSchedulesSupervisionAndTheDelayedCheck(t *testing.T) {
	t.Run("a finished compaction", func(t *testing.T) {
		f := newFixture(t)
		row := overThreshold("main")
		f.setSession(row)
		f.c.TurnSettled(context.Background(), box, "main")
		wantCalls(t, "the compaction", f.h.took(), compacted("main", "main"))
		if want := []deviceCall{compactCall("main")}; !reflect.DeepEqual(f.h.devices, want) {
			t.Fatalf("device calls %+v, want %+v", f.h.devices, want)
		}
		done := row
		done.Rev, done.ContextTokens = 21, 12_000
		done.Compaction = &proto.Compaction{State: proto.CompactionDone, StartedAt: f.now}
		f.c.ObserveSessions(context.Background(), box, []string{"main"}, []proto.Session{done})
		wantCalls(t, "a finished compaction", f.h.took(), []string{"SchedulePendingSupervision"})
		if len(f.pending) != 0 {
			t.Fatalf("scheduled %+v after a finished compaction", f.pending)
		}
	})

	t.Run("a row that grew after a turn end", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		f.c.NoteTurnEnded(ctx, box, "main")
		wantCalls(t, "the turn end", f.h.took(), []string{"Settings", "Role box main"})
		row := overThreshold("main")
		f.c.ObserveSessions(ctx, box, []string{"side", "main"}, []proto.Session{row})
		wantCalls(t, "a row that grew", f.h.took(), []string{"SettleDelay", "Settings"})
		if len(f.pending) != 1 || f.pending[0].delay != 30*time.Second {
			t.Fatalf("scheduled %+v, want one check after 30s", f.pending)
		}
		f.c.ObserveSessions(ctx, box, []string{"main"}, []proto.Session{row})
		if len(f.pending) != 1 {
			t.Fatalf("scheduled %d checks for one turn end", len(f.pending))
		}

		cancel() // the delayed check outlives the session list's context
		f.setSession(row)
		f.pending[0].fn()
		wantCalls(t, "the delayed check", f.h.took(), compacted("main", "main"))
		if want := []deviceCall{compactCall("main")}; !reflect.DeepEqual(f.h.devices, want) {
			t.Fatalf("device calls %+v, want %+v", f.h.devices, want)
		}
	})

	t.Run("a delayed check that finds nothing to do lets the next one be scheduled", func(t *testing.T) {
		f := newFixture(t)
		ctx := context.Background()
		f.c.NoteTurnEnded(ctx, box, "main")
		wantCalls(t, "the turn end", f.h.took(), []string{"Settings", "Role box main"})
		under := overThreshold("main")
		under.ContextTokens = 20_000
		f.c.ObserveSessions(ctx, box, []string{"main"}, []proto.Session{under})
		wantCalls(t, "a row under the threshold", f.h.took(), []string{"SettleDelay", "Settings"})
		if len(f.pending) != 1 {
			t.Fatalf("scheduled %d checks, want 1", len(f.pending))
		}
		f.setSession(under)
		f.pending[0].fn()
		wantCalls(t, "the delayed check", f.h.took(), append(append([]string{"Settings", "Role box main", "ReadSession box main"},
			idleChecks("main")...),
			"Logf assistant main main: automatic idle compaction skipped (context 20000/1048576 tokens below threshold 60000; incremental output 0 tokens; output fallback suppressed)"))
		if len(f.h.devices) != 0 {
			t.Fatalf("device calls %+v under the threshold", f.h.devices)
		}
		grew := under
		grew.Rev, grew.ContextTokens = 21, 21_000
		f.c.ObserveSessions(ctx, box, []string{"main"}, []proto.Session{grew})
		wantCalls(t, "a row that grew after the check", f.h.took(), []string{"SettleDelay", "Settings"})
		if len(f.pending) != 2 {
			t.Fatalf("scheduled %d checks after the first ran, want 2", len(f.pending))
		}
	})

	t.Run("a conversation the list lacks", func(t *testing.T) {
		f := newFixture(t)
		f.c.NoteTurnEnded(context.Background(), box, "main")
		wantCalls(t, "the turn end", f.h.took(), []string{"Settings", "Role box main"})
		f.c.ObserveSessions(context.Background(), box, []string{"main"}, []proto.Session{overThreshold("side")})
		wantCalls(t, "a list without the conversation", f.h.took(), nil)
		if len(f.pending) != 0 {
			t.Fatalf("scheduled %+v", f.pending)
		}
	})
}

func TestTheBookAsksTheNodeAndTheHost(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	ref := maincompact.NewRef(box, "main")
	h := bookHost{c: f.c}
	f.h.items = []proto.Item{{Seq: 4, Role: "user", Kind: proto.KindText, Text: "hello"}}

	items, err := h.ProbeItems(ctx, ref, 200)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(items, f.h.items) {
		t.Fatalf("items %+v, want %+v", items, f.h.items)
	}
	if err := h.Compact(ctx, ref); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, "a probe and a compaction", f.h.took(), []string{
		"Call box " + assistantwire.DeviceSessionItems, "Call box " + assistantwire.DeviceAssistantCompact,
	})
	probe := deviceCall{device: box, method: assistantwire.DeviceSessionItems, params: map[string]any{"session_id": "main", "limit": 200, "lazy_images": true}, deadline: true, live: true}
	want := []deviceCall{
		probe,
		{device: box, method: assistantwire.DeviceAssistantCompact, params: map[string]any{"session_id": "main", "compact_origin": "auto"}, live: true},
	}
	if !reflect.DeepEqual(f.h.devices, want) {
		t.Fatalf("device calls\n got %+v\nwant %+v", f.h.devices, want)
	}

	f.h.callErr = errors.New("node gone")
	if items, err := h.ProbeItems(ctx, ref, 200); err == nil || items != nil {
		t.Fatalf("a failed probe gave %+v, %v", items, err)
	}
	wantCalls(t, "a failed probe", f.h.took(), []string{"Call box " + assistantwire.DeviceSessionItems})
	want = append(want, probe)
	if !reflect.DeepEqual(f.h.devices, want) {
		t.Fatalf("device calls\n got %+v\nwant %+v", f.h.devices, want)
	}

	f.setSession(overThreshold("main"))
	if sess, ok := h.ReadSession(ctx, ref); !ok || sess.SessionID != "main" {
		t.Fatalf("ReadSession = %+v, %v", sess, ok)
	}
	wantCalls(t, "a session read", f.h.took(), []string{"ReadSession box main"})
	h.Logf("note %d", 1)
	wantCalls(t, "a log line", f.h.took(), []string{"Logf note 1"})
}
