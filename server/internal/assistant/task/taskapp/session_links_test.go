package taskapp

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// switched is session id of engine agent that continues a conversation the sessions in from ran before, oldest first.
func switched(id, agent string, from ...string) proto.Session {
	c := proto.Session{SessionID: id, Agent: agent, Status: proto.StatusWorking}
	var legs []proto.EngineLeg
	for i, sid := range from {
		legs = append(legs, proto.EngineLeg{SessionID: sid, Agent: "claude", Until: time.Unix(int64(1000+i), 0)})
	}
	c.SetEngineHistory(legs)
	return c
}

// A conversation that moved to the other engine takes its to-do along: the link of the session it left moves to the
// one running it now, in either direction, also when the hub only hears of the last of several switches. A switch
// under way or failed, a session the user resumed by itself, and a choice the user made by hand are all left alone.
// A link an automatic rule gave the new session first does not keep the old link's source from moving (#34648).
func TestSwitchedLink(t *testing.T) {
	for _, tc := range []struct {
		name     string
		c        proto.Session
		others   []proto.Session
		todos    map[string]string    // the open to-do each session works for
		links    map[string][2]string // the source and via of a session's link; one not named was linked by hand
		removed  bool                 // the user took c off the to-do
		from, id string
		link     bool
	}{
		{name: "claude to codex", c: switched("codex-1", "codex", "claude-1"),
			todos: map[string]string{"claude-1": "t1"}, from: "claude-1", id: "t1", link: true},
		{name: "codex to claude", c: switched("claude-2", "claude", "codex-1"),
			todos: map[string]string{"codex-1": "t1"}, from: "codex-1", id: "t1", link: true},
		{name: "back to the first session", c: switched("claude-1", "claude", "claude-1", "codex-1"),
			todos: map[string]string{"codex-1": "t1"}, from: "codex-1", id: "t1", link: true},
		{name: "two switches while the hub was away", c: switched("claude-2", "claude", "claude-1", "codex-1"),
			todos: map[string]string{"claude-1": "t1"}, from: "claude-1", id: "t1", link: true},
		{name: "linked by hand already: only the old link goes", c: switched("codex-1", "codex", "claude-1"),
			todos: map[string]string{"claude-1": "t1", "codex-1": "t1"}, from: "claude-1", id: "t1"},
		{name: "joined as a child by the pane mark: takes the source over", c: switched("codex-1", "codex", "claude-1"),
			todos: map[string]string{"claude-1": "t1", "codex-1": "t1"}, links: map[string][2]string{"codex-1": {"spawned", "box/claude-1"}},
			from: "claude-1", id: "t1", link: true},
		{name: "linked by its workspace first: takes the leader's source over", c: switched("codex-1", "codex", "claude-1"),
			todos: map[string]string{"claude-1": "t1", "codex-1": "t1"},
			links: map[string][2]string{"claude-1": {"leader", ""}, "codex-1": {"space", "box/work"}},
			from:  "claude-1", id: "t1", link: true},
		{name: "carries the worker's source already: only the old link goes", c: switched("codex-1", "codex", "claude-1"),
			todos: map[string]string{"claude-1": "t1", "codex-1": "t1"},
			links: map[string][2]string{"claude-1": {"worker", "t0"}, "codex-1": {"worker", "t0"}},
			from:  "claude-1", id: "t1"},
		{name: "nothing was linked", c: switched("codex-1", "codex", "claude-1"), todos: map[string]string{}},
		{name: "no switch", c: proto.Session{SessionID: "codex-1", Agent: "codex", Status: proto.StatusWorking},
			todos: map[string]string{"claude-1": "t1"}},
		{name: "the switch is under way or failed: the old session is still listed",
			c: switched("codex-1", "codex", "claude-1"), others: []proto.Session{{SessionID: "claude-1"}},
			todos: map[string]string{"claude-1": "t1"}},
		{name: "works for another to-do", c: switched("codex-1", "codex", "claude-1"),
			todos: map[string]string{"claude-1": "t1", "codex-1": "t2"}},
		{name: "removed from the to-do by hand", c: switched("codex-1", "codex", "claude-1"),
			todos: map[string]string{"claude-1": "t1"}, removed: true},
		{name: "offline", c: func() proto.Session {
			c := switched("codex-1", "codex", "claude-1")
			c.Status = proto.StatusOffline
			return c
		}(), todos: map[string]string{"claude-1": "t1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list := append([]proto.Session{tc.c}, tc.others...)
			from, id, link := SwitchedLink(tc.c, list, func(sid string) string { return tc.todos[sid] },
				func(todo, sid string) (string, string, bool) {
					if l, ok := tc.links[sid]; ok {
						return l[0], l[1], tc.removed
					}
					return "manual", "", tc.removed
				})
			if from != tc.from || id != tc.id || link != tc.link {
				t.Fatalf("SwitchedLink = %q, %q, %v; want %q, %q, %v", from, id, link, tc.from, tc.id, tc.link)
			}
		})
	}
}

func TestChatMajority(t *testing.T) {
	k := func(s string) [2]string { return [2]string{"m", s} }
	for _, c := range []struct {
		agents map[[2]string]string
		want   string
	}{
		{nil, ""},
		{map[[2]string]string{k("a"): "t1"}, "t1"},
		{map[[2]string]string{k("a"): "t1", k("b"): "t2"}, ""},
		{map[[2]string]string{k("a"): "t1", k("b"): "t1", k("c"): "t2"}, "t1"},
		{map[[2]string]string{k("a"): "t1", k("b"): "t1", k("c"): "t1", k("d"): "t2", k("e"): "t2"}, ""},
		{map[[2]string]string{k("self"): "t2", k("a"): "t1"}, "t1"}, // self does not count
	} {
		if got := ChatMajority(c.agents, k("self")); got != c.want {
			t.Errorf("ChatMajority(%v) = %q, want %q", c.agents, got, c.want)
		}
	}
}

func TestAgentTitleDropsStatusMark(t *testing.T) {
	for in, want := range map[string]string{
		"◐ Claude Code": "Claude Code", "⠙ fix": "fix", "✳ waiting": "waiting", " ◑  spaced ": "spaced",
		"Claude Code": "Claude Code", "a fix": "a fix", "1 step": "1 step", "中 文": "中 文", "◐": "◐", "": "",
	} {
		if got := AgentTitle(in); got != want {
			t.Errorf("AgentTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameTaskRequestIgnoresTheContextBlock(t *testing.T) {
	if !SameTaskRequest("<persona-context kind=\"context\">x</persona-context>\niPad 横屏时登录页崩溃，修好并补测试", "iPad 横屏时登录页崩溃，修好并补测试") || // i18n-ignore: a real request
		SameTaskRequest("再把「全部 N」挪到最左边", "iPad 横屏时登录页崩溃，修好并补测试") { // i18n-ignore: a real request
		t.Fatal("SameTaskRequest")
	}
}
