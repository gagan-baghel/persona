//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func TestTaskDoneSourceSurvivesTranscriptParsing(t *testing.T) {
	for _, wrapped := range []bool{true, false} {
		t.Run(map[bool]string{true: "rendered envelope", false: "context stripped"}[wrapped], func(t *testing.T) {
			s, f := newTaskService(t)
			todo := startedTask(t, s, f)
			ctx := context.Background()
			s.superviseTodo(ctx, todo.ID, "conv1", []string{"Login test passes"}, 0)
			s.taskWorking(ctx, "box", "s1", startRow{})
			text := prompts.RenderSideConversation("Did you handle a separate parser problem?")
			if !wrapped {
				text = "<persona-context>Source: another conversation.</persona-context>\n<persona-side-conversation />\nDid you handle a separate parser problem?"
			}
			line, _ := json.Marshal(map[string]any{"type": "user", "uuid": "synthetic-user", "message": map[string]any{"role": "user", "content": text}})
			items := transcript.ParseLine(1, line, &transcript.Meta{})
			if len(items) != 1 || !wrapped && strings.Contains(items[0].Text, "<persona-context") {
				t.Fatalf("unexpected parsed context: %+v", items)
			}
			items = append(items, proto.Item{Kind: proto.KindText, Role: "assistant", Text: "已告知另一会话：本会话未处理该问题"}) // i18n-ignore: synthetic regression answer
			f.setItems(items...)
			f.setSessions("box", proto.Session{MachineID: "box", SessionID: "s1", Status: proto.StatusDone})
			f.judge = `{"verdict":"done","reason":"The last reply answered the question"}`
			s.taskTurnEnded(ctx, "box", "s1")
			if todoNow(s, todo.ID).Supervision.State == reviewPending {
				t.Fatal("parsed side conversation incorrectly entered pending review")
			}
		})
	}
}

func TestTaskDonePreservesTurnSourceBeforeClipping(t *testing.T) {
	s, f := newTaskService(t)
	todo := startedTask(t, s, f)
	ask := strings.Repeat("a", 1200) + `<persona-context kind="side-conversation">Another task's question</persona-context>` + strings.Repeat("b", 1200)
	f.setItems(proto.Item{Kind: proto.KindText, Role: "user", From: "peer-agent", Text: ask},
		proto.Item{Kind: proto.KindText, Role: "assistant", Text: "Another session was informed; the task was not handled here."})
	replies, blocked, _ := s.taskReplies(context.Background(), todo)
	if !blocked || len(replies) != 1 || replies[0].From != "peer-agent" || replies[0].Source != "peer" {
		t.Fatalf("source lost: blocked=%v replies=%+v", blocked, replies)
	}
	if strings.Contains(replies[0].Ask, "side-conversation") {
		t.Fatal("fixture must clip the envelope away so metadata is essential")
	}
}

func TestTaskDoneSourceAllowsBackgroundWorkButKeepsQueuedPeer(t *testing.T) {
	for _, tc := range []struct {
		items       []proto.Item
		wantBlocked bool
	}{
		{items: []proto.Item{{Kind: proto.KindNotice, Role: "system", Wake: true}}},
		{items: []proto.Item{{Kind: proto.KindNotice, Role: "system", Task: &proto.TaskNote{}}}},
		{items: []proto.Item{{Kind: proto.KindNotice, Role: "user", Task: &proto.TaskNote{Kind: "shell"}}}},
		{items: []proto.Item{{Kind: proto.KindNotice, Role: "system", Injected: &proto.Injected{Kind: proto.InjectedSystem, State: "supervise"}}}, wantBlocked: true},
		{items: []proto.Item{{Kind: proto.KindText, Role: "user", Injected: &proto.Injected{Kind: proto.InjectedSystem, State: "inbox"}}}, wantBlocked: true},
		{items: []proto.Item{{Kind: proto.KindText, Role: "user", Injected: &proto.Injected{Kind: proto.InjectedFollowup, State: "wake"}}}},
		{items: []proto.Item{{Kind: proto.KindText, Role: "user", Text: prompts.RenderLimitFallbackContinue("English")}}},
		{items: []proto.Item{{Kind: proto.KindText, Role: "user", Injected: &proto.Injected{Kind: proto.InjectedFollowup, State: "limit_continue"}}, {Kind: proto.KindText, Role: "user", From: "peer-agent", Queued: true}}, wantBlocked: true},
		{items: []proto.Item{{Kind: proto.KindText, Role: "user", Text: "Continue the login fix"}, {Kind: proto.KindText, Role: "user", From: "peer-agent", Text: "Unrelated question", Queued: true}}, wantBlocked: true},
		{items: []proto.Item{{Kind: proto.KindNotice, Role: "system", Task: &proto.TaskNote{}}, {Kind: proto.KindText, Role: "user", From: "peer-agent", Text: "Unrelated question", Queued: true}}, wantBlocked: true},
	} {
		_, source := taskTurnSource(Todo{}, tc.items)
		if got := source != ""; got != tc.wantBlocked {
			t.Fatalf("blocked=%v, want %v: %+v", got, tc.wantBlocked, tc.items)
		}
	}
}

func TestTaskDonePromptsGolden(t *testing.T) {
	golden(t, "task_done", prompts.RenderTaskDone(prompts.TaskDone{Owner: "User"}))
	golden(t, "task_done.delivery", prompts.RenderTaskDone(prompts.TaskDone{Owner: "User", Delivery: true}))
	golden(t, "task_done.language", prompts.RenderTaskDone(prompts.TaskDone{Owner: "User", Language: "English"}))
	in := prompts.TaskDoneInput{Title: "Fix the login failure", Prompt: "Fix the login failure and test the correction.",
		Criteria: []string{"Login regression test passes"}, Replies: []prompts.TaskDoneReply{{Machine: "Computer", From: "peer-agent", Source: "peer",
			Ask: "Did this session fix the unrelated parser?", Text: "Another session was informed; this session did not handle that problem."}}}
	golden(t, "task_done.input", prompts.RenderTaskDoneInput(in))
}

func TestAutoDoneSkip(t *testing.T) {
	now := time.Now()
	reopened := now.Add(-time.Minute)
	for _, tc := range []struct {
		t      Todo
		work   time.Time
		worked bool
		want   string
	}{
		{Todo{}, now, true, "not_a_task"},
		{Todo{Origin: "c", DoneAt: &now}, now, true, "done"},
		{Todo{Origin: "c", ReopenedAt: &reopened}, now.Add(-2 * time.Minute), true, "reopened"},
		{Todo{Origin: "c", ReopenedAt: &reopened}, time.Time{}, false, "reopened"},
		{Todo{Origin: "c", ReopenedAt: &reopened}, now, true, ""},
		{Todo{Origin: "c"}, time.Time{}, false, ""},
	} {
		if got := autoDoneSkip(tc.t, tc.work, tc.worked); got != tc.want {
			t.Errorf("autoDoneSkip(%+v, worked %v) = %q, want %q", tc.t, tc.worked, got, tc.want)
		}
	}
}

func TestDoneSignals(t *testing.T) {
	for _, tc := range []struct {
		text      string
		pr, build bool
	}{
		{"PR https://github.com/o/r/pull/12 已合并", true, false},
		{"提了 https://github.com/o/r/pull/12，等 review", false, false},
		{"merged https://github.com/o/r/pull/12; TestFlight build 202611041200 is up", true, true},
		{"发了 TestFlight，构建号 1234", false, true},
		{"没有全改完", false, false},
	} {
		reply := doneReply(tc.text)
		reply.pr = "https://github.com/o/r/pull/12"
		got := doneSignals([]taskDoneReply{reply})
		if got.MergedPR != tc.pr || got.Build != tc.build {
			t.Errorf("doneSignals(%q) = %+v", tc.text, got)
		}
	}
	if s := clipMiddle(strings.Repeat("a", 10)+strings.Repeat("b", 10), 4); s != "aaaa\n…\nbbbb" {
		t.Fatalf("clipMiddle = %q", s)
	}
}

// A legacy task joins main supervision before its judgment is marked complete. While it cannot (its ledger write
// fails, or no main conversation is set) the turn stays unjudged and the task as it was, so the same completed work
// retries and reaches main review once the store recovers or a main is set, instead of stranding it.
func TestLegacyDoneRetriesUntilMainSupervisionTakesIt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T) (s *Service, block, unblock func())
	}{
		{"ledger write fails", func(t *testing.T) (*Service, func(), func()) {
			st := &ledgerDown{DB: todoTestDB(t)}
			st.down.Store(true)
			s, _ := newQuietServiceOn(t, overrideDB(st.DB, st))
			return s, func() {}, func() { st.down.Store(false) }
		}},
		{"no main conversation", func(t *testing.T) (*Service, func(), func()) {
			s, _ := newQuietService(t)
			return s, func() { setSettings(t, s, func(v *Settings) { v.Main = "" }) },
				func() { setSettings(t, s, func(v *Settings) { v.Main = "conv1" }) }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, block, unblock := tc.setup(t)
			ctx := context.Background()
			todo, err := s.createTodo(ctx, "Legacy delivery", "", "conv1", "")
			if err != nil {
				t.Fatal(err)
			}
			work := time.Now().UTC()
			if _, again := s.takeTurn(ctx, todo, turnRow(proto.StatusDone, 1, "delivered"), nil,
				turnClose{Key: "legacy-turn"}, true, work, turnDone); again {
				t.Fatal("the terminated test turn was already taken")
			}
			block()
			check := taskDoneCheck{Verdict: verdictDone, Reason: "delivered"}
			s.applyTaskDone(ctx, todo, work, true, check, nil)
			if e, ok := s.turnOf(ctx, todo.ID); !ok || e.Judged != nil {
				t.Fatalf("the turn was marked judged without main supervision: %+v, %v", e, ok)
			}
			if cur := todoNow(s, todo.ID); cur.DoneAt != nil || cur.Supervision != nil {
				t.Fatalf("the failed attach changed the legacy task: %+v", cur)
			}

			unblock()
			s.applyTaskDone(ctx, todo, work, true, check, nil)
			cur := todoNow(s, todo.ID)
			if cur.DoneAt != nil || cur.Supervision == nil || cur.Supervision.Supervisor != "conv1" || cur.Supervision.State != reviewPending {
				t.Fatalf("the retry did not reach main review: %+v", cur)
			}
			if e, ok := s.turnOf(ctx, todo.ID); !ok || e.Judged == nil {
				t.Fatalf("the successful retry did not record its judgment: %+v, %v", e, ok)
			}
		})
	}
}

// A task's own start prompt carries a conversation source since #26538 (so the node does not report it as the owner
// typing). The turn that answers it is the task's own work, not a side conversation: an Agent that finishes and
// reports in prose, without report_to_supervisor, is judged on its final reply.
func TestTaskDoneOwnStartPromptIsNotASideTurn(t *testing.T) {
	s, f := newTaskService(t)
	todo := startedTask(t, s, f)
	ctx := context.Background()
	s.superviseTodo(ctx, todo.ID, "conv1", []string{"Login test passes"}, 0)
	start := startsOf(f)[0]
	prompt, _ := start["prompt"].(string)
	id, _ := start["client_msg_id"].(string)
	if prompt == "" || !strings.HasPrefix(id, "task-start:") {
		t.Fatalf("unexpected start: %v", start)
	}
	// As the node hands the line back: its client id and source from the echo ledger (node/echo.go).
	f.setItems(proto.Item{Kind: proto.KindText, Role: "user", Text: prompt, ClientMsgID: id, Source: &proto.MessageSource{Kind: proto.SourceConversation}, TS: time.Now()},
		proto.Item{Kind: proto.KindText, Role: "assistant", Text: "Fixed the login crash in landscape and added a regression test; the login test passes."})
	replies, blocked, _ := s.taskReplies(ctx, todoNow(s, todo.ID))
	if blocked || len(replies) != 1 || replies[0].Source != "" {
		t.Fatalf("own start prompt read as a side turn: blocked=%v replies=%+v", blocked, replies)
	}
	f.judge = `{"verdict":"done","reason":"The login crash is fixed and tested"}`
	c, err := s.judgeTaskDone(ctx, todoNow(s, todo.ID))
	if err != nil || c.Verdict != verdictDone {
		t.Fatalf("judged %+v, %v; want done from the model's reading of the final reply", c, err)
	}
}

func TestTaskTurnSourceKeepsTheTaskOwnRoute(t *testing.T) {
	todo := Todo{Origin: "conv1", Notes: "Fix the login crash in landscape and add a test.", Supervision: &Supervision{Supervisor: "conv-lead"}}
	own := func(id string) *proto.MessageSource {
		return &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: id}
	}
	for _, tc := range []struct {
		name string
		item proto.Item
		want string
	}{
		{"task start", proto.Item{ClientMsgID: "task-start:k1", Source: own(""), Text: "Any start prompt"}, ""},
		{"start with an inline wait", proto.Item{ClientMsgID: "wait_1", Source: own(""), Text: todo.Notes + "\n\nWhen done, report."}, ""},
		{"handed by its own conversation", proto.Item{Source: own("conv1"), Text: "Please also check the tablet layout."}, ""},
		{"rework from its supervisor", proto.Item{Source: own("conv-lead"), Text: "The test is missing; add it."}, ""},
		{"another conversation", proto.Item{Source: own("conv2"), Text: "Did you handle a separate parser problem?"}, "side-conversation"},
		{"unnamed conversation, other words", proto.Item{ClientMsgID: "wait_2", Source: own(""), Text: "Did you handle a separate parser problem?"}, "side-conversation"},
	} {
		tc.item.Kind, tc.item.Role = proto.KindText, "user"
		if _, got := taskTurnSource(todo, []proto.Item{tc.item}); got != tc.want {
			t.Errorf("%s: source %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A real side turn stays open, and says why in words, not with the verdict's own name ("not done: not done").
func TestTaskDoneSideTurnSaysWhy(t *testing.T) {
	s, f := newTaskService(t)
	todo := startedTask(t, s, f)
	ctx := context.Background()
	s.superviseTodo(ctx, todo.ID, "conv1", []string{"Login test passes"}, 0)
	f.setItems(proto.Item{Kind: proto.KindText, Role: "user", Text: "Did you handle a separate parser problem?", Source: &proto.MessageSource{Kind: proto.SourceConversation, ConversationID: "conv2"}, TS: time.Now()},
		proto.Item{Kind: proto.KindText, Role: "assistant", Text: "No, this session did not touch the parser."})
	c, err := s.judgeTaskDone(ctx, todoNow(s, todo.ID))
	if err != nil || c.Verdict != verdictNotDone || c.reasonKey != checkReasonSideTurn || c.Reason == verdictWords[verdictNotDone] || c.Reason == "" {
		t.Fatalf("side turn judged %+v, %v", c, err)
	}
}
