package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// An active agent in a home is no reuse target for new work in that home or below it, and the same path on another
// machine is another directory; a repository on the same machine still names its agent.
func TestReuseHintsSkipHostDirsAndOtherMachines(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()
	f.devices = []Device{
		{ID: "box", Name: "box", Home: "/home/me", HomeReal: "/data/home/me", Online: true, Reachable: true},
		{ID: "other", Name: "other", Home: "/home/me", Online: true, Reachable: true},
	}
	todo, err := s.createTodo(ctx, "Rotate host logs", "notes", "conv1", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, link := range []struct{ session, cwd string }{{"home0001", "/data/home/me"}, {"repo0001", "/code/app"}} {
		if err := s.linkTodoAgent(ctx, todo.ID, "box", link.session, todo.Title, link.cwd, "claude"); err != nil {
			t.Fatal(err)
		}
	}
	f.setSessions("box",
		proto.Session{SessionID: "home0001", Status: proto.StatusWorking, State: proto.StateWorking},
		proto.Session{SessionID: "repo0001", Status: proto.StatusWorking, State: proto.StateWorking})
	f.setSessions("other")
	for _, tc := range []struct {
		machine, cwd string
		want         []string
	}{
		{machine: "box", cwd: "/data/home/me"},
		{machine: "box", cwd: "~"},
		{machine: "box", cwd: "/data/home/me/src/app"},
		{machine: "other", cwd: "/code/app"},
		{machine: "box", cwd: "/code/app/sub", want: []string{"repo0001"}},
		{machine: "", cwd: "/code/app", want: []string{"repo0001"}},
	} {
		var got []string
		for _, h := range s.reuseHints(ctx, "conv1", tc.machine, tc.cwd, 4) {
			got = append(got, h.sessionID)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("reuseHints(%q, %q) = %v, want %v", tc.machine, tc.cwd, got, tc.want)
		}
	}
}

// The same title in a home stays a suspected overlap for the owner to review, never a confirmed one that dismisses
// the plan, also when the home is kept in Git. The dispatch check still refuses the repeat, so a scheduled round that
// overlaps its running predecessor is still caught; a repository keeps its confirmed overlap.
func TestPlanOverlapInHostDirStaysSuspected(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()
	f.devices = []Device{{ID: "box", Name: "box", Home: "/home/me", Online: true, Reachable: true}}
	f.answerNode("worktree.status", func(_ string, raw json.RawMessage) (any, error) {
		var a struct {
			Cwd string `json:"cwd"`
		}
		_ = json.Unmarshal(raw, &a)
		if strings.HasPrefix(a.Cwd, "/home/me") { // a home kept in Git
			return proto.WorktreeStatus{Path: "/home/me"}, nil
		}
		return proto.WorktreeStatus{Path: a.Cwd}, nil
	})
	confirmOutbound := false
	for _, tc := range []struct {
		title, dir string
		want       assistantwire.PlanOverlapCertainty
	}{
		{title: "Rotate host logs", dir: "/home/me", want: assistantwire.PlanOverlapCertaintySuspected},
		{title: "Fix parser crash", dir: "/code/app", want: assistantwire.PlanOverlapCertaintyConfirmed},
	} {
		existing, err := s.createTodo(ctx, tc.title, "", "conv1", "")
		if err != nil {
			t.Fatal(err)
		}
		session := "sess-" + strings.ReplaceAll(strings.ToLower(tc.title), " ", "-")
		if err := s.linkTodoAgent(ctx, existing.ID, "box", session, tc.title, tc.dir, "claude"); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		list := append([]proto.Session(nil), f.sessions["box"]...)
		f.mu.Unlock()
		f.setSessions("box", append(list, proto.Session{SessionID: session, MachineID: "box",
			Status: proto.StatusWorking, State: proto.StateWorking})...)
		if _, err := s.taskWorktreeStatus(ctx, "box", tc.dir, time.Second); err != nil {
			t.Fatal(err)
		}
		task := PlanTask{Title: tc.title, Prompt: "again", Machine: "box", Cwd: tc.dir, Repo: map[bool]string{true: "/home/me"}[tc.dir == "/home/me"],
			ConfirmOutbound: &confirmOutbound}
		ovs := s.planOverlaps(ctx, &TaskPlan{ID: "plan_" + session, Conversation: "conv1", State: planOpen, Tasks: []PlanTask{task}})
		if len(ovs) != 1 || ovs[0].Certainty != tc.want || string(ovs[0].TodoID) != existing.ID {
			t.Fatalf("%s: overlaps = %+v, want one %s overlap with %s", tc.dir, ovs, tc.want, existing.ID)
		}
		var overlap dispatchOverlap
		if err := s.checkDispatchReuse(ctx, "conv1", task, nil); !errors.As(err, &overlap) || overlap.todoID != existing.ID || overlap.certainty != tc.want {
			t.Fatalf("%s: dispatch check = %v (%+v), want a %s refusal naming %s", tc.dir, err, overlap, tc.want, existing.ID)
		}
	}
}

// An idle Agent in the home is not offered for new work there, nor is one whose checkout is a home kept in Git for a
// folder below it; an idle Agent in the same repository still is.
func TestIdlePlanReuseSkipsHostDirs(t *testing.T) {
	s, f := newQuietService(t)
	ctx := context.Background()
	f.devices = []Device{{ID: "box", Name: "box", Home: "/home/me", Online: true, Reachable: true}}
	f.setSessions("box",
		proto.Session{MachineID: "box", SessionID: "idle-home-session", Cwd: "/home/me", Status: proto.StatusIdle, State: proto.StateIdle},
		proto.Session{MachineID: "box", SessionID: "idle-dotfiles-session", Cwd: "/home/me/.config", Worktree: "/home/me",
			Status: proto.StatusIdle, State: proto.StateIdle},
		proto.Session{MachineID: "box", SessionID: "idle-repo-session", Cwd: "/code/app", Status: proto.StatusIdle, State: proto.StateIdle})
	none := &TaskWorkspace{Mode: workspaceNone}
	space := ""
	for _, tc := range []struct {
		dir  string
		want string
	}{
		{dir: "/home/me"},
		{dir: "~"},
		{dir: "/home/me/notes"},
		{dir: "/code/app", want: "idle-repo-session"},
	} {
		got := s.planDuplicates(ctx, []PlanTask{{Title: "Look around", Machine: "box", Cwd: tc.dir, Workspace: none}}, &space)
		for _, id := range []string{"idle-home-session", "idle-dotfiles-session", "idle-repo-session"} {
			if strings.Contains(got, id) != (id == tc.want) {
				t.Errorf("%s: receipt %q, want only %q", tc.dir, got, tc.want)
			}
		}
	}
}

// A scheduled round in the home whose previous round still runs the same task is refused and recorded as skipped, as
// in a repository (TestRoundRefusedForItsPreviousRoundsTaskIsRecordedSkipped): the overlap is only suspected there,
// and the refusal does not depend on that.
func TestRoundInHomeIsStillSkippedForItsPreviousRound(t *testing.T) {
	g := newGrantFixture(t)
	machine, session := g.round("deps", nil)
	out, err := roundTaskPlan(g, machine, session, "~")
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	g.s.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/task-plans/"+planIDPattern.FindString(out)+"/start", strings.NewReader(`{"schedule_grant":true}`)))
	waitFor(t, "the first round's agent", func() bool { return startCount(g.f) == 1 && len(onlyTodo(g.s).Agents) == 1 })
	g.s.schedule().EndRound(machine, session, "deps")

	machine, session2 := g.round("deps", nil)
	_, err = roundTaskPlan(g, machine, session2, "~")
	var overlap dispatchOverlap
	if !errors.As(err, &overlap) || overlap.certainty != assistantwire.PlanOverlapCertaintySuspected {
		t.Fatalf("the next round's same task in the home while the first runs: %v (%+v), want a suspected overlap", err, overlap)
	}
	if run := newestRun(t, g.s, "deps", session2); run.Status != schedule.RunSkipped || !strings.Contains(run.Error, "Update dependencies") {
		t.Fatalf("the refused round's run = %+v, want skipped with the previous round's task named", run)
	}
}
