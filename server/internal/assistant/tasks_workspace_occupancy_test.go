//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// occupancyWriter is an open to-do whose Agent "writer" on box was linked in dir.
func occupancyWriter(t *testing.T, s *Service, dir string) Todo {
	t.Helper()
	ctx := context.Background()
	owner, err := s.createTodo(ctx, "Writer in "+dir, "", "other-chat", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.linkTodoAgent(ctx, owner.ID, "box", "writer", owner.Title, dir, ""); err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestTaskWorkspaceNestedCheckoutAdmission(t *testing.T) {
	const parent = "/code/app"
	const checkout = parent + "/tools"
	const linked = parent + "/trees/feature"
	for _, tc := range []struct {
		name, target, top string
		busy              bool
	}{
		{"independent checkout", checkout, checkout, false},
		{"linked worktree", linked, linked, false},
		{"inside linked worktree", linked + "/src", linked, false},
		{"same checkout", parent, parent, true},
		{"same checkout subdirectory", parent + "/src", parent, true},
		{"unknown checkout", parent + "/src", "", true},
		{"unrelated status path", parent + "/src", checkout, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, f := workspaceTaskService(t)
				f.nodes["worktree.status"] = func(_ string, raw json.RawMessage) (any, error) {
					var in struct{ Cwd string }
					if err := json.Unmarshal(raw, &in); err != nil {
						return nil, err
					}
					if in.Cwd == parent && tc.top != parent {
						return proto.WorktreeStatus{}, nil
					}
					if tc.top == linked {
						return proto.WorktreeStatus{Path: linked, Worktree: true, Root: "/other/main"}, nil
					}
					return proto.WorktreeStatus{Path: tc.top}, nil
				}
				ctx := context.Background()
				p := workspacePlan(t, s, `"none"`)
				if _, err := s.startPlan(ctx, p.ID, nil, false); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				owner := onlyTodo(s)
				if len(owner.Agents) != 1 || owner.Agents[0].Cwd != parent || owner.DoneAt != nil {
					t.Fatalf("expected an open task in %s", parent)
				}
				task := PlanTask{Machine: "box", Cwd: tc.target, Workspace: &TaskWorkspace{Mode: workspaceExisting, Existing: tc.target}}
				err := s.admitTaskWorkspace(ctx, &task)
				if tc.busy {
					if err == nil || !strings.Contains(err.Error(), owner.ID) {
						t.Fatalf("expected conflict with %s, got %v", owner.ID, err)
					}
				} else if err != nil {
					t.Fatalf("independent workspace refused: %v", err)
				}
			})
		})
	}
}

func TestTaskWorkspaceNestedCheckoutClaims(t *testing.T) {
	s, _ := workspaceTaskService(t) // The node reports /code/app as the checkout.
	ctx := context.Background()
	owner, err := s.createTodo(ctx, "Starting writer", "", "other-chat", "")
	if err != nil {
		t.Fatal(err)
	}
	claim := func(dir string) {
		s.tasks.mu.Lock()
		s.tasks.workspaceClaims = map[string]string{"box\x00" + dir: owner.ID}
		s.tasks.mu.Unlock()
	}
	claim("/code")
	if got := s.taskWorkspaceOwner(ctx, "box", "/code/app/src", ""); got != nil {
		t.Fatalf("parent claim blocked an independent checkout: %s", got.ID)
	}
	claim("/code/app")
	if got := s.taskWorkspaceOwner(ctx, "box", "/code/app/src", ""); got == nil || got.ID != owner.ID {
		t.Fatalf("checkout claim did not protect its subdirectory: %v", got)
	}
}

// #22426: occupancy is the folder an Agent writes in and the folders inside or around it in the same project, not the
// exact cwd string, so a parent or a child of a busy folder is a real conflict and a sibling is not.
func TestTaskWorkspaceOwnerOverlapsNestedFolders(t *testing.T) {
	s, _ := workspaceTaskService(t)
	ctx := context.Background()
	owner := occupancyWriter(t, s, "/code/app")
	for _, dir := range []string{"/code/app", "/code/app/", "/code/app/docs", "/code/app/docs/report", "/code"} {
		if got := s.taskWorkspaceOwner(ctx, "box", dir, ""); got == nil || got.ID != owner.ID {
			t.Errorf("%s overlaps the writer's /code/app: owner = %v, want %s", dir, got, owner.ID)
		}
	}
	for _, dir := range []string{"/code/application", "/code/other", "/elsewhere/code/app"} {
		if got := s.taskWorkspaceOwner(ctx, "box", dir, ""); got != nil {
			t.Errorf("%s does not overlap /code/app, yet owner = %s", dir, got.ID)
		}
	}
	if got := s.taskWorkspaceOwner(ctx, "box", "/code/app/docs", owner.ID); got != nil {
		t.Errorf("a task's own folder is not occupied by itself: %s", got.ID)
	}

	// An admission claim on a child folder holds its parent too (the gap before the Agent is linked).
	claimer, _ := s.createTodo(ctx, "Claimer", "", "other-chat", "")
	s.tasks.mu.Lock()
	s.tasks.workspaceClaims = map[string]string{"box\x00" + s.taskDirKey(ctx, "box")("/srv/site/content"): claimer.ID}
	s.tasks.mu.Unlock()
	if got := s.taskWorkspaceOwner(ctx, "box", "/srv/site", ""); got == nil || got.ID != claimer.ID {
		t.Errorf("claim on a child folder missed from its parent: %v", got)
	}
	if got := s.taskWorkspaceOwner(ctx, "box", "/srv/other", ""); got != nil {
		t.Errorf("claim leaked to a sibling: %s", got.ID)
	}
}

// The home and the folders above it hold projects, they are not one: an Agent working in the home does not lock every
// project under it, and a project under the home does not lock the home.
func TestTaskWorkspaceOwnerHomeIsAContainer(t *testing.T) {
	// linkedHomeTaskService's box has the home /home/me (whose links resolve to /data/home/me).
	withHome := func() *Service { s, _ := linkedHomeTaskService(t); return s }
	ctx := context.Background()
	s := withHome()
	home, ok := s.machineByName(ctx, "box")
	if !ok || home.Home != "/home/me" {
		t.Fatalf("fixture machine box needs a home: %+v", home)
	}
	occupancyWriter(t, s, home.Home)
	if got := s.taskWorkspaceOwner(ctx, "box", home.Home+"/code/app", ""); got != nil {
		t.Errorf("an Agent in the home occupied a project under it: %s", got.ID)
	}
	if got := s.taskWorkspaceOwner(ctx, "box", home.Home, ""); got == nil {
		t.Error("the home itself is still occupied by an Agent working there")
	}

	s2 := withHome()
	project := occupancyWriter(t, s2, home.Home+"/code/app")
	for _, dir := range []string{home.Home, "/data/home/me", "/"} {
		if got := s2.taskWorkspaceOwner(ctx, "box", dir, ""); got != nil {
			t.Errorf("%s is a container, yet occupied by %s", dir, got.ID)
		}
	}
	if got := s2.taskWorkspaceOwner(ctx, "box", home.Home+"/code", ""); got == nil || got.ID != project.ID {
		t.Errorf("a project folder under the home still encloses the writer: %v", got)
	}
}

// The hold follows the run: an Agent that never started, a cancelled to-do, and a session that has ended release the
// folder; an Agent waiting on its owner keeps it, and an unlisted one stays fail-closed.
func TestTaskWorkspaceOwnerFollowsTheRunLifecycle(t *testing.T) {
	ctx := context.Background()
	setAgent := func(s *Service, id string, change func(*Todo)) {
		s.todos.mu.Lock()
		change(s.todos.todos[id])
		s.todos.mu.Unlock()
	}
	for _, tc := range []struct {
		name    string
		session *proto.Session
		change  func(*Todo)
		holds   bool
	}{
		{name: "unlisted session stays fail-closed", holds: true},
		{name: "waiting on its owner", session: &proto.Session{SessionID: "writer", MachineID: "box", Status: proto.StatusIdle, State: proto.StateNeedsYou}, holds: true},
		{name: "working", session: &proto.Session{SessionID: "writer", MachineID: "box", Status: proto.StatusWorking, State: proto.StateWorking}, holds: true},
		{name: "archived session", session: &proto.Session{SessionID: "writer", MachineID: "box", Archived: true}},
		{name: "session went offline", session: &proto.Session{SessionID: "writer", MachineID: "box", Status: proto.StatusOffline}},
		{name: "agent never started", change: func(t *Todo) { t.Agents[0].StartError = "launcher exited" }},
		{name: "to-do cancelled", change: func(t *Todo) { now := time.Now(); t.CancelledAt = &now }},
		{name: "link released", change: func(t *Todo) { now := time.Now(); t.Agents[0].ReleasedAt = &now }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := workspaceTaskService(t)
			owner := occupancyWriter(t, s, "/code/app")
			if tc.session != nil {
				f.mu.Lock()
				f.sessions["box"] = append(f.sessions["box"], *tc.session)
				f.mu.Unlock()
			}
			if tc.change != nil {
				setAgent(s, owner.ID, tc.change)
			}
			got := s.taskWorkspaceOwner(ctx, "box", "/code/app/docs", "")
			if tc.holds && (got == nil || got.ID != owner.ID) {
				t.Fatalf("owner = %v, want %s to keep holding the folder", got, owner.ID)
			}
			if !tc.holds && got != nil {
				t.Fatalf("an ended run still holds the folder: %s", got.ID)
			}
		})
	}
}

// The issue's two dispatches: an explicit existing workspace inside a busy folder is refused with its owner (it was
// admitted), and the same folder is admitted once the owner's run has ended (it stayed refused).
func TestTaskWorkspaceExistingAdmissionFollowsOverlapAndLifecycle(t *testing.T) {
	refusal := func(t *testing.T, s *Service, f *fakeHub, choice string) (string, int) {
		t.Helper()
		ctx := context.Background()
		p := workspacePlan(t, s, choice)
		_, err := s.startPlan(ctx, p.ID, nil, false)
		synctest.Wait()
		saved, _ := s.loadPlan(ctx, p.ID)
		reason := saved.Tasks[0].Error
		if err != nil {
			reason = err.Error()
		}
		return reason, len(f.starts)
	}
	t.Run("child of a busy folder is refused", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, f := workspaceTaskService(t)
			owner := occupancyWriter(t, s, "/code/app")
			reason, starts := refusal(t, s, f, `{"existing":"/code/app/reports"}`)
			if starts != 0 || !strings.Contains(reason, owner.ID) {
				t.Fatalf("child folder of a busy workspace was admitted: reason=%q starts=%d", reason, starts)
			}
		})
	})
	t.Run("parent of a busy folder is refused", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, f := workspaceTaskService(t)
			owner := occupancyWriter(t, s, "/code/app/reports")
			reason, starts := refusal(t, s, f, `{"existing":"/code/app"}`)
			if starts != 0 || !strings.Contains(reason, owner.ID) {
				t.Fatalf("parent folder of a busy workspace was admitted: reason=%q starts=%d", reason, starts)
			}
		})
	})
	t.Run("ended owner no longer blocks", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, f := workspaceTaskService(t)
			occupancyWriter(t, s, "/code/app")
			f.mu.Lock() // the link's token sync lists box's sessions on a goroutine of its own
			f.sessions["box"] = append(f.sessions["box"], proto.Session{SessionID: "writer", MachineID: "box", Archived: true})
			f.mu.Unlock()
			reason, starts := refusal(t, s, f, `{"existing":"/code/app"}`)
			if starts != 1 {
				t.Fatalf("an ended owner still blocked the workspace: reason=%q starts=%d", reason, starts)
			}
		})
	})
	t.Run("sibling folder is admitted", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s, f := workspaceTaskService(t)
			occupancyWriter(t, s, "/code/app")
			reason, starts := refusal(t, s, f, `{"existing":"/code/application"}`)
			if starts != 1 {
				t.Fatalf("a sibling folder was refused: reason=%q starts=%d", reason, starts)
			}
		})
	})
}

// Review of #24180: with occupancy as folder overlap, a waiter queued on a folder inside or around the holder's is
// woken as soon as the holder lets go (not by the minute sweep), including when only the holder's session ends.
func TestTaskWorkspaceQueueDrainsOverlappingWaiters(t *testing.T) {
	type release func(t *testing.T, s *Service, f *fakeHub, owner Todo)
	cancelOwner := func(t *testing.T, s *Service, _ *fakeHub, owner Todo) {
		if ok, err := s.reviewDoneTodo(context.Background(), owner.ID, "Owner cancelled", false); err != nil || !ok {
			t.Fatalf("cancel owner: ok=%v err=%v", ok, err)
		}
	}
	sessionEnds := func(t *testing.T, s *Service, f *fakeHub, _ Todo) {
		ended := proto.Session{SessionID: "holder", MachineID: "box", Archived: true}
		f.setSessions("box", ended)
		s.SessionsChanged(context.Background(), DeviceSessions{MachineID: "box", Sessions: []proto.Session{ended}})
	}
	for _, tc := range []struct {
		name, holder, waiter string
		release              release
	}{
		{"child waiter, owner cancelled", "/code/app", "/code/app/reports", cancelOwner},
		{"parent waiter, owner cancelled", "/code/app/reports", "/code/app", cancelOwner},
		{"child waiter, holder session ended", "/code/app", "/code/app/reports", sessionEnds},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, f := workspaceQueueService(t, nil)
				ctx := context.Background()
				owner, err := s.createTodo(ctx, "Holder", "", "conv1", "")
				if err != nil {
					t.Fatal(err)
				}
				if err := s.linkTodoAgent(ctx, owner.ID, "box", "holder", owner.Title, tc.holder, ""); err != nil {
					t.Fatal(err)
				}
				_, p := planWorkspaceQueueTask(t, s, "conv1", map[string]any{
					"title":     "Waiter",
					"prompt":    "Write the report",
					"workspace": map[string]any{"existing": tc.waiter, "queue": true},
				})
				synctest.Wait()
				saved, _ := s.loadPlan(ctx, p.ID)
				if len(f.starts) != 0 || saved.Tasks[0].Queue == nil || saved.Tasks[0].Queue.Workspace.OwnerID != owner.ID {
					t.Fatalf("waiter on %s was not queued behind %s on %s: starts=%v queue=%+v",
						tc.waiter, owner.ID, tc.holder, f.starts, saved.Tasks[0].Queue)
				}
				tc.release(t, s, f, owner)
				synctest.Wait()
				if len(f.starts) != 1 || len(todoNow(s, p.Tasks[0].TodoID).Agents) != 1 {
					t.Fatalf("waiter on %s did not start when %s was let go: starts=%v", tc.waiter, tc.holder, f.starts)
				}
			})
		})
	}
}
