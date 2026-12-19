//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/idleness"
	"github.com/nwverse/persona/server/internal/proto"
)

// The manager is idle unless its own work is going on: one of its conversations on a turn (or their machine not
// answering), a request of the hub's being answered, a hub event not handled, a scheduled task's message or a
// channel's answer going out. Another agent's turn on a computer is not its own work.
func TestManagerIdle(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	b := &BusHub{}
	ext := &fakeServing{}
	ctx := context.Background()
	sessions := func(list ...proto.Session) {
		f.mu.Lock()
		f.sessions = map[string][]proto.Session{"server": list}
		f.mu.Unlock()
	}
	busy := func(want string) {
		t.Helper()
		r := managerIdle(ctx, b, s, ext)
		if want == "" && !r.Idle() {
			t.Fatalf("not idle: %s", r.Reason())
		}
		if want != "" && (r.Idle() || !strings.Contains(r.Reason(), want)) {
			t.Fatalf("idle %v (%q), want busy with %q", r.Idle(), r.Reason(), want)
		}
	}
	sessions(proto.Session{SessionID: "a1", Assistant: true}, proto.Session{SessionID: "x1", Status: proto.StatusWorking})
	busy("")

	sessions(proto.Session{SessionID: "a1", Assistant: true, Status: proto.StatusWorking})
	busy("a1 is on a turn")
	sessions(proto.Session{SessionID: "a1", Assistant: true, Starting: true})
	busy("a1 is on a turn")
	sessions(proto.Session{SessionID: "a1", Assistant: true, Compaction: &proto.Compaction{State: proto.CompactionRunning}})
	busy("a1 is compacting")
	sessions(proto.Session{SessionID: "a1", Assistant: true})

	f.mu.Lock()
	f.sessionsFail["server"] = 1
	f.mu.Unlock()
	busy("does not answer")
	busy("")

	b.answering.Add(1)
	busy("request(s) of the hub's")
	b.answering.Add(-1)
	s.nodeAnswering.Add(1)
	busy("request(s) of the computers'")
	s.nodeAnswering.Add(-1)
	ext.n.Store(1)
	busy("stream(s) of the extensions'")
	ext.n.Store(0)
	b.pending.Add(2)
	busy("2 event(s)")
	b.pending.Add(-2)

	s.schedule().SchedState().Mu.Lock()
	s.schedule().SchedState().Sending = map[string]bool{"t1": true}
	s.schedule().SchedState().Mu.Unlock()
	busy("scheduled task")
	s.schedule().SchedState().Mu.Lock()
	delete(s.schedule().SchedState().Sending, "t1")
	s.schedule().SchedState().Mu.Unlock()

	s.chans.mu.Lock()
	s.chans.answering = map[string]bool{"r1": true}
	s.chans.mu.Unlock()
	busy("channel's answer")
	s.chans.mu.Lock()
	delete(s.chans.answering, "r1")
	s.chans.mu.Unlock()
	s.work.mu.Lock()
	s.work.init()
	s.work.triaging[[2]string{"server", "x1"}] = true
	s.work.mu.Unlock()
	busy("finished turn is being looked at")
	s.work.mu.Lock()
	delete(s.work.triaging, [2]string{"server", "x1"})
	s.work.mu.Unlock()
	busy("")
	if managerIdle(ctx, b, s, nil); !waitsOnPerson("interaction.create") || !waitsOnPerson("computer.elicit") || waitsOnPerson("mcp.call") {
		t.Fatal("waitsOnPerson")
	}

	// No machine for its conversations: none of them can be on a turn.
	if r := newTestService(t, newFakeHub()).idle(ctx); !r.Idle() {
		t.Fatalf("no machine: %s", r.Reason())
	}
}

// Every blocker that holds the manager is listed with its code and count, not only the first one.
func TestManagerIdleListsEveryBlocker(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	b := &BusHub{}
	ext := &fakeServing{}
	ctx := context.Background()
	f.mu.Lock()
	f.sessions = map[string][]proto.Session{"server": {
		{SessionID: "a1", Title: "Trip", Assistant: true, Status: proto.StatusWorking},
		{SessionID: "a2", Assistant: true, Status: proto.StatusWorking},
		{SessionID: "a3", Assistant: true, Compaction: &proto.Compaction{State: proto.CompactionRunning}},
	}}
	f.mu.Unlock()
	b.answering.Add(1)
	b.pending.Add(2)
	s.nodeAnswering.Add(3)
	ext.n.Store(4)
	s.taskStarting.Add(1)
	s.chans.mu.Lock()
	s.chans.answering = map[string]bool{"r1": true}
	s.chans.mu.Unlock()

	r := managerIdle(ctx, b, s, ext)
	want := []struct {
		code  idleness.Code
		count int
	}{
		{idleness.HubRequest, 1},
		{idleness.NodeRequest, 3},
		{idleness.HubEventBacklog, 2},
		{idleness.ExtensionRequest, 4},
		{idleness.TaskStarting, 1},
		{idleness.ChannelAnswer, 1},
		{idleness.ConversationTurn, 2},
		{idleness.ConversationCompaction, 1},
	}
	if len(r.Blockers()) != len(want) {
		t.Fatalf("blockers = %+v, want %d of them", r.Blockers(), len(want))
	}
	for i, w := range want {
		if got := r.Blockers()[i]; got.Code() != w.code || got.Count() != w.count {
			t.Fatalf("blocker %d = %s x%d, want %s x%d", i, got.Code(), got.Count(), w.code, w.count)
		}
	}
	// The first blocker keeps the single-reason sentence callers had before.
	if r.Reason() != "answering 1 request(s) of the hub's (an app's call, an extension's)" {
		t.Fatalf("reason = %q", r.Reason())
	}
	turn := r.Blockers()[6]
	if len(turn.Refs()) != 2 || turn.Refs()[0].Kind() != "conversation" || turn.Refs()[0].ID() != "a1" || turn.Refs()[0].Title() != "Trip" {
		t.Fatalf("turn refs = %+v", turn.Refs())
	}
}

// A machine that does not answer is a blocker of its own, and the other blockers are still listed after it.
func TestManagerIdleReportsUnreachableMachineAndKeepsChecking(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	f.mu.Lock()
	f.sessionsFail["server"] = 1
	f.mu.Unlock()
	s.taskStarting.Add(1)
	r := managerIdle(context.Background(), &BusHub{}, s, nil)
	if len(r.Blockers()) != 2 || r.Blockers()[0].Code() != idleness.TaskStarting || r.Blockers()[1].Code() != idleness.MachineUnreachable {
		t.Fatalf("blockers = %+v", r.Blockers())
	}
}

type fakeServing struct{ n atomic.Int64 }

func (f *fakeServing) Serving() int64      { return f.n.Load() }
func (f *fakeServing) BusySessions() int64 { return 0 } // idleness.Extensions' tests cover host.busy

// An explicit compaction is reported under both codes when the conversation is also on a turn: a node sends
// StatusWorking and CompactionRunning together, so the two checks must not exclude each other.

// Known limit, not a fix: the hub-request counter is sampled before the settings and the conversation list are read.
// A request that starts while the list is being read is not in the report, so the report can be empty and the
// update may go ahead. This test pins that window so a change to it shows up here.
func TestManagerIdleKnownWindowRequestStartedDuringListRead(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	b := &BusHub{}
	f.mu.Lock()
	f.onList = func(*fakeHub, string) { b.answering.Add(1) }
	f.mu.Unlock()
	r := managerIdle(context.Background(), b, s, nil)
	if !r.Idle() {
		t.Fatalf("the window closed: a request started during the list read is now reported: %+v", r.Blockers())
	}
	if b.answering.Load() != 1 {
		t.Fatal("the request did start")
	}
}
