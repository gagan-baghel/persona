package assistant

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/dispatchmatch"
	"github.com/nwverse/persona/server/internal/assistant/duphints"
	"github.com/nwverse/persona/server/internal/proto"
)

// ---- duplicates ----

// startDuplicates is what agent_start t adds to its answer when work on its computer already looks like it, whichever
// conversation runs it (duphints.StartNote, #30249). list is the computer's sessions the start read already (its
// knownIDs), so the check costs no node call; nil when that read failed leaves only the starts on their way.
func (s *Service) startDuplicates(ctx context.Context, self string, t PlanTask, list []proto.Session) string {
	var todos []duphints.Todo
	if s.ensureTodosLoaded(ctx) == nil {
		s.todos.mu.RLock()
		for _, o := range s.todos.todos {
			if o.DoneAt == nil && !o.Cancelled() && slices.ContainsFunc(o.Agents, func(a TodoAgent) bool {
				return a.active() && a.MachineID == t.Machine
			}) {
				todos = append(todos, dupTodo(o))
			}
		}
		s.todos.mu.RUnlock()
	}
	w := duphints.NewWork(todos, list, s.hostDirs(ctx), switchStopped)
	return duphints.StartNote(self, dupTask(t), w, &s.tasks.starting, func(id string) string { return s.conversationWords(ctx, id) })
}

// dupTask and dupTodo are a task and a to-do as package duphints reads them.
func dupTask(t PlanTask) duphints.Task {
	return duphints.NewTask(t.Machine, t.Cwd, t.Title, t.Prompt, distinctReasonMap(t))
}

func dupTodo(o *Todo) duphints.Todo {
	agents := make([]duphints.Agent, 0, len(o.Agents))
	for _, a := range o.Agents {
		agents = append(agents, duphints.NewAgent(a.MachineID, a.SessionID, a.Cwd, a.active()))
	}
	return duphints.NewTodo(o.ID, o.Title, o.Notes, o.PRURL, cmp.Or(supervisorOf(*o), o.Origin), o.DoneAt != nil, agents...)
}

// reuseHint is an active agent on an open to-do the caller opened or supervises, working in the same directory as new
// work being planned. Unlike duphints.Hints it does not rely on title similarity: a follow-up is often worded very
// differently from the original task, so a same-directory active agent is itself the signal (#13192).
type reuseHint struct {
	todoID    string
	todoTitle string
	machineID string
	sessionID string
}

// reuseHints lists, at most limit, active agents on still-open to-dos conversation self opened or supervises whose
// working directory overlaps cwd on machine ("" while the machine is not known: any machine). The same path on another
// machine is another directory, and a host directory on either side is no shared one (hostDir). Hints never block:
// only the model can tell whether the new work is the same topic.
func (s *Service) reuseHints(ctx context.Context, self, machine, cwd string, limit int) []reuseHint {
	if self == "" || cwd == "" || limit <= 0 || s.ensureTodosLoaded(ctx) != nil {
		return nil
	}
	isHost := s.hostDirs(ctx)
	if isHost(machine, cwd) {
		return nil
	}
	type candidate struct {
		hint reuseHint
		cwd  string
	}
	s.todos.mu.RLock()
	var candidates []candidate
	seen := map[string]bool{}
	for _, t := range s.todos.todos {
		if t.DoneAt != nil || (t.Origin != self && (t.Supervision == nil || t.Supervision.Supervisor != self)) {
			continue
		}
		for _, a := range t.Agents {
			if !a.active() || !dispatchmatch.DirsOverlap(a.Cwd, cwd) {
				continue
			}
			key := a.MachineID + "/" + a.SessionID
			if seen[key] {
				continue
			}
			seen[key] = true
			candidates = append(candidates, candidate{
				hint: reuseHint{todoID: t.ID, todoTitle: t.Title, machineID: a.MachineID, sessionID: a.SessionID},
				cwd:  a.Cwd,
			})
		}
	}
	s.todos.mu.RUnlock()
	// Machines and their homes are read outside the to-do lock.
	var out []reuseHint
	for _, c := range candidates {
		if machine != "" && !s.samePlanScopeMachine(ctx, c.hint.machineID, machine) || isHost(c.hint.machineID, c.cwd) {
			continue
		}
		out = append(out, c.hint)
	}
	return s.liveReuseHints(ctx, out, limit)
}

// reuseHintText renders reuseHints as a non-blocking paragraph for a tool answer, with the exact ids the next call
// needs. "" when there is none.
func reuseHintText(kind string, hints []reuseHint) string {
	if len(hints) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\n\nAn Agent is already active on related work in this directory. Before starting a new one, check whether the owner's request can go to it (the id is exact, copy it):\n")
	for _, h := range hints {
		fmt.Fprintf(&b, "- to-do %s (%q): agent_send machine=%s session_id=%s", h.todoID, clip(oneLine(h.todoTitle), 40), h.machineID, short(h.sessionID))
		switch kind {
		case "task_plan":
			b.WriteString("; once that to-do is closed and its Agent released, task_plan with its todo_id and continues reuses the to-do")
		case "todo_create":
			b.WriteString("; use task_plan with todo_id to put an Agent on the new to-do, or agent_send for work that belongs on the existing one")
		}
		b.WriteString("\n")
	}
	b.WriteString("Parallel work is still allowed: start the new task anyway and say in why it cannot reuse that Agent. When the Agent has stopped and the follow-up belongs on its still-open to-do, resume that same session with agent_send resume=true and the to-do's todo_id; a task_plan continues run starts a successor Agent on the to-do instead.")
	return b.String()
}

// activeReuseHints lists active agents on open to-dos conversation self opened or supervises, regardless of
// directory: todo_create carries no cwd, so the conversation's own active agents are the signal there (#13192).
func (s *Service) activeReuseHints(ctx context.Context, self string, limit int) []reuseHint {
	if self == "" || limit <= 0 || s.ensureTodosLoaded(ctx) != nil {
		return nil
	}
	s.todos.mu.RLock()
	var out []reuseHint
	seen := map[string]bool{}
	for _, t := range s.todos.todos {
		if t.DoneAt != nil || (t.Origin != self && (t.Supervision == nil || t.Supervision.Supervisor != self)) {
			continue
		}
		for _, a := range t.Agents {
			if !a.active() {
				continue
			}
			key := a.MachineID + "/" + a.SessionID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, reuseHint{todoID: t.ID, todoTitle: t.Title, machineID: a.MachineID, sessionID: a.SessionID})
		}
	}
	s.todos.mu.RUnlock()
	return s.liveReuseHints(ctx, out, limit)
}

// liveReuseHints excludes stale task links: only the reached session list can
// justify suggesting agent_send, not the durable works-on-it association alone.
func (s *Service) liveReuseHints(ctx context.Context, hints []reuseHint, limit int) []reuseHint {
	lists := make(map[string][]proto.Session)
	var out []reuseHint
	for _, h := range hints {
		list, seen := lists[h.machineID]
		if !seen {
			var err error
			list, err = s.sessions(ctx, h.machineID)
			if err != nil {
				list = nil
			}
			lists[h.machineID] = list
		}
		if slices.ContainsFunc(list, func(c proto.Session) bool {
			return sessionNamesID(c, h.sessionID) && !c.Assistant && !c.Archived && !switchStopped(c) &&
				(c.Capabilities == nil || c.Capabilities.Send)
		}) {
			out = append(out, h)
			if len(out) >= limit {
				break
			}
		}
	}
	return out
}

// planReuseHints gathers reuseHints for every planned task's working directory, de-duplicated by agent session.
func (s *Service) planReuseHints(ctx context.Context, self string, tasks []PlanTask) []reuseHint {
	var out []reuseHint
	seen := map[string]bool{}
	for _, t := range tasks {
		for _, h := range s.reuseHints(ctx, self, t.Machine, t.Cwd, 4) {
			key := h.machineID + "/" + h.sessionID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, h)
		}
	}
	return out
}

// planDuplicates adds existing work and idle reuse hints to the task_plan receipt.
// A nil reuseSpace excludes idle hints for Agent callers with restricted messaging.
func (s *Service) planDuplicates(ctx context.Context, tasks []PlanTask, reuseSpace *string) string {
	var open []duphints.Todo
	todosLoaded := s.ensureTodosLoaded(ctx) == nil
	if todosLoaded {
		own := map[string]bool{} // a todo a task runs on is that task, not a copy of it
		for _, t := range tasks {
			if t.ReuseTodo != "" {
				own[t.ReuseTodo] = true
			}
		}
		s.todos.mu.RLock()
		for _, t := range s.todos.todos {
			if t.DoneAt == nil && !own[t.ID] {
				open = append(open, dupTodo(t))
			}
		}
		s.todos.mu.RUnlock()
	}
	var sessions []proto.Session
	devices := s.devices(ctx)
	for _, d := range devices {
		if !d.Reachable {
			continue
		}
		list, err := s.sessions(ctx, d.ID)
		if err != nil {
			continue
		}
		for _, c := range list {
			if c.HiddenByDirectory() {
				continue
			}
			if c.MachineID == "" {
				c.MachineID = d.ID
			}
			sessions = append(sessions, c)
		}
	}
	var b strings.Builder
	isHost := hostDirsIn(devices)
	for _, t := range tasks {
		todos := open
		if t.Continues != "" {
			// The to-do it says it carries on (task_brief_plan.go) is not a copy of it; any other open to-do like it is
			// (#6427: two continuations of one stopped task).
			todos = slices.DeleteFunc(slices.Clone(open), func(o duphints.Todo) bool { return o.Is(t.Continues) })
		}
		hints := duphints.Hints(dupTask(t), duphints.NewWork(todos, sessions, isHost, switchStopped))
		if len(hints) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n- 「%s」可能和这些重复：%s", t.Title, strings.Join(hints, "；"))
	}
	reuse := ""
	if reuseSpace != nil && todosLoaded {
		reuse = s.idlePlanReuse(*reuseSpace, tasks, sessions, isHost)
	}
	if b.Len() == 0 {
		return reuse
	}
	return "\n\nPossible duplicates (work already going on): look at them (agent_read, the todo) before this goes on; if it is the " +
		"same work, cancel the new task (task_review cancelled, or dismiss the plan) or send what is new to the agent already on it. " +
		"If the new task takes over from one of them (a retry elsewhere, a rework round, a part split off), plan it again with " +
		"continues set to that todo id and continues_why, so it keeps that task's brief (the owner's request and criteria); " +
		"if it is different work, say why in your answer." + b.String() + reuse
}
