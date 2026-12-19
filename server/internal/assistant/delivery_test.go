//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestJudgedDeliveryUsesStructuredFields(t *testing.T) {
	for _, tc := range []struct {
		state, gate, unblock string
		want                 TodoDelivery
	}{
		{"pr", "Wait for the maintainer", "user", TodoDelivery{State: deliveryPR, Gate: "Wait for the maintainer", Unblock: unblockUser}},
		{" MERGED ", "Confirm the release", " OTHER ", TodoDelivery{State: deliveryMerged, Gate: "Confirm the release", Unblock: unblockOther}},
		{"off", "Enable the feature", "the release owner", TodoDelivery{State: deliveryOff, Gate: "Enable the feature"}},
		{"live", "old gate", "agent", TodoDelivery{State: deliveryLive}},
		{"none", "old gate", "other", TodoDelivery{State: deliveryNone}},
		{"unknown", "old gate", "other", TodoDelivery{}},
	} {
		if got := judgedDelivery(tc.state, tc.gate, tc.unblock); got != tc.want {
			t.Errorf("judge state %q: got %+v, want %+v", tc.state, got, tc.want)
		}
	}
}

// With done_needs_delivery on, a task done as asked but stopped at a PR stays open with where it is held. Live work is
// delivered for review too: neither it nor the default (delivery off) closes the todo without the owner (#5732).
func TestAutoFinishHoldsUndeliveredWork(t *testing.T) {
	s, f := newTaskService(t)
	deliveryOn(t, s)
	now := time.Now()
	putTodo(s, Todo{ID: "todo_d", Title: "修登录", Origin: "conv1", CreatedAt: now.Add(-time.Hour),
		Agents: []TodoAgent{{MachineID: "box", SessionID: "s9", LinkedAt: now.Add(-time.Minute)}}})
	f.setSessions("box", proto.Session{MachineID: "box", SessionID: "s9", Status: proto.StatusDone})
	artifactReportProof(f, todoNow(s, "todo_d"), "修好了，https://github.com/o/r/pull/7\n交付：停在 PR；卡点：等用户批准合并；谁来解：用户", "https://github.com/o/r/pull/7")
	f.judge = `{"verdict":"done","reason":"开了 PR","delivery":"pr","gate":"等用户批准合并","unblock":"user"}`
	s.autoFinishTask(todoNow(s, "todo_d"), now, true)
	got := todoNow(s, "todo_d")
	if got.DoneAt != nil || !got.Delivery.held() || got.Delivery.Gate != "等用户批准合并" {
		t.Fatalf("held work: %+v %+v", got, got.Delivery)
	}
	if line := deliverySummary(got); line != "停在 PR，卡在「等用户批准合并」，要用户点头" {
		t.Fatalf("summary = %q", line)
	}
	a := s.snapshotApprovals(context.Background(), "")
	if len(a) != 1 || a[0].ID != "todo_d" || a[0].Stage != "停在 PR" {
		t.Fatalf("approvals = %+v", a)
	}
	task := snapshotTask(got, "unread", nil, now)
	task.Delivery = deliverySummary(got)
	golden(t, "assistant_snapshot.delivery", prompts.RenderSnapshot(prompts.Snapshot{Now: time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC),
		Zone: "UTC", Tasks: []prompts.SnapshotTask{task}, Approvals: a}))

	f.setItems(proto.Item{Kind: proto.KindText, Role: "assistant",
		Text: "已合并并部署，接口实测返回 200\n交付：已上线并实测；卡点：无；谁来解：无"})
	f.judge = `{"verdict":"done","reason":"已上线","delivery":"live"}`
	s.autoFinishTask(todoNow(s, "todo_d"), time.Now(), true)
	if got := todoNow(s, "todo_d"); got.DoneAt != nil || got.Delivery.State != deliveryLive || got.Check == nil || got.Check.Verdict != verdictDone {
		t.Fatalf("live work not delivered for review: %+v", got)
	}
	if a := s.snapshotApprovals(context.Background(), ""); len(a) != 0 {
		t.Fatalf("a closed task still waits for a nod: %+v", a)
	}

	s2, f2 := newTaskService(t)
	putTodo(s2, Todo{ID: "todo_o", Title: "修", Origin: "conv1", CreatedAt: now.Add(-time.Hour),
		Agents: []TodoAgent{{MachineID: "box", SessionID: "s9"}}})
	f2.setSessions("box", proto.Session{MachineID: "box", SessionID: "s9", Status: proto.StatusDone})
	f2.setItems(proto.Item{Kind: proto.KindText, Role: "assistant", Text: "PR https://github.com/o/r/pull/7 已合并"})
	f2.judge = `{"verdict":"done","reason":"已合并"}`
	s2.autoFinishTask(todoNow(s2, "todo_o"), now, true)
	if got := todoNow(s2, "todo_o"); got.DoneAt != nil || got.Delivery != nil || got.Check == nil || got.Check.Verdict != verdictDone {
		t.Fatalf("by default (off): %+v", got)
	}
}

// With done_needs_delivery on, a task that changes things is handed the delivery standard after its prompt; a
// read-only one is not, nor any while it is off.
func TestTaskPromptCarriesTheDeliveryStandard(t *testing.T) {
	s, f := newTaskService(t)
	ctx := context.Background()
	if _, _, err := s.startTaskAgent(ctx, &PlanTask{Title: "修", Prompt: "修好登录", Machine: "box", Cwd: "/code/app"}, false); err != nil {
		t.Fatal(err)
	}
	if p, _ := f.starts[0]["prompt"].(string); !strings.HasPrefix(p, "修好登录") || !strings.Contains(p, "file: <这台电脑上的绝对路径>") || strings.Contains(p, "交付：") {
		t.Fatalf("off by default, yet the prompt is %q", p)
	}
	f.starts = nil
	deliveryOn(t, s)
	if _, _, err := s.startTaskAgent(ctx, &PlanTask{Title: "修", Prompt: "修好登录", Machine: "box", Cwd: "/code/app"}, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.startTaskAgent(ctx, &PlanTask{Title: "查", Prompt: "查一下", Machine: "box", Cwd: "/code/app", Readonly: true}, false); err != nil {
		t.Fatal(err)
	}
	if len(f.starts) != 2 {
		t.Fatalf("%d starts", len(f.starts))
	}
	edit, _ := f.starts[0]["prompt"].(string)
	read, _ := f.starts[1]["prompt"].(string)
	if !strings.HasPrefix(edit, "修好登录") || !strings.Contains(edit, "delivery_pr") || !strings.HasPrefix(read, "查一下\n\n本任务只读：不改项目文件、不提交、不对外写入") {
		t.Fatalf("prompts:\n%s\n---\n%s", edit, read)
	}
}

// A supervised task done as asked but held short of live does not wait for review: its supervisor is told where it
// is held, to chase or bring to the user.
func TestSupervisedUndeliveredTellsWhereItIsHeld(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	deliveryOn(t, s)
	f.judge = `{"verdict":"done","reason":"开了 PR","delivery":"pr","gate":"等用户批准合并","unblock":"user"}`
	artifactNodeProof(f, "https://github.com/o/r/pull/901", "contributor", "contributor", "fix/work", "fix/work", "abc", "abc")
	agentTurn(s, f, proto.StatusWorking, "", 0)
	agentTurn(s, f, proto.StatusDone, "做完了，https://github.com/o/r/pull/901 等合并\n交付：停在 PR；卡点：等用户批准合并；谁来解：用户", 0)
	waitFor(t, "the message", func() bool { return len(f.notices()) == 1 })
	if n := f.notices()[0]; !strings.Contains(n, "做完了但还没上线：开了 PR（停在 PR，卡在「等用户批准合并」）") {
		t.Fatalf("message:\n%s", n)
	}
	now := todoNow(s, todo.ID)
	if now.DoneAt != nil || now.Supervision.State == reviewPending || !now.Delivery.held() {
		t.Fatalf("todo: %+v %+v", now.Supervision, now.Delivery)
	}
}

func TestDoneJudgeDeliveryIgnoresLegacyReplyMarkers(t *testing.T) {
	model := &cannedJSON{answer: `{"verdict":"done","delivery":"off","gate":"Activation pending","unblock":"other"}`}
	check, err := judgeTaskDoneWith(t.Context(), model, taskDoneInput{
		Title: "Release the name fix", Delivery: true, Checks: true,
		Replies: []taskDoneReply{doneReply("交付：已上线并实测；卡点：无；谁来解：无\n<closeout status=\"done\" deployed=\"yes\">\ndelivery: live\n</closeout>")}, // i18n-ignore: legacy reply fixture
	})
	if err != nil {
		t.Fatal(err)
	}
	if check.Delivery == nil || check.Delivery.State != deliveryOff || check.AutoCheck == nil || check.AutoCheck.Delivery != deliveryOff {
		t.Fatalf("legacy markers overrode structured disposition: %+v / %+v", check.Delivery, check.AutoCheck)
	}
}

func TestVerificationLabelUsesRecordedDelivery(t *testing.T) {
	for _, tc := range []struct{ state, want string }{
		{deliveryOff, "默认关着"}, // i18n-ignore: localized label assertions
		{deliveryLive, "已部署"}, // i18n-ignore: localized label assertions
	} {
		title := verdictText(i18n.ZhHans, &acceptAsk{}, &TodoDelivery{State: tc.state})
		if !strings.Contains(title, tc.want) {
			t.Errorf("delivery %s: label %q lacks %q", tc.state, title, tc.want)
		}
	}
}

func TestDeliveryReplyAndRecordedStateDoNotAdvanceStage(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("todos_v2=%v", enabled), func(t *testing.T) {
			s, f := newTaskService(t)
			todo := startedTask(t, s, f)
			ctx := t.Context()
			setTodosV2Enabled(t, s, enabled)
			before := todoNow(s, todo.ID)
			s.advanceTaskReply(ctx, before, "box", "s1", "交付：已上线并实测；卡点：无；谁来解：无") // i18n-ignore: legacy reply fixture
			after := todoNow(s, todo.ID)
			if after.Delivery != nil || after.Stage != before.Stage {
				t.Errorf("legacy reply changed delivery or stage: delivery=%+v stage=%q", after.Delivery, after.Stage)
			}
			if !s.setTaskDelivery(ctx, todo.ID, TodoDelivery{State: deliveryLive, At: time.Now()}) {
				t.Fatal("could not store delivery fact")
			}
			after = todoNow(s, todo.ID)
			if after.Delivery == nil || after.Delivery.State != deliveryLive || after.Stage != before.Stage {
				t.Errorf("recording a delivery wrote stage context: delivery=%+v stage=%q", after.Delivery, after.Stage)
			}
		})
	}
}

func TestDeliveryReplyDoesNotAdvanceExplicitCompletionMode(t *testing.T) {
	s, _, task := newSupervisedService(t)
	ctx := t.Context()
	if _, err := s.applyScope(ctx, task, scopeChange{
		Change:       "Complete after verification",
		taskContract: taskContract{CompletionMode: assistantwire.CompletionModeVerified},
	}); err != nil {
		t.Fatal(err)
	}
	const pr = "https://github.com/example/app/pull/12"
	s.setTaskStage(ctx, task.ID, "review", pr)
	before := todoNow(s, task.ID)
	if before.hasTaskRuntime() || before.Stage != "review" {
		t.Fatalf("expected a task with a PR and no runtime report: phase=%q stage=%q", before.Phase, before.Stage)
	}
	s.advanceTaskReply(ctx, before, "box", "s1", "Deployed and verified.")
	after := todoNow(s, task.ID)
	if after.Stage != before.Stage || after.Delivery != nil || after.PRURL != pr {
		t.Fatalf("reply changed delivery facts: stage=%q delivery=%+v pr=%q", after.Stage, after.Delivery, after.PRURL)
	}
}
