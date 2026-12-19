package duphints

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func mainWords(id string) string { return "the main conversation (" + id + ")" }

// agent_start names the work like it on its computer with the ids agent_send needs and who supervises it: a to-do and
// its live Agent are one line, an Agent on no to-do one of its own. A to-do it says it is distinct from, a released
// Agent's to-do and an Agent nothing runs any more are left out (#30249).
func TestStartNoteNamesWorkOnTheComputer(t *testing.T) {
	todo := NewTodo("todo1", "Sign in to the example site", "", "", "conv1", false, NewAgent("box", "main0001", "/code/app", true))
	sessions := []proto.Session{
		{SessionID: "main0001", Cwd: "/code/app", Title: "Sign in to the example site", State: proto.StateWorking},
		{SessionID: "side0001", Cwd: "/code/app", Title: "Sign in to the example site twice", State: proto.StateWorking},
	}
	start := NewTask("box", "/code/app", "Sign in to the example site", "with the saved profile", nil)
	onTodo := `- to-do todo1 ("Sign in to the example site"), supervised by the main conversation (conv1): ` +
		"agent_send machine=box session_id=main0001; a similar title, in the same directory"
	loose := `- an Agent on no to-do ("Sign in to the example site twice"): agent_send machine=box session_id=side0001`
	released := NewTodo("todo1", "Sign in to the example site", "", "", "conv1", false, NewAgent("box", "main0001", "/code/app", false))
	distinct := NewTask("box", "/code/app", "Sign in to the example site", "with the saved profile", map[string]string{"todo1": "another account"})
	for _, c := range []struct {
		name      string
		t         Task
		todo      Todo
		stopped   func(proto.Session) bool
		want, not []string
	}{
		{name: "same computer", t: start, todo: todo, want: []string{"Possible duplicates on this computer", onTodo, loose}},
		{name: "distinct", t: distinct, todo: todo, want: []string{loose}, not: []string{"todo1", "main0001"}},
		{name: "released Agent", t: start, todo: released, want: []string{"an Agent on no to-do (\"Sign in to the example site\")", loose},
			not: []string{"todo1"}},
		{name: "stopped", t: start, todo: todo, stopped: func(c proto.Session) bool { return c.SessionID == "side0001" },
			want: []string{onTodo}, not: []string{"side0001"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := StartNote("lead1", c.t, NewWork([]Todo{c.todo}, sessions, nil, c.stopped), &Starts{}, mainWords)
			for _, want := range c.want {
				if !strings.Contains(got, want) {
					t.Errorf("lacks %q:\n%s", want, got)
				}
			}
			for _, not := range c.not {
				if strings.Contains(got, not) {
					t.Errorf("has %q:\n%s", not, got)
				}
			}
			if strings.Count(got, "session_id=main0001") > 1 {
				t.Errorf("one Agent named twice:\n%s", got)
			}
		})
	}
}

// A start on its way (its hand-off card out, no to-do yet) shows in other conversations' starts on that computer
// until it returns, never in its own conversation's (#30249).
func TestStartDuplicatesCountStartsOnTheirWay(t *testing.T) {
	var starting Starts
	done := starting.Add("conv1", NewTask("box", "/code/app", "Sign in to the example site", "", nil), time.Now(), true)
	start := NewTask("box", "/code/app", "Sign in to the example site again", "Sign in", nil)
	note := func(self string, t Task) string { return StartNote(self, t, Work{}, &starting, mainWords) }
	if got := note("lead1", start); !strings.Contains(got,
		"another conversation, the main conversation (conv1), is starting an Agent here (it may be waiting for the owner's approval)") {
		t.Fatalf("the start on its way is missing: %q", got)
	}
	elsewhere := NewTask("mac", "/code/app", "Sign in to the example site again", "Sign in", nil)
	if got := note("conv1", start) + note("lead1", elsewhere); got != "" {
		t.Fatalf("its own conversation or another computer was hinted: %q", got)
	}
	done()
	if got := note("lead1", start); got != "" {
		t.Fatalf("a start that returned is still hinted: %q", got)
	}
}
