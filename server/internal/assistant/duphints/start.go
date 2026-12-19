package duphints

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/dispatchmatch"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// start is an agent_start on its way, from its look for duplicates (StartNote) until it returns: until then its to-do
// has no Agent, and with a hand-off card there is no to-do at all before the owner approves, so the other
// conversations' starts read it here instead (#30249).
type start struct {
	machine, cwd, conversation, title string
	since                             time.Time
	asks                              bool // it has a hand-off card: the owner approves its secrets first
}

// Starts are the agent_start calls on their way, for the duplicate hints of other conversations' starts. The zero
// Starts holds none; it is safe for concurrent use, and is not copied once used.
type Starts struct {
	mu sync.Mutex
	on map[*start]bool
}

// Add keeps the start of task t (its computer, directory and the title its to-do gets) by conversation since then among
// s until the returned func, which its start defers; asks: it has a hand-off card, the owner approves its secrets first.
func (s *Starts) Add(conversation string, t Task, since time.Time, asks bool) (done func()) {
	a := &start{machine: t.machine, cwd: t.cwd, conversation: conversation, title: t.title, since: since, asks: asks}
	s.mu.Lock()
	if s.on == nil {
		s.on = map[*start]bool{}
	}
	s.on[a] = true
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.on, a)
		s.mu.Unlock()
	}
}

// others are the starts on machine of the conversations other than self, the oldest first.
func (s *Starts) others(machine, self string) []start {
	var out []start
	s.mu.Lock()
	for a := range s.on {
		if a.machine == machine && a.conversation != self {
			out = append(out, *a)
		}
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b start) int { return a.since.Compare(b.since) })
	return out
}

// StartNote is what agent_start t (its computer, directory, prompt and the title its to-do gets) of conversation self
// adds to its answer when work on that computer already looks like it, whichever conversation runs it (#30249): an
// open to-do with a live Agent there or an agent at work there (Hints' signals), or another conversation's start on
// its way (starting). w's sessions are the computer's sessions the start read already (its knownIDs), so the check
// costs no node call; none when that read failed leaves only the starts on their way. Each line has the exact ids
// agent_send needs and who supervises the work (words names a conversation); a to-do t says it is distinct from is
// left out. A hint, never a refusal: the caller's own to-dos have checkDispatchReuseForStart.
func StartNote(self string, t Task, w Work, starting *Starts, words func(conversation string) string) string {
	var live []proto.Session
	for _, c := range w.sessions {
		if c.SessionID != self && !c.Assistant && !c.Archived && !w.isStopped(c) && !c.HiddenByDirectory() {
			c.MachineID = t.machine
			live = append(live, c)
		}
	}
	on := func(agents []Agent, c proto.Session) bool { // c is one of a to-do's live Agents
		return slices.ContainsFunc(agents, func(a Agent) bool {
			return a.active && a.machine == t.machine && proto.SessionNamesID(c, a.session)
		})
	}
	var todos []Todo
	for _, o := range w.todos {
		if !o.done && slices.ContainsFunc(live, func(c proto.Session) bool { return on(o.agents, c) }) {
			todos = append(todos, o)
		}
	}
	name := func(id string) string {
		if id == self {
			return "this conversation"
		}
		return words(id)
	}
	var b strings.Builder
	seen := map[string]bool{}
	isHost := w.host()
	w.todos, w.sessions, w.isHost = todos, live, isHost
	each(t, w, func(o *Todo, c *proto.Session, shared string, sameDir bool) {
		if o == nil { // an Agent's to-do and a to-do's Agent are one line
			if i := slices.IndexFunc(todos, func(o Todo) bool { return on(o.agents, *c) }); i >= 0 {
				o = &todos[i]
			}
		} else { // todos holds only to-dos with a live Agent
			c = &live[slices.IndexFunc(live, func(l proto.Session) bool { return on(o.agents, l) })]
		}
		if seen[c.SessionID] || len(seen) >= 4 || o != nil && dispatchmatch.Covered(o.id, t.distinct) {
			return
		}
		seen[c.SessionID] = true
		if o != nil {
			fmt.Fprintf(&b, "\n- to-do %s (%q)", o.id, textfmt.Clip(textfmt.OneLine(o.title), 40))
			if o.supervisor != "" {
				b.WriteString(", supervised by " + name(o.supervisor))
			}
		} else {
			fmt.Fprintf(&b, "\n- an Agent on no to-do (%q)", textfmt.Clip(textfmt.OneLine(cmp.Or(c.Title, c.LastText)), 40))
		}
		fmt.Fprintf(&b, ": agent_send machine=%s session_id=%s", t.machine, textfmt.Short(c.SessionID))
		switch {
		case shared != "":
			b.WriteString("; it also mentions " + shared)
		case sameDir:
			b.WriteString("; a similar title, in the same directory")
		default:
			b.WriteString("; a similar title")
		}
	})
	refs := dispatchmatch.IssueRefs(t.title + " " + t.prompt)
	n := len(seen)
	for _, a := range starting.others(t.machine, self) {
		sim := dispatchmatch.TitleSimilarity(t.title, a.title)
		if n >= 4 || dispatchmatch.SharedRef(refs, dispatchmatch.IssueRefs(a.title)) == "" && sim < 0.7 &&
			(sim < 0.4 || !sharedWorkDir(isHost, a.machine, a.cwd, t.machine, t.cwd)) {
			continue
		}
		n++
		fmt.Fprintf(&b, "\n- another conversation, %s, is starting an Agent here", name(a.conversation))
		if a.asks {
			b.WriteString(" (it may be waiting for the owner's approval)")
		}
		fmt.Fprintf(&b, ": %q in %s, for %s so far; it has no session yet, ask that conversation",
			textfmt.Clip(textfmt.OneLine(a.title), 40), a.cwd, time.Since(a.since).Round(time.Second))
	}
	if b.Len() == 0 {
		return ""
	}
	return "\n\nPossible duplicates on this computer (work already going on, in any conversation). This start went ahead: " +
		"look at them (agent_read, the to-do) now. If it is the same work, cancel the new task (task_review cancelled) and " +
		"send what is new to the Agent already on it (agent_send with these ids, exact: copy them) or to the conversation " +
		"that supervises it; if it is different work, say why in your answer, and give distinct_from on the next start." +
		b.String()
}
