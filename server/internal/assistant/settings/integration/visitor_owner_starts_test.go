package integration_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// keptStart is what larkx's book of visitor starts keeps session as ("" none).
func (w *visitorWorld) keptStart(session string) string {
	var b map[string]string
	_, err := w.db.Setting(w.t.Context(), "assistant.larkx_dm_visitor_starts", &b)
	must(w.t, err)
	return b[session]
}

// boundToVisitor says whether session is an Agent of one of the visitor's to-dos.
func (w *visitorWorld) boundToVisitor(session string) bool {
	agents, err := w.db.ListAllTodoAgents(w.t.Context())
	must(w.t, err)
	todos, err := w.db.ListTodos(w.t.Context())
	must(w.t, err)
	return slices.ContainsFunc(agents, func(a db.TodoAgentRow) bool {
		return a.SessionID == session && slices.ContainsFunc(todos, func(r db.TodoRow) bool { return r.ID == a.TodoID && r.Origin == w.full })
	})
}

// visitorNames says whether anything the visitor's conversation holds names session: one of their to-dos (its title,
// notes or start error, as its card shows them), or what was sent to the visitor (how many answers, since sentBefore).
func (w *visitorWorld) visitorNames(session string, sentBefore int) bool {
	todos, err := w.db.ListTodos(w.t.Context())
	must(w.t, err)
	w.hub.vmu.Lock()
	sent := w.hub.sent
	w.hub.vmu.Unlock()
	return sent != sentBefore || slices.ContainsFunc(todos, func(r db.TodoRow) bool {
		return r.Origin == w.full && strings.Contains(r.Title+r.Notes+r.StartError, session)
	})
}

// stoppedNow is what the computers were asked to stop so far.
func (w *visitorWorld) stoppedNow() []string {
	w.hub.vmu.Lock()
	defer w.hub.vmu.Unlock()
	return slices.Clone(w.hub.stopped)
}

// A computer answers a visitor's agent_start and an owner's own agent_start, made at the same moment on it, under one
// id of its own. Answered for the owner first, the visitor's start is refused: nothing kept, bound or stopped, and the
// owner's Agent keeps mail_list, also after a restart. Answered for the visitor first, while the owner's start had not
// answered yet, the visitor's is stopped and refused with nothing kept or bound, and the owner's is refused too (its
// session stopped: start it again); nothing of it is the visitor's. Either way nothing the visitor's conversation holds
// names that session: no to-do card of theirs, and nothing sent to the visitor.
func TestVisitorStartsAnsweredUnderAnOwnersConcurrentStart(t *testing.T) {
	for _, first := range []string{"the owner's", "the visitor's"} {
		t.Run(first+" answered first", func(t *testing.T) {
			w := newVisitorWorld(t)
			full, owner := w.on("full session", w.full, true), w.on("owner", "owner-main", true)
			const id = "picked-for-both"
			w.hub.vmu.Lock()
			w.hub.pick = func(string) string { return id }
			w.hub.vmu.Unlock()
			visitorStart := func() (string, bool) {
				return full.Call("agent_start", `{"machine":"server","cwd":"/home/u/work/race","prompt":"build it"}`)
			}
			ownerStart := func() (string, bool) {
				return owner.Call("agent_start", `{"machine":"server","cwd":"/home/u/work/race","prompt":"the owner's own work"}`)
			}
			outer, inner := visitorStart, ownerStart // the inner one starts and answers while the outer one is under way
			if first == "the visitor's" {
				outer, inner = ownerStart, visitorStart
			}
			w.hub.vmu.Lock()
			sentBefore := w.hub.sent
			w.hub.vmu.Unlock()
			var innerOut string
			var innerRefused, nested bool
			w.hub.on(func(string, string) {
				if !nested {
					nested = true
					innerOut, innerRefused = inner()
				}
			}, nil)
			outerOut, outerRefused := outer()
			w.hub.on(nil, nil)
			vOut, vRefused, oOut, oRefused := outerOut, outerRefused, innerOut, innerRefused
			if first == "the visitor's" {
				vOut, vRefused, oOut, oRefused = innerOut, innerRefused, outerOut, outerRefused
			}
			if !nested || !vRefused || strings.Contains(vOut, id) || w.keptStart(id) != "" || w.boundToVisitor(id) || w.visitorNames(id, sentBefore) {
				t.Errorf("the visitor's start answered under %s: refused %v, kept %q, bound %v, named to the visitor %v: %s", id, vRefused,
					w.keptStart(id), w.boundToVisitor(id), w.visitorNames(id, sentBefore), vOut)
			}
			if stopped := slices.Contains(w.stoppedNow(), id); first == "the owner's" && (stopped || oRefused || !strings.Contains(oOut, id)) {
				t.Errorf("answered for the owner first: stopped %v, the owner's start refused %v: %s", stopped, oRefused, oOut)
			} else if first == "the visitor's" && (!stopped || !strings.Contains(vOut, "not answered yet") || !oRefused || !strings.Contains(oOut, "start it again")) {
				t.Errorf("answered for the visitor first: stopped %v; the visitor's: %s; the owner's (refused %v): %s", stopped, vOut, oRefused, oOut)
			}
			if !ranMail(w.on("owner", id, false)) || !ranMail(owner) {
				t.Errorf("the owner lost mail_list on %s or main", id)
			}
			w.restart(w.db)
			if !ranMail(w.on("owner after a restart", id, false)) || w.keptStart(id) != "" {
				t.Errorf("after a restart the owner lost mail_list on %s, kept %q", id, w.keptStart(id))
			}
		})
	}
}

// An app's start through the hub (its params asked of the manager first) is under way on its computer until the hub
// reports its end: a visitor's start answered meanwhile under an id nothing knows is stopped and refused, one answered
// under the id the app's start answered (linked to a to-do) is refused with nothing stopped, and one answered under the
// id it was given is theirs.
func TestVisitorStartsAnsweredUnderAnAppsStart(t *testing.T) {
	w := newVisitorWorld(t)
	ctx := t.Context()
	full := w.on("full session", w.full, true)
	answering := func(id string) { // "": under the id it was given
		w.hub.vmu.Lock()
		defer w.hub.vmu.Unlock()
		w.hub.pick = map[bool]func(string) string{true: func(string) string { return id }}[id != ""]
	}
	if _, err := w.s.AgentStartParams(ctx, assistant.AgentStartParams{MachineID: "server", Params: map[string]any{"launcher": "claude"}}); err != nil {
		t.Fatal(err)
	}
	answering("app-picked")
	out, refused := full.Call("agent_start", `{"machine":"server","cwd":"/home/u/work/app","prompt":"build it"}`)
	if !refused || !slices.Contains(w.stoppedNow(), "app-picked") || w.keptStart("app-picked") != "" {
		t.Errorf("a visitor's start answered while an app's start was under way: stopped %v, kept %q: %s", w.stoppedNow(), w.keptStart("app-picked"), out)
	}
	if _, err := w.s.TodoLink(ctx, assistant.TodoLinkParams{TodoID: "todo_visitor", MachineID: "server", SessionID: "app-answered", Started: true}); err != nil {
		t.Fatal(err)
	}
	stopped := len(w.stoppedNow())
	answering("app-answered")
	out, refused = full.Call("agent_start", `{"machine":"server","cwd":"/home/u/work/app","prompt":"build it again"}`)
	if !refused || !strings.Contains(out, "already known") || len(w.stoppedNow()) != stopped || w.keptStart("app-answered") != "" {
		t.Errorf("a visitor's start answered under the app's start's session: stopped %v, kept %q: %s", w.stoppedNow(), w.keptStart("app-answered"), out)
	}
	answering("") // the visitor's own, under the hub's id: theirs, whatever is under way
	if out, refused := full.Call("agent_start", `{"machine":"server","cwd":"/home/u/work/app","prompt":"and once more"}`); refused {
		t.Errorf("a visitor's start answered under the id it was given: %s", out)
	}
}

// A visitor's agent_start whose answer is lost, its session not listed yet, while the owner starts an Agent by hand in
// the same folder: the owner's is not taken for the visitor's (it is looked for by the id the hub gave it alone), so it
// is bound to none of their to-dos and keeps mail_list, also after a restart.
func TestVisitorStartsWhoseAnswerIsLostTakeNoOtherSession(t *testing.T) {
	w := newVisitorWorld(t)
	full := w.on("full session", w.full, true)
	const hand = "owner-by-hand"
	w.hub.vmu.Lock()
	w.hub.pick = func(id string) string { return "slow-" + id } // listed only later
	w.hub.vmu.Unlock()
	w.hub.on(func(string, string) {
		w.hub.list("server", proto.Session{SessionID: hand, MachineID: "server", Cwd: "/home/u/work/lost", Agent: "claude", Launcher: "claude",
			Status: proto.StatusWorking, UpdatedAt: time.Now(), StartedByPersona: true})
	}, func(string, string) error { return context.DeadlineExceeded })
	out, _ := full.Call("agent_start", `{"machine":"server","cwd":"/home/u/work/lost","prompt":"build it"}`)
	w.hub.on(nil, nil)
	if strings.Contains(out, hand) || w.boundToVisitor(hand) || w.keptStart(hand) != "" {
		t.Errorf("a visitor's lost start took the owner's %s: bound %v, kept %q: %s", hand, w.boundToVisitor(hand), w.keptStart(hand), out)
	}
	if !ranMail(w.on("owner", hand, false)) {
		t.Errorf("the owner's %s lost mail_list", hand)
	}
	w.restart(w.db)
	if !ranMail(w.on("owner after a restart", hand, false)) {
		t.Errorf("the owner's %s lost mail_list after a restart", hand)
	}
}

// The hub asks whether a new session may carry a session's conversation (a branch, a side chat or its promotion,
// Continue in new chat): not one of a visitor's (their full session, what it opened, their Agent, or a side chat its
// computer draws under that Agent, which reads as theirs: no mail_list, also after a restart); the owner's may.
func TestVisitorSessionsAreNotCarriedIntoNewOnes(t *testing.T) {
	w := newVisitorWorld(t)
	ctx := t.Context()
	side := func(id, of string) proto.Session {
		s := proto.Session{SessionID: id, MachineID: "server", Cwd: "/home/u/work", Agent: "claude", Launcher: "claude",
			Status: proto.StatusIdle, UpdatedAt: w.at, StartedByPersona: true}
		s.SetParentAgentID(of)
		s.SetFold(of, "side", "", nil)
		return s
	}
	w.hub.list("server", side("side-of-theirs", w.agent), side("side-of-the-owners", w.ownAgent))
	for _, restarted := range []bool{false, true} {
		if restarted {
			w.restart(w.db)
		}
		for id, forks := range map[string]bool{w.full: false, w.child: false, w.agent: false, "side-of-theirs": false,
			"owner-main": true, w.ownAgent: true, w.chat: true, "side-of-the-owners": true} {
			if _, got := w.s.Forks(ctx, "server", id); got != forks {
				t.Errorf("Forks(%s) = %v, want %v (restarted %v)", id, got, forks, restarted)
			}
		}
		if ranMail(w.on("side chat of theirs", "side-of-theirs", false)) || !ranMail(w.on("side chat of the owner's", "side-of-the-owners", false)) {
			t.Errorf("a side chat reads as its Agent does not (restarted %v)", restarted)
		}
	}
}
