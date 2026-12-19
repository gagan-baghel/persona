//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"strings"
	"testing"
	"time"

	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func newHeldParentCloseoutService(t *testing.T, st Store) (*Service, *fakeHub) {
	t.Helper()
	s, f := newTodoReadyService(t, st)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	return s, f
}

func mustComplete(t *testing.T, s *Service, id string) {
	t.Helper()
	if _, err := s.editTodo(context.Background(), id, dbTodoDoneEdit(true)); err != nil {
		t.Fatal(err)
	}
}

func mustReview(t *testing.T, s *Service, id, reason string, accepted bool) {
	t.Helper()
	if closed, err := s.reviewDoneTodo(context.Background(), id, reason, accepted); err != nil || !closed {
		t.Fatalf("reviewDoneTodo(%s, %v): closed=%v err=%v", id, accepted, closed, err)
	}
}

func TestGoldenParentCloseoutWakeLanguages(t *testing.T) {
	children := []prompts.ParentCloseoutChild{
		{ID: "todo_child_1", Title: "Implement API", PRs: []string{"https://github.com/example/app/pull/101"}},
		{ID: "todo_child_2", Title: "Add UI tests", PRs: []string{"https://github.com/example/app/pull/102"}},
	}
	for _, locale := range []string{"zh-Hans", "en", "ja"} {
		container := prompts.RenderParentCloseoutWake(prompts.ParentCloseoutWake{
			Language: answerLanguage(locale), Children: children, Notes: "Track API + UI rollout",
		})
		for _, want := range []string{"todo_child_1", "todo_child_2", "pull/101", "pull/102", "todo_complete"} {
			if !strings.Contains(container, want) {
				t.Fatalf("%s container missing %q:\n%s", locale, want, container)
			}
		}
		golden(t, "parent_closeout_wake.container."+locale, container)

		personal := prompts.RenderParentCloseoutWake(prompts.ParentCloseoutWake{
			Language: answerLanguage(locale), Personal: true, Children: children[:1],
		})
		if !strings.Contains(personal, "todo_child_1") || !strings.Contains(personal, "pull/101") {
			t.Fatalf("%s personal missing child details:\n%s", locale, personal)
		}
		golden(t, "parent_closeout_wake.personal."+locale, personal)

		concern := prompts.RenderParentCloseoutWake(prompts.ParentCloseoutWake{
			Language: answerLanguage(locale), Concern: true, Children: children,
			MergedPRs: []string{"https://github.com/example/app/pull/103"},
			Notes:     "Owner asked whether API + UI rollout is live",
		})
		for _, want := range []string{"todo_child_1", "todo_child_2", "pull/101", "pull/102", "pull/103", "concern_report"} {
			if !strings.Contains(concern, want) {
				t.Fatalf("%s concern missing %q:\n%s", locale, want, concern)
			}
		}
		if strings.Contains(concern, "todo_complete") {
			t.Fatalf("%s concern wake must not mention todo_complete:\n%s", locale, concern)
		}
		golden(t, "parent_closeout_wake.concern."+locale, concern)
	}
}

func TestParentCloseoutHooksAndPartialCompletion(t *testing.T) {
	for _, hook := range []string{"todo_complete", "task_review_accepted", "auto_done"} {
		t.Run(hook, func(t *testing.T) {
			s, f := newHeldParentCloseoutService(t, &memStore{})
			ctx := context.Background()
			parent := createRequestAndPiece(t, s, "conv1", "Ship auth refresh", "Parent container", "", nil)
			child1 := createRequestAndPiece(t, s, "conv1", "Backend token refresh", "", parent.ID, nil)
			child2 := createRequestAndPiece(t, s, "conv1", "Client retry wiring", "", parent.ID, nil)
			const pr1, pr2 = "https://github.com/example/app/pull/201", "https://github.com/example/app/pull/202"
			s.setTaskStage(ctx, child1.ID, "merge", pr1)
			s.setTaskStage(ctx, child2.ID, "merge", pr2)
			for id, pr := range map[string]string{child1.ID: pr1, child2.ID: pr2} {
				if err := s.applyPRStatus(ctx, todoNow(s, id), TodoPRStatus{URL: pr, State: "merged", CheckedAt: time.Now()}); err != nil {
					t.Fatal(err)
				}
			}
			complete := func(id string) {
				t.Helper()
				switch hook {
				case "todo_complete":
					mustComplete(t, s, id)
				case "task_review_accepted":
					mustReview(t, s, id, "Verified", true)
				case "auto_done":
					if ok, err := s.autoDoneTodo(ctx, id, "Done", time.Now().Add(-time.Minute)); err != nil || !ok {
						t.Fatalf("autoDoneTodo(%s): ok=%v err=%v", id, ok, err)
					}
				}
			}

			complete(child1.ID)
			if _, ok := pendingParentCloseout(s, parent.ID); ok {
				t.Fatal("partial completion woke the parent prematurely")
			}
			complete(child2.ID)
			g, ok := pendingParentCloseout(s, parent.ID)
			if !ok || !g.immediate() {
				t.Fatalf("expected immediate sigParentCloseout, got ok=%v %+v", ok, g)
			}
			if current := todoNow(s, parent.ID); current.DoneAt != nil || current.Cancelled() {
				t.Fatal("parent to-do was silently auto-completed")
			}

			sendPendingPRConflicts(t, s)
			notices := sendsToConversation(f, "conv1")
			if len(notices) != 1 {
				t.Fatalf("got %d notices to main, want 1: %q", len(notices), notices)
			}
			for _, want := range []string{"signal=" + sigParentCloseout, parent.ID, child1.Title, child2.Title, pr1, pr2, "todo_complete"} {
				if !strings.Contains(notices[0], want) {
					t.Errorf("all-done wake missing %q:\n%s", want, notices[0])
				}
			}
		})
	}
}

func TestParentCloseoutTerminalCancelledAndFailedChildren(t *testing.T) {
	t.Run("parent with active agent is skipped", func(t *testing.T) {
		s, _ := newHeldParentCloseoutService(t, &memStore{})
		parent := createRequestAndPiece(t, s, "conv1", "Parent with active agent", "", "", nil)
		child := createRequestAndPiece(t, s, "conv1", "Subtask", "", parent.ID, nil)
		s.todos.mu.Lock()
		s.todos.todos[parent.ID].Agents = []TodoAgent{{MachineID: "box", SessionID: "sess-1", LinkedAt: time.Now()}}
		s.todos.mu.Unlock()
		mustComplete(t, s, child.ID)
		if _, ok := pendingParentCloseout(s, parent.ID); ok {
			t.Fatal("parent with an active Agent unexpectedly queued sigParentCloseout")
		}
	})

	cases := []struct {
		name      string
		openThird bool
		finish    func(t *testing.T, s *Service, ctx context.Context, c1, c2, c3 Todo)
		wants     []string
	}{
		{
			name: "mixed done and cancelled",
			finish: func(t *testing.T, s *Service, _ context.Context, c1, c2, _ Todo) {
				mustReview(t, s, c1.ID, "API shipped", true)
				mustReview(t, s, c2.ID, "Scope dropped", false)
			},
			wants: []string{"signal=" + sigParentCloseout, "均已进入终态", "[已完成]", "API shipped", "[已取消]", "Scope dropped", "切勿回报为全部成功完成"},
		},
		{
			name: "mixed done and start_failed",
			finish: func(t *testing.T, s *Service, ctx context.Context, c1, c2, _ Todo) {
				mustComplete(t, s, c1.ID)
				if err := s.failTodo(ctx, c2.ID, "machine offline"); err != nil {
					t.Fatal(err)
				}
			},
			wants: []string{"signal=" + sigParentCloseout, "均已进入终态", "[已完成]", "[启动失败]", "machine offline", "切勿回报为全部成功完成"},
		},
		{
			name: "all cancelled",
			finish: func(t *testing.T, s *Service, _ context.Context, c1, c2, _ Todo) {
				mustReview(t, s, c1.ID, "Duplicate", false)
				mustReview(t, s, c2.ID, "Not needed", false)
			},
			wants: []string{"signal=" + sigParentCloseout, "已取消 2 个", "Duplicate", "Not needed", "切勿回报为全部成功完成"},
		},
		{
			name: "open child blocks until terminal", openThird: true,
			finish: func(t *testing.T, s *Service, ctx context.Context, c1, c2, c3 Todo) {
				mustComplete(t, s, c1.ID)
				mustReview(t, s, c2.ID, "Skipped", false)
				if _, ok := pendingParentCloseout(s, c1.PartOf); ok {
					t.Fatal("open third child allowed premature sigParentCloseout")
				}
				if err := s.failTodo(ctx, c3.ID, "launcher crashed"); err != nil {
					t.Fatal(err)
				}
			},
			wants: []string{"已完成 1 个、已取消 1 个、启动失败 1 个", "Skipped", "launcher crashed"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newHeldParentCloseoutService(t, &memStore{})
			parent := createRequestAndPiece(t, s, "conv1", "Parent", "", "", nil)
			c1 := createRequestAndPiece(t, s, "conv1", "Child one", "", parent.ID, nil)
			c2 := createRequestAndPiece(t, s, "conv1", "Child two", "", parent.ID, nil)
			var c3 Todo
			if tc.openThird {
				c3 = createRequestAndPiece(t, s, "conv1", "Child three", "", parent.ID, nil)
			}
			tc.finish(t, s, context.Background(), c1, c2, c3)
			if _, ok := pendingParentCloseout(s, parent.ID); !ok {
				t.Fatalf("%s did not queue sigParentCloseout", tc.name)
			}
			sendPendingPRConflicts(t, s)
			notices := sendsToConversation(f, "conv1")
			if len(notices) != 1 {
				t.Fatalf("got %d notices, want 1: %q", len(notices), notices)
			}
			for _, want := range tc.wants {
				if !strings.Contains(notices[0], want) {
					t.Errorf("%s missing %q:\n%s", tc.name, want, notices[0])
				}
			}
			if strings.Contains(notices[0], "均已完成。") {
				t.Errorf("non-all-done wake misreported all completed:\n%s", notices[0])
			}
		})
	}

	t.Run("synthetic ask or outside-decision rows do not block or trigger parent closeout", func(t *testing.T) {
		s, _ := newHeldParentCloseoutService(t, &memStore{})
		parent := createRequestAndPiece(t, s, "conv1", "Parent with ask child", "", "", nil)
		child := createRequestAndPiece(t, s, "conv1", "Real child", "", parent.ID, nil)
		s.todos.mu.Lock()
		s.todos.todos[askTodoPrefix+"1"] = &Todo{ID: askTodoPrefix + "1", Title: "Pending question", PartOf: parent.ID}
		s.todos.todos["todo_od_1"] = &Todo{ID: "todo_od_1", Title: "Outside decision", PartOf: parent.ID}
		s.todos.mu.Unlock()
		mustComplete(t, s, child.ID)
		if _, ok := pendingParentCloseout(s, parent.ID); !ok {
			t.Fatal("synthetic ask/outside-decision rows blocked parent closeout wake")
		}
	})
}

func TestParentCloseoutRoutingAndPersonalTodoBoundary(t *testing.T) {
	t.Run("leader-owned parent wakes leader and never background supervisor", func(t *testing.T) {
		s, f := newHeldParentCloseoutService(t, &memStore{})
		f.setSessions("server",
			proto.Session{SessionID: "conv1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
			proto.Session{SessionID: "lead1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
			proto.Session{SessionID: "bg1", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
		)
		setSettings(t, s, func(v *Settings) {
			v.Leaders, v.BackgroundSupervisor, v.BackgroundSupervisorMachineID = []string{"lead1"}, "bg1", "server"
		})
		parent := createRequestAndPiece(t, s, "lead1", "Leader milestone", "", "", nil)
		child := createRequestAndPiece(t, s, "lead1", "Leader child", "", parent.ID, nil)
		mustComplete(t, s, child.ID)
		sendPendingPRConflicts(t, s)
		if got := sendsToConversation(f, "lead1"); len(got) != 1 || !strings.Contains(got[0], "signal="+sigParentCloseout) {
			t.Fatalf("leader did not receive parent_closeout wake: %q", got)
		}
		if got := sendsToConversation(f, "bg1"); len(got) != 0 {
			t.Fatalf("background supervisor unexpectedly received parent_closeout wake: %q", got)
		}
	})

	t.Run("plain personal parent stays open and warns against silent auto-complete", func(t *testing.T) {
		s, f := newHeldParentCloseoutService(t, &memStore{})
		parent := createRequestAndPiece(t, s, "", "Prepare release checklist for my review", "", "", nil)
		if !isPlainPersonalTodo(parent) {
			t.Fatalf("expected plain personal todo, got %+v", parent)
		}
		child := createRequestAndPiece(t, s, "conv1", "Draft release checklist", "", parent.ID, nil)
		mustComplete(t, s, child.ID)
		sendPendingPRConflicts(t, s)
		notices := sendsToConversation(f, "conv1")
		if len(notices) != 1 || !strings.Contains(notices[0], "用户个人普通待办") || !strings.Contains(notices[0], "切勿静默自动关闭") {
			t.Fatalf("personal parent closeout wake lost boundary guidance: %q", notices)
		}
		if todoNow(s, parent.ID).DoneAt != nil {
			t.Fatal("plain personal parent was silently auto-completed")
		}
	})
}

func TestParentCloseoutIdempotentAcrossSweepsRestartAndReopen(t *testing.T) {
	st := &memStore{}
	s1, f1 := newHeldParentCloseoutService(t, st)
	ctx := context.Background()

	parent := createRequestAndPiece(t, s1, "conv1", "Container parent", "", "", nil)
	c1 := createRequestAndPiece(t, s1, "conv1", "Child 1", "", parent.ID, nil)
	if err := s1.failTodo(ctx, c1.ID, "node offline"); err != nil {
		t.Fatal(err)
	}
	sendPendingPRConflicts(t, s1)
	if got := sendsToConversation(f1, "conv1"); len(got) != 1 || !strings.Contains(got[0], "node offline") {
		t.Fatalf("expected 1 start_failed parent_closeout wake, got %q", got)
	}
	c1Failed := todoNow(s1, c1.ID)
	key := wakeDeliveryKey(superviseSignal{Todo: parent.ID, Kind: sigParentCloseout, Key: parentCloseoutKey(parent, []Todo{c1Failed})})
	requireTodoDeliveryState(t, s1, key, todoruntime.Acked())

	s1.sweepParentCloseout(ctx)
	sendPendingPRConflicts(t, s1)
	if got := sendsToConversation(f1, "conv1"); len(got) != 1 {
		t.Fatalf("repeated sweep duplicated parent_closeout wake: %d", len(got))
	}
	s2, f2 := newHeldParentCloseoutService(t, st)
	parentCopy := todoNow(s1, parent.ID)
	s2.todos.mu.Lock()
	s2.todos.loaded, s2.todos.todos = true, map[string]*Todo{parent.ID: &parentCopy, c1.ID: &c1Failed}
	s2.todos.mu.Unlock()
	s2.sweepParentCloseout(ctx)
	sendPendingPRConflicts(t, s2)
	if got := sendsToConversation(f2, "conv1"); len(got) != 0 {
		t.Fatalf("restarted service re-emitted duplicate parent_closeout wake: %q", got)
	}

	if _, _, ok, err := s2.reopenFailedTodo(ctx, c1.ID); err != nil || !ok {
		t.Fatalf("reopenFailedTodo: ok=%v err=%v", ok, err)
	}
	mustComplete(t, s2, c1.ID)
	sendPendingPRConflicts(t, s2)
	if got := sendsToConversation(f2, "conv1"); len(got) != 1 || !strings.Contains(got[0], "均已完成。") {
		t.Fatalf("reopened child completion did not trigger fresh all-done wake: %q", got)
	}

	c2 := createRequestAndPiece(t, s2, "conv1", "Child 2", "", parent.ID, nil)
	mustComplete(t, s2, c2.ID)
	sendPendingPRConflicts(t, s2)
	if got := sendsToConversation(f2, "conv1"); len(got) != 2 || !strings.Contains(got[1], c2.Title) {
		t.Fatalf("new completed child set did not trigger fresh parent_closeout wake: %q", got)
	}
	mustComplete(t, s2, parent.ID)
	s2.sweepParentCloseout(ctx)
	sendPendingPRConflicts(t, s2)
	if got := sendsToConversation(f2, "conv1"); len(got) != 2 {
		t.Fatalf("closed parent woke again: %q", got)
	}
}
