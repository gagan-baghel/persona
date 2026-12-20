package hooks

import (
	"fmt"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/hooks/hookwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

// The hooks' turn counters decide whether a Claude that runs Persona's hooks is working (hookturn.go): prompts
// outnumbering Stops is an open turn, a Stop with nothing after it is a finished one, and Esc (no Stop) is told from
// the transcript and the title. Every row is one moment of one session.
func TestJudgeHookTurn(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	open := hookTurn{prompts: 2, completed: 1, stopped: true, promptAt: ago(20 * time.Second), stopAt: ago(10 * time.Minute)}
	done := hookTurn{prompts: 2, completed: 2, stopped: true, promptAt: ago(time.Minute), stopAt: ago(30 * time.Second)}
	longAgo := hookTurn{prompts: 2, completed: 1, stopped: true, promptAt: ago(8 * time.Minute), stopAt: ago(20 * time.Minute)} // open since 8 minutes
	longDone := hookTurn{prompts: 2, completed: 2, stopped: true, promptAt: ago(30 * time.Minute), stopAt: ago(10 * time.Minute)}

	for _, tc := range []struct {
		name string
		s    hookSignals
		want int
	}{
		{"nothing counted: the heuristics decide", hookSignals{turn: hookTurn{}}, hookSilent},
		{"only a pid known", hookSignals{turn: hookTurn{pid: 4}, spinner: true}, hookSilent},

		{"a prompt no Stop answered, herdr on done", hookSignals{turn: open, hasFile: true, fileMod: ago(2 * time.Second), turnOpen: true}, Working},
		{"the prompt is not in the transcript yet", hookSignals{turn: open, hasFile: true, fileMod: ago(time.Hour), turnClosed: true}, Working},
		{"no transcript at all, just prompted", hookSignals{turn: hookTurn{prompts: 1, promptAt: ago(time.Second)}}, Working},
		{"a long silent tool call: the spinner", hookSignals{turn: open, spinner: true, hasFile: true, fileMod: ago(10 * time.Minute), turnOpen: true}, Working},
		{"interrupted: the transcript closed after the prompt", hookSignals{turn: open, hasFile: true, fileMod: ago(3 * time.Second), turnClosed: true, waiting: true}, Resting},
		{"interrupted: even with a stale spinner title", hookSignals{turn: open, spinner: true, hasFile: true, fileMod: ago(3 * time.Second), turnClosed: true}, Resting},
		{"Esc, title says waiting, quiet long enough", hookSignals{turn: open, waiting: true, hasFile: true, fileMod: ago(30 * time.Second), turnOpen: true}, Resting},
		{"title says waiting, written to a moment ago", hookSignals{turn: open, waiting: true, hasFile: true, fileMod: ago(2 * time.Second), turnOpen: true}, Working},
		{"quiet but no title to tell: not yet", hookSignals{turn: open, hasFile: true, fileMod: ago(60 * time.Second), turnOpen: true}, Working},
		{"quiet for minutes, no spinner, no title", hookSignals{turn: longAgo, hasFile: true, fileMod: ago(5 * time.Minute), turnOpen: true}, Resting},
		{"a prompt hook with no Stop ever (a local command)", hookSignals{turn: hookTurn{prompts: 1, promptAt: ago(time.Minute)}, waiting: true}, Resting},

		{"answered", hookSignals{turn: done, hasFile: true, fileMod: ago(30 * time.Second), turnClosed: true}, Resting},
		{"answered, a stale spinner in the title", hookSignals{turn: done, spinner: true, hasFile: true, fileMod: ago(30 * time.Second), turnClosed: true}, Resting},
		{"answered, the closing lines are flushed just after the Stop", hookSignals{turn: done, hasFile: true, fileMod: ago(28 * time.Second), turnOpen: true}, Resting},
		{"answered, no transcript", hookSignals{turn: done}, Resting},
		{"a Stop after a node restart", hookSignals{turn: hookTurn{stopped: true, stopAt: ago(time.Second)}, spinner: true}, Resting},
		{"woken by a background task: an open turn written after the Stop", hookSignals{turn: done, hasFile: true, fileMod: ago(2 * time.Second), turnOpen: true}, Working},
		{"woken, a long tool call: the spinner", hookSignals{turn: longDone, spinner: true, hasFile: true, fileMod: ago(5 * time.Minute), turnOpen: true}, Working},
		{"woken, but quiet and no spinner", hookSignals{turn: longDone, hasFile: true, fileMod: ago(5 * time.Minute), turnOpen: true}, Resting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.s.now = now
			if got := judgeHookTurn(tc.s); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestHookTurnsCount(t *testing.T) {
	now := time.Now()
	var nilTurns *Turns // a node built without hook state
	nilTurns.Prompt("s", now)
	nilTurns.Stop("s", now)
	nilTurns.Agent("s", 4, "", now)
	if _, ok := nilTurns.Get("s"); ok {
		t.Fatal("a nil Turns has state")
	}

	h := &Turns{}
	h.Agent("s", 100, "linux:7", now)
	if got, _ := h.Get("s"); got.seen() {
		t.Fatalf("a pid alone is not a turn: %+v", got)
	}
	h.Prompt("s", now)
	if got, _ := h.Get("s"); !got.Open() || got.prompts != 1 {
		t.Fatalf("after a prompt: %+v", got)
	}
	h.Prompt("s", now.Add(time.Second)) // a second prompt before any Stop (queued input)
	h.Stop("s", now.Add(2*time.Second))
	if got, _ := h.Get("s"); got.Open() || !got.stopped || got.completed != 2 {
		t.Fatalf("a Stop answers every prompt so far: %+v", got)
	}
	h.Agent("s", 100, "linux:7", now) // the same process again: nothing resets
	if got, _ := h.Get("s"); !got.stopped {
		t.Fatalf("the same process reset the counters: %+v", got)
	}
	h.Agent("s", 100, "linux:9", now) // the pid reused by a later process
	if got, _ := h.Get("s"); got.seen() || got.start != "linux:9" {
		t.Fatalf("a new process starts from zero: %+v", got)
	}
	h.Prompt("s", now)
	h.Agent("s", 200, "linux:9", now) // a resume under another pid
	if got, _ := h.Get("s"); got.seen() || got.pid != 200 {
		t.Fatalf("a resume starts from zero: %+v", got)
	}
	h.Forget("s")
	if _, ok := h.Get("s"); ok {
		t.Fatal("forgotten")
	}
	// Quiet sessions are dropped when the table is full.
	for i := 0; i < maxHookTurns; i++ {
		h.Prompt(fmt.Sprint("old", i), now.Add(-8*24*time.Hour))
	}
	h.Prompt("new", now)
	if len(h.m) != 1 {
		t.Fatalf("%d entries after the sweep, want 1", len(h.m))
	}
}

func TestRecordHookTurn(t *testing.T) {
	h := &Turns{}
	const id = "0bd545f1-681d-4d98-bf5a-eb7c1251a0f0"
	now := time.Now()
	for _, tc := range []struct {
		name        string
		req         nodeclient.Request
		in          hookwire.Input
		prompts     int
		stopped     bool
		wantSigOver string // the reply the returned signature is of
	}{
		{"a prompt", nodeclient.Request{AgentPID: 42}, hookwire.Input{HookEventName: "UserPromptSubmit", SessionID: id}, 1, false, ""},
		{"a subagent's prompt", nodeclient.Request{}, hookwire.Input{HookEventName: "UserPromptSubmit", SessionID: id, AgentID: "sub"}, 1, false, ""},
		{"a reconnecting hook's repeat", nodeclient.Request{Resume: true}, hookwire.Input{HookEventName: "UserPromptSubmit", SessionID: id}, 1, false, ""},
		{"not a session id", nodeclient.Request{}, hookwire.Input{HookEventName: "UserPromptSubmit", SessionID: "../x"}, 1, false, ""},
		{"a Notification counts nothing", nodeclient.Request{}, hookwire.Input{HookEventName: "Notification", SessionID: id}, 1, false, ""},
		{"a Stop", nodeclient.Request{}, hookwire.Input{HookEventName: "Stop", SessionID: id, LastAssistantMessage: "found it"}, 1, true, "found it"},
	} {
		got := h.Record(tc.req, tc.in, now)
		if got != StopSignature(tc.wantSigOver) {
			t.Errorf("%s: signature %q, want that of %q", tc.name, got, tc.wantSigOver)
		}
		turn, _ := h.Get(id)
		if turn.prompts != tc.prompts || turn.stopped != tc.stopped {
			t.Errorf("%s: prompts %d stopped %v, want %d %v", tc.name, turn.prompts, turn.stopped, tc.prompts, tc.stopped)
		}
	}
	if turn, _ := h.Get(id); turn.pid != 42 || turn.Open() {
		t.Errorf("pid %d open %v, want 42 and a closed turn", turn.pid, turn.Open())
	}
}

func TestIdleCompactionHooksVsInTurnCompaction(t *testing.T) {
	h := &Turns{}
	const id = "0bd545f1-681d-4d98-bf5a-eb7c1251a0f1"
	now := time.Now().UTC().Truncate(time.Second)

	// Finish a real turn first so the session is idle.
	h.Record(nodeclient.Request{AgentPID: 77}, hookwire.Input{HookEventName: "UserPromptSubmit", SessionID: id}, now)
	h.Record(nodeclient.Request{AgentPID: 77}, hookwire.Input{HookEventName: "Stop", SessionID: id}, now.Add(5*time.Second))

	// Idle PreCompact marks standalone compaction running; ApplyIdleCompaction marks the session row.
	if !h.BeginIdleCompact(id, now.Add(time.Minute)) {
		t.Fatal("BeginIdleCompact returned false while session was idle")
	}
	sess := proto.Session{SessionID: id, Agent: "claude", Status: proto.StatusWorking}
	h.ApplyIdleCompaction(&sess, time.Time{}, 0, "", 0, nil, func() bool { return false }, func(int, string) bool { return true }, now.Add(time.Minute+time.Second))
	if !sess.Compaction.Running() {
		t.Fatalf("expected running idle compaction on row, got %+v", sess.Compaction)
	}

	// SessionStart(source="compact") ends idle compaction and settles a lagging StatusWorking spinner.
	h.Record(nodeclient.Request{AgentPID: 77}, hookwire.Input{HookEventName: "SessionStart", Source: "compact", SessionID: id}, now.Add(time.Minute+5*time.Second))
	settled := proto.Session{SessionID: id, Agent: "claude", Status: proto.StatusWorking}
	h.ApplyIdleCompaction(&settled, time.Time{}, 0, "", 0, nil, func() bool { return false }, func(int, string) bool { return true }, now.Add(time.Minute+6*time.Second))
	if settled.Compaction == nil || settled.Compaction.State != proto.CompactionDone || settled.Status != proto.StatusIdle {
		t.Fatalf("post-compact row = status %q compaction %+v, want idle + done", settled.Status, settled.Compaction)
	}

	// During a real open turn, PreCompact is NOT idle compaction and keeps today's working behavior.
	h.Record(nodeclient.Request{AgentPID: 77}, hookwire.Input{HookEventName: "UserPromptSubmit", SessionID: id}, now.Add(2*time.Minute))
	if h.BeginIdleCompact(id, now.Add(2*time.Minute+time.Second)) {
		t.Fatal("BeginIdleCompact must return false during an open turn")
	}
	inTurn := proto.Session{SessionID: id, Agent: "claude", Status: proto.StatusWorking}
	h.ApplyIdleCompaction(&inTurn, time.Time{}, 0, "", 0, nil, func() bool { return true }, func(int, string) bool { return true }, now.Add(2*time.Minute+2*time.Second))
	if inTurn.Compaction != nil || inTurn.Status != proto.StatusWorking {
		t.Fatalf("in-turn compaction altered row: status=%q compaction=%+v", inTurn.Status, inTurn.Compaction)
	}

	// Plugin compaction honors TTL and process liveness, clearing stale/dead records instead of marking CompactionRunning.
	const pluginID = "0bd545f1-681d-4d98-bf5a-eb7c1251a0f2"
	pluginLive := proto.Session{SessionID: pluginID, Agent: "claude", Status: proto.StatusWorking}
	cleared := 0
	h.ApplyIdleCompaction(&pluginLive, now, 88, "linux:8", 10*time.Minute, func() { cleared++ }, func() bool { return false }, func(int, string) bool { return true }, now.Add(time.Minute))
	if !pluginLive.Compaction.Running() || cleared != 0 {
		t.Fatalf("live plugin compaction = %+v cleared=%d", pluginLive.Compaction, cleared)
	}
	pluginExpired := proto.Session{SessionID: pluginID, Agent: "claude", Status: proto.StatusWorking}
	h.ApplyIdleCompaction(&pluginExpired, now, 88, "linux:8", 10*time.Minute, func() { cleared++ }, func() bool { return false }, func(int, string) bool { return true }, now.Add(10*time.Minute))
	if pluginExpired.Compaction != nil || cleared != 1 {
		t.Fatalf("expired plugin compaction = %+v cleared=%d", pluginExpired.Compaction, cleared)
	}
	pluginDead := proto.Session{SessionID: pluginID, Agent: "claude", Status: proto.StatusWorking}
	h.ApplyIdleCompaction(&pluginDead, now, 88, "linux:8", 10*time.Minute, func() { cleared++ }, func() bool { return false }, func(int, string) bool { return false }, now.Add(time.Minute))
	if pluginDead.Compaction != nil || cleared != 2 {
		t.Fatalf("dead plugin compaction = %+v cleared=%d", pluginDead.Compaction, cleared)
	}

	// Nil *Turns receiver must remain safe for PreToolUse and ApplyIdleCompaction.
	var nilTurns *Turns
	nilTurns.Record(nodeclient.Request{}, hookwire.Input{HookEventName: "PreToolUse", SessionID: id}, now)
	nilTurns.ApplyIdleCompaction(&inTurn, time.Time{}, 0, "", 0, nil, func() bool { return false }, nil, now)
}
