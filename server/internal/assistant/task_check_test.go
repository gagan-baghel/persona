//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// judgedTask starts an agent turn on box/s1 that stops with text and judge answer.
func judgedTask(t *testing.T, s *Service, f *fakeHub, text, judge string) (Todo, time.Time) {
	t.Helper()
	todo := startedTask(t, s, f)
	s.taskWorking(context.Background(), "box", "s1", startRow{})
	s.tasks.mu.Lock()
	work := s.tasks.working[todo.ID]
	s.tasks.mu.Unlock()
	f.judge = judge
	if text == "" {
		f.setItems()
	} else {
		f.setItems(proto.Item{Kind: proto.KindText, Role: "assistant", Text: text})
	}
	f.setSessions("box", proto.Session{MachineID: "box", SessionID: "s1", Status: proto.StatusDone})
	return todoNow(s, todo.ID), work
}

func keptCheck(s *Service, id string) *TodoCheck {
	return s.todoStages(context.Background())[id].Check
}

// TestAutoFinishKeepsTheCheck verifies automatic judgments persist on the todo without closing it (#5732).
func TestAutoFinishKeepsTheCheck(t *testing.T) {
	for _, tc := range []struct {
		name, locale, text, judge string
		delivery, closed          bool
		verdict, reason           string
	}{
		{name: "done", text: "PR 已合并", judge: `{"verdict":"done","reason":"PR 已合并"}`, verdict: verdictDone, reason: "PR 已合并"},
		{name: "done without a reason", locale: "en", text: "Merged", judge: `{"verdict":"done","reason":""}`, verdict: verdictDone, reason: "Done"},
		{name: "not done", text: "还差两处", judge: `{"verdict":"not_done","reason":"还差两处没改"}`, verdict: verdictNotDone, reason: "还差两处没改"},
		{name: "waiting", locale: "en", text: "Waiting for CI", judge: `{"verdict":"waiting","reason":"Waiting for CI"}`, verdict: verdictWaiting, reason: "Waiting for CI"},
		{name: "needs the user", text: "要你选", judge: `{"verdict":"needs_user","reason":"等你选方案"}`, verdict: verdictNeedsUser, reason: "等你选方案"},
		{name: "a made-up verdict", text: "嗯", judge: `{"verdict":"maybe","reason":"看不出"}`, verdict: verdictUnsure, reason: "看不出"},
		{name: "undelivered", text: "开了 PR https://github.com/o/r/pull/7", delivery: true, judge: `{"verdict":"done","reason":"开了 PR","delivery":"pr","gate":"等合并","unblock":"user"}`, verdict: verdictUndelivered, reason: "开了 PR"},
		{name: "no reply", locale: "ja", verdict: verdictUnsure, reason: "エージェントの返信を読めませんでした"},
		{name: "cut off", locale: "en", text: "API Error: 529 overloaded", verdict: verdictNotDone, reason: "Interrupted by a model service error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := newTaskService(t)
			f.hello.Locale = tc.locale
			if tc.delivery {
				deliveryOn(t, s)
			}
			todo, work := judgedTask(t, s, f, tc.text, tc.judge)
			s.autoFinishTask(todo, work, true)
			got := todoNow(s, todo.ID)
			if c := got.Check; c == nil || c.Verdict != tc.verdict || c.Reason != tc.reason || !c.WorkSince.Equal(work) || c.At.Before(work) {
				t.Fatalf("check = %+v, want %s %q since %v", c, tc.verdict, tc.reason, work)
			}
			if kept := keptCheck(s, todo.ID); kept == nil || !reflect.DeepEqual(*kept, *got.Check) {
				t.Fatalf("kept check = %+v, on the todo %+v", kept, got.Check)
			}
			if closed := got.DoneAt != nil; closed != tc.closed || tc.closed && got.DoneReason != tc.reason {
				t.Fatalf("closed = %v (%q), want %v", closed, got.DoneReason, tc.closed)
			}
		})
	}
}

func TestEnsureDeliveryEvidenceReusesCurrentBinding(t *testing.T) {
	report := &assistantwire.DeliveryVerification{SchemaVersion: 1, Binding: "review:current"}
	if got := ensureDeliveryEvidence(context.Background(), &Service{}, Todo{Check: &TodoCheck{DeliveryVerification: report}}, "review:current", "", ""); got != report {
		t.Fatalf("fresh report = %p, want reused %p", got, report)
	}
}

func newDeliveryVerifyFixture(t *testing.T, prURL, sha string) (*Service, *fakeHub, Todo, *fakeForge, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	st := newMemRepoStore()
	s, f, todo := newSupervisedServiceOn(t, st)
	if _, err := st.SetTodoRepositoryLinks(context.Background(), todo.ID, "repo_o_r", repository.LinksInput{Links: []repository.LinkInput{{URL: prURL, Role: repository.LinkRoleDelivery}}}); err != nil {
		t.Fatal(err)
	}
	forge := &fakeForge{merged: true, sha: sha}
	s.deploy.forge = forge
	var commitCalls, gateCalls atomic.Int32
	f.answerNode(repositorywire.MethodDeliveryCommitExists, func(string, json.RawMessage) (any, error) {
		commitCalls.Add(1)
		return repositorywire.DeliveryCommitExistsResult{Exists: true, FullSHA: repositorywire.CommitOID(sha), HeadSHA: repositorywire.CommitOID(sha)}, nil
	})
	f.answerNode(repositorywire.MethodDeliveryGateStatus, func(string, json.RawMessage) (any, error) {
		gateCalls.Add(1)
		return repositorywire.DeliveryGateStatusResult{State: repositorywire.DeliveryGatePassed, Summary: "all passed", Output: "exit=0"}, nil
	})
	return s, f, todo, forge, &commitCalls, &gateCalls
}

func assertSingleVerifyAndReview(t *testing.T, s *Service, id string, forge *fakeForge, commitCalls, gateCalls *atomic.Int32, wantBinding string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"todo_id": id, "verdict": "rework", "note": "verify details"})
	if _, err := s.toolTaskReview(context.Background(), "conv1", raw); err != nil {
		t.Fatalf("toolTaskReview: %v", err)
	}
	forge.mu.Lock()
	prCalls := forge.calls
	forge.mu.Unlock()
	if prCalls != 1 || commitCalls.Load() != 1 || gateCalls.Load() != 1 {
		t.Fatalf("expected single verification pass, got forge=%d commit=%d gate=%d", prCalls, commitCalls.Load(), gateCalls.Load())
	}
	revs := todoNow(s, id).Supervision.Reviews
	if len(revs) == 0 || revs[len(revs)-1].DeliveryVerification == nil || len(revs[len(revs)-1].DeliveryVerification.Checks) != 3 || wantBinding != "" && revs[len(revs)-1].DeliveryVerification.Binding != wantBinding {
		t.Fatalf("review ledger delivery verification = %+v, want binding %q", revs, wantBinding)
	}
}

func TestEnsureDeliveryEvidenceApplyTaskDoneAndReviewReuse(t *testing.T) {
	ctx, sha := context.Background(), "0123456789abcdef0123456789abcdef01234567"
	s, f, todo, forge, commitCalls, gateCalls := newDeliveryVerifyFixture(t, "https://github.com/o/r/pull/42", sha)
	agentTurn(s, f, proto.StatusWorking, "", 0)
	f.setItems(proto.Item{Kind: proto.KindText, Role: "assistant", Text: "finished\ncommit: " + sha})
	agentTurn(s, f, proto.StatusDone, "finished\ncommit: "+sha, 0)
	waitFor(t, "review pending with delivery evidence", func() bool {
		cur := todoNow(s, todo.ID)
		return cur.Supervision.State == reviewPending && cur.Check != nil && cur.Check.DeliveryVerification != nil && len(f.notices()) >= 1
	})
	cur := todoNow(s, todo.ID)
	wantBinding := "review:" + reviewKey(cur.Supervision)
	if cur.Check.DeliveryVerification.Binding != wantBinding || keptCheck(s, todo.ID) == nil || keptCheck(s, todo.ID).DeliveryVerification.Binding != wantBinding {
		t.Fatalf("check = %+v, kept = %+v, want %q", cur.Check, keptCheck(s, todo.ID), wantBinding)
	}
	for _, want := range []string{"pr: verified", "gate: verified", "commit: verified"} {
		if !strings.Contains(f.notices()[0], want) {
			t.Fatalf("notice missing %q:\n%s", want, f.notices()[0])
		}
	}
	entry, ok, _ := s.digestEntryRecheck(ctx, superviseSignal{Todo: todo.ID, Kind: sigReview, Key: reviewKey(cur.Supervision), Detail: "done"}, "", false)
	if !ok || !strings.Contains(entry.DeliveryEvidence, "pr: verified") || !strings.Contains(entry.DeliveryEvidence, "gate: verified") {
		t.Fatalf("digest entry = %+v, ok=%v", entry, ok)
	}
	assertSingleVerifyAndReview(t, s, todo.ID, forge, commitCalls, gateCalls, wantBinding)
}

func TestEnsureDeliveryEvidenceReportDonePersistsAndReviewReuses(t *testing.T) {
	ctx, sha := context.Background(), "fedcba9876543210fedcba9876543210fedcba98"
	s, f, todo, forge, commitCalls, gateCalls := newDeliveryVerifyFixture(t, "https://github.com/o/r/pull/77", sha)
	f.setSessions("box", proto.Session{SessionID: "s1", MachineID: "box", Cwd: "/code/app", Status: proto.StatusDone})
	now, detail := time.Now().UTC().Truncate(time.Microsecond), "shipped, compare https://github.com/o/r/pull/9"
	s.noteProgress(ctx, todo.ID, TaskProgress{Kind: upReportDone, Text: detail, Evidence: []string{"commit: " + sha}, At: now})
	sig := superviseSignal{Todo: todo.ID, Kind: sigReport, Report: upReportDone, Key: now.Format(time.RFC3339Nano), At: now, Detail: detail, Evidence: []string{"commit: " + sha}}
	entry, ok, _ := s.digestEntryRecheck(ctx, sig, "", false)
	if !ok || !strings.Contains(entry.DeliveryEvidence, "pr: verified") || !strings.Contains(entry.DeliveryEvidence, "commit: verified") {
		t.Fatalf("report digest entry = %+v, ok=%v", entry, ok)
	}
	if cur := todoNow(s, todo.ID); cur.Check == nil || cur.Check.DeliveryVerification == nil {
		t.Fatalf("report digest did not persist check: %+v", cur.Check)
	}
	assertSingleVerifyAndReview(t, s, todo.ID, forge, commitCalls, gateCalls, "")
}

func TestDeliveryEvidenceRespectsExcludedAndForgottenPR(t *testing.T) {
	ctx, wrong, right := context.Background(), "https://github.com/o/r/pull/4", "https://github.com/o/r/pull/5"
	st, forge := newMemRepoStore(), &fakeForge{merged: true}
	s, _, todo := newSupervisedServiceOn(t, st)
	s.deploy.forge = forge
	s.setTaskStage(ctx, todo.ID, "review", wrong)
	_, _ = st.SetTodoRepositoryLinks(ctx, todo.ID, "repo_o_r", repository.LinksInput{Links: []repository.LinkInput{{URL: wrong, Role: repository.LinkRoleReference}}})
	if got := verifyDeliveryForTodo(ctx, s, todoNow(s, todo.ID), "", nil, nil); got != nil || forge.calls != 0 {
		t.Fatalf("excluded stage PR was verified: report=%+v calls=%d", got, forge.calls)
	}
	_, _ = st.SetTodoRepositoryLinks(ctx, todo.ID, "repo_o_r", repository.LinksInput{Links: []repository.LinkInput{{URL: wrong, Role: repository.LinkRoleReference}, {URL: right, Role: repository.LinkRoleDelivery}}})
	if got := verifyDeliveryForTodo(ctx, s, todoNow(s, todo.ID), "", nil, nil); got == nil || forge.calls != 1 || got.Checks[0].URL != right {
		t.Fatalf("expected only %s verified: report=%+v calls=%d", right, got, forge.calls)
	}
	stale := &assistantwire.DeliveryVerification{SchemaVersion: 1, Binding: "review:" + reviewKey(todo.Supervision)}
	s.storeTaskCheck(ctx, todo.ID, &TodoCheck{Verdict: verdictDone, Reason: "done", DeliveryVerification: stale})
	if err := s.forgetTaskPR(ctx, todo.ID, wrong, right); err != nil || todoNow(s, todo.ID).Check == nil || keptCheck(s, todo.ID) == nil || todoNow(s, todo.ID).Check.Verdict != verdictDone || todoNow(s, todo.ID).Check.DeliveryVerification != nil || keptCheck(s, todo.ID).DeliveryVerification != nil || reviewDeliveryEvidence(ctx, s, todoNow(s, todo.ID), false) != nil {
		t.Fatalf("forgetTaskPR kept stale evidence or dropped verdict: err=%v mem=%+v kept=%+v", err, todoNow(s, todo.ID).Check, keptCheck(s, todo.ID))
	}
	saveDeliveryEvidence(ctx, s, todo.ID, stale)
	if err := s.pruneTaskStagePRs(ctx, todo.ID, map[string]bool{normalizePRKey(right): true}); err != nil || todoNow(s, todo.ID).Check == nil || todoNow(s, todo.ID).Check.DeliveryVerification != nil || keptCheck(s, todo.ID) == nil || keptCheck(s, todo.ID).DeliveryVerification != nil {
		t.Fatalf("pruneTaskStagePRs kept stale evidence: err=%v mem=%+v kept=%+v", err, todoNow(s, todo.ID).Check, keptCheck(s, todo.ID))
	}
	_, _ = st.SetTodoRepositoryLinks(ctx, todo.ID, "repo_o_r", repository.LinksInput{})
	s.storeTaskCheck(ctx, todo.ID, &TodoCheck{DeliveryVerification: stale})
	s.setTaskStage(ctx, todo.ID, "review", wrong)
	if err := s.forgetTaskPR(ctx, todo.ID, wrong, ""); err != nil || todoNow(s, todo.ID).Check != nil || keptCheck(s, todo.ID) != nil {
		t.Fatalf("evidence-only check survived forgetTaskPR: err=%v mem=%+v kept=%+v", err, todoNow(s, todo.ID).Check, keptCheck(s, todo.ID))
	}
}

func TestAutoFinishWithoutAVerdictKeepsNoCheck(t *testing.T) {
	s, f := newTaskService(t)
	todo, work := judgedTask(t, s, f, "做好了", "")
	s.autoFinishTask(todo, work, true)
	if got := todoNow(s, todo.ID); got.Check != nil || got.DoneAt != nil {
		t.Fatalf("todo = %+v %+v", got, got.Check)
	}
}

func TestAutoFinishKeepsNoStaleCheck(t *testing.T) {
	s, f := newTaskService(t)
	todo, work := judgedTask(t, s, f, "还没做完", `{"verdict":"not_done","reason":"还差测试"}`)
	turned := false
	f.hookReads(receiptHooks{before: func(int) {
		if !turned {
			turned = true
			s.taskWorking(context.Background(), "box", "s1", startRow{})
		}
	}})
	s.autoFinishTask(todo, work, true)
	if got := todoNow(s, todo.ID); !turned || got.Check != nil || keptCheck(s, todo.ID) != nil {
		t.Fatalf("turned=%v stale check=%+v", turned, got.Check)
	}
}

func TestTaskCheckClearedByANewTurnAndAReopen(t *testing.T) {
	ctx := context.Background()
	s, f := newTaskService(t)
	todo, work := judgedTask(t, s, f, "还没做完", `{"verdict":"waiting","reason":"等 CI"}`)
	s.autoFinishTask(todo, work, true)
	if todoNow(s, todo.ID).Check == nil {
		t.Fatal("no check")
	}
	s.taskWorking(ctx, "box", "s1", startRow{})
	if got := todoNow(s, todo.ID); got.Check != nil || keptCheck(s, todo.ID) != nil || got.Stage != "develop" {
		t.Fatalf("after a new turn: %+v %+v", got.Check, keptCheck(s, todo.ID))
	}
	s2, f2 := newTaskService(t)
	todo, work = judgedTask(t, s2, f2, "PR 已合并", `{"verdict":"done","reason":"PR 已合并"}`)
	s2.autoFinishTask(todo, work, true)
	if got := todoNow(s2, todo.ID); got.DoneAt != nil || got.Check == nil || got.Check.Verdict != verdictDone {
		t.Fatalf("delivered: %+v %+v", got, got.Check)
	}
	if w := serve(s2, "PATCH", "/api/v1/todos/"+todo.ID, `{"done":true}`); w.Code != 200 || todoNow(s2, todo.ID).DoneAt == nil {
		t.Fatalf("close before reopen: %d %s", w.Code, w.Body)
	}
	if err := s2.reopenTodo(ctx, todo.ID); err != nil {
		t.Fatal(err)
	}
	if got := todoNow(s2, todo.ID); got.DoneAt != nil || got.Check != nil || keptCheck(s2, todo.ID) != nil {
		t.Fatalf("after a reopen: %+v %+v", got, got.Check)
	}
}

func TestSupervisedTaskKeepsTheCheck(t *testing.T) {
	s, f, todo := newSupervisedService(t)
	f.judge = `{"verdict":"waiting","reason":"等 App 审核"}`
	agentTurn(s, f, proto.StatusWorking, "", 0)
	agentTurn(s, f, proto.StatusDone, "已提交审核", 0)
	waitFor(t, "the check", func() bool { return todoNow(s, todo.ID).Check != nil })
	waitFor(t, "the supervisor's message", func() bool { return len(f.notices()) == 1 })
	if c, n := todoNow(s, todo.ID).Check, f.notices()[0]; c.Verdict != verdictWaiting || c.Reason != "等 App 审核" || !strings.Contains(n, "在等别人或别的事：等 App 审核") {
		t.Fatalf("check=%+v message:\n%s", c, n)
	}
	f.judge = `{"verdict":"done","reason":"PR 已合并"}`
	agentTurn(s, f, proto.StatusWorking, "", 0)
	if c := todoNow(s, todo.ID).Check; c != nil {
		t.Fatalf("a new turn kept the check: %+v", c)
	}
	agentTurn(s, f, proto.StatusDone, "PR 已合并", 0)
	waitFor(t, "the review", func() bool { return todoNow(s, todo.ID).Supervision.State == reviewPending })
	if got := todoNow(s, todo.ID); got.DoneAt != nil || got.Check == nil || got.Check.Verdict != verdictDone {
		t.Fatalf("todo = %+v %+v", got, got.Check)
	}
}

func TestTaskDoneJudgeAsksInTheUsersLanguage(t *testing.T) {
	for _, tc := range []struct{ locale, want string }{{"en", "用English写"}, {"ja", "用" + i18n.Lang("ja").Name() + "写"}, {"zh-Hans", ""}} {
		m := &cannedJSON{answer: `{"verdict":"waiting","reason":"Waiting for CI"}`}
		if _, err := judgeTaskDoneWith(context.Background(), m, taskDoneInput{Owner: "User", Language: answerLanguage(tc.locale), Title: "Fix login", Replies: []taskDoneReply{doneReply("PR open")}}); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(m.system, "写，说结果"); got != (tc.want != "") || tc.want != "" && !strings.Contains(m.system, tc.want) {
			t.Fatalf("%s: system prompt:\n%s", tc.locale, m.system)
		}
	}
}
