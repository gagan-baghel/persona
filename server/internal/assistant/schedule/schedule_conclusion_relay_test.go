package schedule

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// conclusionRelayFixture is a routine whose run went into its own conversation own-ci on server, with the main
// conversation main-1 and the relay switch as on says (#30415).
func conclusionRelayFixture(t *testing.T, on bool) (*Component, *hubST, Task, ScheduleRun) {
	t.Helper()
	f := readyHubST()
	c := newStorelessST(t, f)
	setSettingsST(c, func(v *settingsST) { v.Main, v.MachineID = "main-1", "server" })
	f.mu.Lock()
	f.conclusionRelay = on
	f.items = []proto.Item{
		{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Check CI on main"},
		{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Two jobs failed: lint and e2e."},
	}
	f.mu.Unlock()
	task := Task{ID: "rt_ci", Title: "CI", Prompt: "Check CI on main", Repeat: RepeatInterval, EveryMinutes: 30, Enabled: true}
	run := ScheduleRun{ID: "run_1", Kind: "routine", RefID: task.ID, Title: task.Title, Status: RunOK, MachineID: "server", SessionID: "own-ci"}
	return c, f, task, run
}

func keptOf(f *hubST) []keptL4 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]keptL4(nil), f.kept...)
}

// Off (the default of a guided assistant), nothing reaches the main conversation: today's behavior.
func TestConclusionRelayOffKeepsNothing(t *testing.T) {
	c, f, task, run := conclusionRelayFixture(t, false)
	c.relayConclusion(context.Background(), task, run, "server", proto.Session{}, "")
	c.relayConclusion(context.Background(), task, run, "server", proto.Session{}, "quota reached")
	if kept := keptOf(f); len(kept) != 0 {
		t.Fatalf("the switch is off, yet the main conversation got %+v", kept)
	}
}

// On, a run that went through leaves the main conversation one quiet message: the task's title, its turn's last
// answer and the conversation it ran in. A second exit of the same run adds nothing.
func TestConclusionRelayKeepsTheAnswerOnceForTheMainConversation(t *testing.T) {
	c, f, task, run := conclusionRelayFixture(t, true)
	c.relayConclusion(context.Background(), task, run, "server", proto.Session{}, "")
	c.relayConclusion(context.Background(), task, run, "server", proto.Session{}, "")
	kept := keptOf(f)
	if len(kept) != 1 {
		t.Fatalf("one run, one message; got %d: %+v", len(kept), kept)
	}
	k := kept[0]
	if k.to != "main-1" || k.src != cardRoutineDone || !strings.Contains(k.title, "CI") {
		t.Fatalf("kept for %q from %q titled %q, want the main conversation, routine_done, the task's title", k.to, k.src, k.title)
	}
	for _, want := range []string{"Two jobs failed: lint and e2e.", "task=rt_ci", "run=run_1", "server/own-ci"} {
		if !strings.Contains(k.text, want) {
			t.Fatalf("the message lacks %q:\n%s", want, k.text)
		}
	}
	// Another run of the same task is news again.
	run.ID = "run_2"
	c.relayConclusion(context.Background(), task, run, "server", proto.Session{}, "")
	if kept := keptOf(f); len(kept) != 2 {
		t.Fatalf("the next run is relayed too; got %d", len(kept))
	}
}

// A failed run is relayed with its error, a run that never started says it has no conversation, and a long answer
// is cut.
func TestConclusionRelayFailuresAndLongAnswers(t *testing.T) {
	c, f, task, run := conclusionRelayFixture(t, true)
	c.relayConclusion(context.Background(), task, run, "server", proto.Session{}, "You've hit your usage limit")
	notStarted := run
	notStarted.ID, notStarted.MachineID, notStarted.SessionID = "run_2", "", ""
	c.relayConclusion(context.Background(), task, notStarted, "", proto.Session{}, "launcher not found")
	f.mu.Lock()
	f.items = []proto.Item{{ID: "a2", Role: "assistant", Kind: proto.KindText, Text: strings.Repeat("x", 5000)}}
	f.mu.Unlock()
	long := run
	long.ID = "run_3"
	c.relayConclusion(context.Background(), task, long, "server", proto.Session{}, "")
	kept := keptOf(f)
	if len(kept) != 3 {
		t.Fatalf("three runs, three messages; got %d", len(kept))
	}
	if kept[0].src != cardScheduleFailed || !strings.Contains(kept[0].text, "You've hit your usage limit") || !strings.Contains(kept[0].text, "server/own-ci") {
		t.Fatalf("the failure is relayed with its error and conversation: %+v", kept[0])
	}
	if !strings.Contains(kept[1].text, "launcher not found") || strings.Contains(kept[1].text, "own-ci") {
		t.Fatalf("a run that never started names no conversation: %s", kept[1].text)
	}
	if strings.Count(kept[2].text, "x") > conclusionRelayMax {
		t.Fatalf("the answer is cut at %d characters; the message carries %d", conclusionRelayMax, strings.Count(kept[2].text, "x"))
	}
}

// A run in the main conversation itself is never relayed (the message would come back to where it started), nor is
// a dashboard routine's run.
func TestConclusionRelayNeverLoopsIntoTheMainConversation(t *testing.T) {
	c, f, task, run := conclusionRelayFixture(t, true)
	inMain := run
	inMain.SessionID = "main-1"
	c.relayConclusion(context.Background(), task, inMain, "server", proto.Session{}, "")
	c.relayConclusion(context.Background(), task, inMain, "server", proto.Session{}, "quota reached")
	page := task
	page.PageID = "pg_1"
	c.relayConclusion(context.Background(), page, run, "server", proto.Session{}, "")
	if kept := keptOf(f); len(kept) != 0 {
		t.Fatalf("a run in the main conversation or a dashboard routine was relayed: %+v", kept)
	}
}

// A host without the relay's methods (another test's) relays nothing and never reaches the switch.
func TestConclusionRelayNeedsItsHost(t *testing.T) {
	c := New(serviceHostStub{})
	c.relayConclusion(context.Background(), Task{ID: "rt"}, ScheduleRun{ID: "run_1", SessionID: "own"}, "server", proto.Session{}, "")
}
