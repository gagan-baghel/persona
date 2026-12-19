// Package duphints names the work already going on that looks like new work (docs/assistant/todos.md): the open to-dos
// and the Agents at work that share an issue / PR number with it, or have a similar title (a less similar one in the
// same directory), and for agent_start the other conversations' starts still on their way (#30249). task_plan (Hints)
// and agent_start (StartNote) word the same signals each their own way, as hints that never refuse. It reads only what
// its caller hands it: no store, no node call and no model.
//
//persona:layer library
package duphints

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/dispatchmatch"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Task is the new work (NewTask).
type Task struct {
	machine, cwd, title, prompt string
	distinct                    map[string]string
}

// NewTask is new work on machine in directory cwd, with its title and prompt, and the to-dos it says it is distinct
// from (distinct_from: the to-do's id and the reason; nil none).
func NewTask(machine, cwd, title, prompt string, distinct map[string]string) Task {
	return Task{machine: machine, cwd: cwd, title: title, prompt: prompt, distinct: distinct}
}

// Todo is a to-do as the signals read it (NewTodo).
type Todo struct {
	id, title, notes, prURL, supervisor string
	done                                bool
	agents                              []Agent
}

// NewTodo is to-do id, with its title, notes and PR link, whether it is done, and its Agents. supervisor is the
// conversation that follows it up, or else the one that opened it ("" none).
func NewTodo(id, title, notes, prURL, supervisor string, done bool, agents ...Agent) Todo {
	return Todo{id: id, title: title, notes: notes, prURL: prURL, supervisor: supervisor, done: done, agents: agents}
}

// Is says whether o is to-do id.
func (o Todo) Is(id string) bool { return o.id == id }

// Agent is one of a to-do's Agents (NewAgent).
type Agent struct {
	machine, session, cwd string
	active                bool
}

// NewAgent is a to-do's Agent: session on machine, working in cwd, active while it is neither released nor dismissed.
func NewAgent(machine, session, cwd string, active bool) Agent {
	return Agent{machine: machine, session: session, cwd: cwd, active: active}
}

// Work is what is going on (NewWork).
type Work struct {
	todos    []Todo
	sessions []proto.Session
	isHost   func(machine, dir string) bool
	stopped  func(proto.Session) bool
}

// NewWork is what is going on: the to-dos, the computers' sessions (each with its MachineID), which directory is a host
// directory (isHost; nil judges without the machines' homes, hostDir) and which session nothing runs now (stopped; nil
// none).
func NewWork(todos []Todo, sessions []proto.Session, isHost func(machine, dir string) bool, stopped func(proto.Session) bool) Work {
	return Work{todos: todos, sessions: sessions, isHost: isHost, stopped: stopped}
}

// Hints are the tasks going on and the agents at work that look like the same work as task t: a shared
// issue / PR number, or the same machine and directory with a similar title, or a very similar title anywhere. A host
// directory is no shared directory (w's isHost tells; nil judges without the machines' homes, hostDir).
func Hints(t Task, w Work) []string {
	var out []string
	seen := map[string]bool{}
	add := func(key, line string) {
		if !seen[key] && len(out) < 4 {
			seen[key] = true
			out = append(out, line)
		}
	}
	each(t, w, func(o *Todo, c *proto.Session, shared string, sameDir bool) {
		if o != nil {
			if shared != "" {
				add("todo:"+o.id, fmt.Sprintf("任务「%s」（%s）也提到 %s", o.title, o.id, shared)) // i18n-ignore: task_plan's answer to the model
			} else {
				add("todo:"+o.id, fmt.Sprintf("任务「%s」（%s）标题相近%s", o.title, o.id, map[bool]string{true: "，在同一个目录", false: ""}[sameDir])) // i18n-ignore: task_plan's answer to the model
			}
			return
		}
		title := cmp.Or(c.Title, c.LastText)
		where := fmt.Sprintf("%s 上的 Agent「%s」（session_id=%s）", c.MachineID, textfmt.Clip(textfmt.OneLine(title), 40), textfmt.Short(c.SessionID)) // i18n-ignore: task_plan's answer to the model
		if shared != "" {
			add("agent:"+c.MachineID+"/"+c.SessionID, where+"也在做 "+shared) // i18n-ignore: task_plan's answer to the model
		} else {
			add("agent:"+c.MachineID+"/"+c.SessionID, where+"在做相近的事") // i18n-ignore: task_plan's answer to the model
		}
	})
	return out
}

// each calls match with each open to-do (c nil), then each agent at work (o nil), that looks like the same
// work as task t, with the issue / PR number they share ("" for a similar title) and whether it is in t's directory:
// Hints' signals, which task_plan and agent_start (StartNote) word each their own way.
func each(t Task, w Work, match func(o *Todo, c *proto.Session, shared string, sameDir bool)) {
	isHost := w.host()
	refs := dispatchmatch.IssueRefs(t.title + " " + t.prompt)
	for i, o := range w.todos {
		if o.done {
			continue
		}
		if shared := dispatchmatch.SharedRef(refs, dispatchmatch.IssueRefs(o.title+" "+o.notes+" "+o.prURL)); shared != "" {
			match(&w.todos[i], nil, shared, false)
		} else if similar, sameDir := SimilarTodoTitle(t, o, isHost); similar {
			match(&w.todos[i], nil, "", sameDir)
		}
	}
	for i, c := range w.sessions {
		if c.Assistant || c.Archived || w.isStopped(c) || c.State != proto.StateWorking && c.State != proto.StateNeedsYou {
			continue
		}
		sameDir := c.MachineID == t.machine && sharedWorkDir(isHost, c.MachineID, c.Cwd, t.machine, t.cwd)
		if shared := dispatchmatch.SharedRef(refs, dispatchmatch.IssueRefs(c.Title+" "+c.LastText)); shared != "" {
			match(nil, &w.sessions[i], shared, sameDir)
		} else if sim := dispatchmatch.TitleSimilarity(t.title, c.Title); sim >= 0.7 || sameDir && sim >= 0.4 {
			match(nil, &w.sessions[i], "", sameDir)
		}
	}
}

// SimilarTodoTitle says whether to-do o's title is like t's: very like it, or like it while one of o's Agents works in
// t's directory on t's computer (sameDir; isHost tells a host directory, which is no shared one).
func SimilarTodoTitle(t Task, o Todo, isHost func(machine, dir string) bool) (similar, sameDir bool) {
	sameDir = slices.ContainsFunc(o.agents, func(a Agent) bool {
		return a.active && a.machine == t.machine && sharedWorkDir(isHost, a.machine, a.cwd, t.machine, t.cwd)
	})
	sim := dispatchmatch.TitleSimilarity(t.title, o.title)
	return sim >= 0.7 || sameDir && sim >= 0.4, sameDir
}

// host is w's isHost, or without it homelessHostDir.
func (w Work) host() func(machine, dir string) bool {
	if w.isHost == nil {
		return homelessHostDir
	}
	return w.isHost
}

// isStopped: nothing runs agent c now, as w's stopped tells.
func (w Work) isStopped(c proto.Session) bool { return w.stopped != nil && w.stopped(c) }

// sharedWorkDir: a and b are one working directory or one inside the other (dirsOverlap), and neither is a host
// directory (isHost tells, for a's and b's machines).
func sharedWorkDir(isHost func(machine, dir string) bool, machineA, a, machineB, b string) bool {
	return dispatchmatch.DirsOverlap(a, b) && !isHost(machineA, a) && !isHost(machineB, b)
}

// homelessHostDir is hostDir for a directory whose machine's home is unknown.
func homelessHostDir(_, dir string) bool { return dispatchmatch.HostDir(dir, "", "") }
