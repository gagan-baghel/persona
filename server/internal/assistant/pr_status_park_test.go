//go:build !assistant_shard || assistant_repo_pr

package assistant

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMaintenanceCompactionKeepsExternalPRPark(t *testing.T) {
	s, f, task := newSupervisedService(t)
	holdDigest(s)
	ctx := t.Context()
	args := externalPRParkArgs(externalPRSource)
	args["evidence"].(map[string]any)["pr_event"] = "terminal_or_review"
	if _, err := reviewErr(s, task.ID, args); err != nil {
		t.Fatal(err)
	}
	if _, err := s.updateTaskRuntime(ctx, task.ID, func(_ Todo, stage *todoStage) (bool, error) {
		stage.Phase = assistantwire.TaskPhaseWaiting
		stage.WaitState = &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitExternal, Target: assistantwire.TaskWaitTarget{Kind: assistantwire.WaitTargetPR, Ref: externalPRSource}}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	row := turnRow(proto.StatusDone, 1, "")
	row.Agent = "agy"
	nodeListed(s, f, row)
	work := workMark(s, task.ID)
	started := time.Now().UTC()
	row.Status, row.State = proto.StatusWorking, proto.StateWorking
	row.Compaction = &proto.Compaction{State: proto.CompactionRunning, StartedAt: started}
	nodeListed(s, f, row)
	drain := make(chan struct{})
	s.inOrder(func() { close(drain) })
	<-drain
	if !workMark(s, task.ID).Equal(work) || todoNow(s, task.ID).Supervision.parking() == nil {
		t.Fatal("compaction started task work or cleared the park")
	}
	finished := started.Add(time.Second)
	row = turnRow(proto.StatusDone, 2, "")
	row.Agent, row.UpdatedAt = "agy", finished
	row.Compaction = &proto.Compaction{State: proto.CompactionDone, StartedAt: started, FinishedAt: &finished}
	f.setItems(proto.Item{ID: "compact-end", Kind: "turn_duration", TS: finished})
	nodeListed(s, f, row)
	sweeps(t, s, task.ID, 1)
	stillTurns(t, "maintenance compaction", turnCounts{}, s, task.ID, f)
	if got := todoNow(s, task.ID); got.Supervision.parking() == nil || got.WaitState == nil || slices.Contains(pendingKinds(s, task.ID), sigIdle) || pendingReviewSignal(s, task.ID) {
		t.Fatal("compaction completion changed the park or queued a task signal")
	}
	s.deploy.forge = &statusForge{status: TodoPRStatus{State: "merged"}}
	s.sweepPRStatuses(ctx, finished)
	if got := todoNow(s, task.ID); got.Supervision.State != reviewPending || !pendingReviewSignal(s, task.ID) {
		t.Fatalf("merge did not wake the parked task: %s", got.Supervision.State)
	}
	row.Status, row.State = proto.StatusWorking, proto.StateWorking
	row.UpdatedAt = finished.Add(time.Second)
	nodeListed(s, f, row)
	startTaken(t, s, task.ID, work)
}

func TestParkWaitsOnRecordedSource(t *testing.T) {
	const source = "https://github.com/example/app/pull/12"
	for _, tc := range []struct {
		name, kind, waiting, url string
		ready, want              bool
	}{
		{"recorded source", "merge_review", parkSomeoneElse, source, true, true},
		{"canonical object", "merge_review", parkSomeoneElse, "https://GitHub.com/Example/App/pull/12/?tab=checks#discussion", true, true},
		{"different repository", "merge_review", parkSomeoneElse, "https://github.com/example/other/pull/12", true, false},
		{"different number", "merge_review", parkSomeoneElse, "https://github.com/example/app/pull/120", true, false},
		{"different provider", "merge_review", parkSomeoneElse, "https://git.example.org/example/app/-/merge_requests/12", true, false},
		{"missing source", "merge_review", parkSomeoneElse, "", true, false},
		{"path is not the object", "merge_review", parkSomeoneElse, source + "/files", true, false},
		{"source embedded in another URL", "merge_review", parkSomeoneElse, "https://example.org/redirect/" + source, true, false},
		{"not ready", "merge_review", parkSomeoneElse, source, false, false},
		{"person reply", "person_reply", parkSomeoneElse, "", false, false},
		{"external event", "external_event", parkExternalEvent, source, false, false},
		{"date", "date", parkDate, "", false, false},
		{"inconsistent kind", "merge_review", parkExternalEvent, source, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &TaskReview{
				WaitingOn: tc.waiting, Reason: "PR #12: " + source,
				Evidence: &ParkEvidence{Kind: tc.kind, URL: tc.url, Ready: tc.ready},
			}
			if got := parkWaitsOnPR(r, source); got != tc.want {
				t.Fatalf("recorded source match = %v, want %v", got, tc.want)
			}
		})
	}
	if !parkWaitsOnPR(&TaskReview{WaitingOn: parkSomeoneElse, Reason: "Waiting for PR #12"}, source) {
		t.Fatal("a legacy park lost its reason-based compatibility")
	}
}

func TestPRStatusRecordedWaitUsesEvidence(t *testing.T) {
	const source = "https://github.com/example/app/pull/12"
	for _, tc := range []struct {
		name, terminal, kind, bound, reason string
		wake                                bool
	}{
		{"merge without prose link", "merged", "merge_review", source, "Waiting for the named review", true},
		{"close without prose link", "closed", "merge_review", source, "Waiting for the named review", true},
		{"different source despite prose", "merged", "merge_review", "https://github.com/example/other/pull/12", "Waiting for " + source, false},
		{"person despite prose", "merged", "person_reply", "", "Waiting for a reply about " + source, false},
		{"external event despite prose", "merged", "external_event", source, "Waiting for deployment after " + source, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, task := newSupervisedService(t)
			holdDigest(s)
			ctx := context.Background()
			s.setTaskStage(ctx, task.ID, "review", source)
			a := mergePark(source)
			a["reason"] = tc.reason
			if tc.kind != "merge_review" {
				a["waiting_on"] = parkSomeoneElse
				if tc.kind == "external_event" {
					a["waiting_on"] = parkExternalEvent
				}
			}
			a["evidence"] = testParkEvidence(tc.kind, "external reviewer", tc.bound, "The recorded dependency changes")
			if _, err := reviewErr(s, task.ID, a); err != nil {
				t.Fatal(err)
			}
			before := todoNow(s, task.ID).Supervision.parking().At
			s.deploy.forge = &statusForge{status: TodoPRStatus{State: tc.terminal}}
			s.sweepPRStatuses(ctx, time.Now())
			got := todoNow(s, task.ID)
			if (got.Supervision.State == reviewPending) != tc.wake || pendingReviewSignal(s, task.ID) != tc.wake {
				t.Fatalf("wake = %q, queued = %v, want %v", got.Supervision.State, pendingReviewSignal(s, task.ID), tc.wake)
			}
			if got.DoneAt != nil || len(got.Supervision.Reviews) != 1 || !got.Supervision.Reviews[0].At.Equal(before) {
				t.Fatal("observing a terminal PR completed the task or replaced its wait history")
			}
		})
	}
}

type parkedResponseForge struct {
	fakeForge
	beforeResponse func()
	state          string
}

func (f *parkedResponseForge) PRStatus(context.Context, string, int) (TodoPRStatus, error) {
	if park := f.beforeResponse; park != nil {
		f.beforeResponse, f.state = nil, "open" // park's own admission check still sees the PR open
		park()
		f.state = "merged" // the in-flight response and every later sweep see it merged
	}
	return TodoPRStatus{State: f.state}, nil
}

func TestPRStatusRecordedWaitRejectsInFlightReplacement(t *testing.T) {
	const source = "https://github.com/example/app/pull/12"
	for i, name := range []string{"first park while request is in flight", "same source parked again while request is in flight"} {
		repark := i == 1
		t.Run(name, func(t *testing.T) {
			s, _, task := newSupervisedService(t)
			holdDigest(s)
			ctx := context.Background()
			s.setTaskStage(ctx, task.ID, "review", source)
			park := func() {
				t.Helper()
				if _, err := reviewErr(s, task.ID, mergePark(source)); err != nil {
					t.Fatal(err)
				}
			}
			if repark {
				park()
			}
			s.deploy.forge = &parkedResponseForge{beforeResponse: park}
			now := time.Now()
			s.sweepPRStatuses(ctx, now)
			got := todoNow(s, task.ID)
			if got.Supervision.State != reviewParked || pendingReviewSignal(s, task.ID) {
				t.Fatalf("an old in-flight response resolved the new wait: %+v", got.Supervision)
			}
			at := got.Supervision.parking().At
			// A new observation of that same terminal state reconciles the new wait; no new transition is needed.
			s.sweepPRStatuses(ctx, now.Add(deployRecheck))
			got = todoNow(s, task.ID)
			if got.Supervision.State != reviewPending || !pendingReviewSignal(s, task.ID) || !got.Supervision.Reviews[len(got.Supervision.Reviews)-1].At.Equal(at) {
				t.Fatalf("a post-park observation did not resolve the recorded wait: %+v", got.Supervision)
			}
		})
	}
}

func TestPRStatusRecordedWaitRejectsOlderFacts(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	ctx := context.Background()
	const source = "https://github.com/example/app/pull/12"
	s.setTaskStage(ctx, task.ID, "review", source)
	if _, err := reviewErr(s, task.ID, mergePark(source)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.applyPRStatus(ctx, todoNow(s, task.ID), TodoPRStatus{URL: source, State: "open", HeadOID: "new-head", CheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := s.applyPRStatus(ctx, todoNow(s, task.ID), TodoPRStatus{URL: source, State: "merged", HeadOID: "old-head", CheckedAt: now.Add(-time.Minute)}); err != nil {
		t.Fatal(err)
	}
	got := todoNow(s, task.ID)
	if got.PRStatus.State != "open" || got.PRStatus.HeadOID != "new-head" || got.Supervision.State != reviewParked || pendingReviewSignal(s, task.ID) {
		t.Fatalf("older facts replaced the newer open observation or woke its wait: %+v", got)
	}
}

func TestPRStatusRecordedEarlierSourceWaitsForAllPRs(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	ctx, now := context.Background(), time.Now()
	const first, last = "https://github.com/example/app/pull/11", "https://github.com/example/app/pull/12"
	s.setTaskStage(ctx, task.ID, "review", first)
	s.setTaskStage(ctx, task.ID, "review", last)
	a := mergePark(first)
	a["reason"] = "Waiting for the recorded review"
	if _, err := reviewErr(s, task.ID, a); err != nil {
		t.Fatal(err)
	}
	f := &prsForge{byNumber: map[int]TodoPRStatus{11: {State: "merged"}, 12: {State: "open"}}}
	s.deploy.forge = f
	s.sweepPRStatuses(ctx, now)
	got := todoNow(s, task.ID)
	if got.Supervision.State != reviewParked || pendingReviewSignal(s, task.ID) {
		t.Fatalf("a bound PR merging bypassed another open PR: %+v", got.Supervision)
	}
	if f := prFacts(got, first); f == nil || f.CheckedAt.Before(got.Supervision.parking().At) {
		t.Fatal("a source read for the captured wait was timestamped before that wait")
	}
	f.byNumber[12] = TodoPRStatus{State: "merged"}
	s.sweepPRStatuses(ctx, now.Add(deployRecheck))
	if got := todoNow(s, task.ID); got.Supervision.State != reviewPending || !pendingReviewSignal(s, task.ID) || f.calls[11] != 1 {
		t.Fatalf("the last PR did not reconcile the already terminal recorded source: %+v, calls %v", got.Supervision, f.calls)
	}
}

func TestPRStatusRecordedWaitRechecksAPreParkTerminalSource(t *testing.T) {
	s, _, task := newSupervisedService(t)
	holdDigest(s)
	ctx := context.Background()
	const first, last = "https://github.com/example/app/pull/11", "https://github.com/example/app/pull/12"
	s.setTaskStage(ctx, task.ID, "review", first)
	s.setTaskStage(ctx, task.ID, "review", last)
	old := time.Now().Add(-time.Hour)
	for _, status := range []TodoPRStatus{
		{URL: first, State: "merged", CheckedAt: old},
		{URL: last, State: "open", CheckedAt: old},
	} {
		if err := s.applyPRStatus(ctx, todoNow(s, task.ID), status); err != nil {
			t.Fatal(err)
		}
	}
	a := mergePark(first)
	a["reason"] = "Waiting for the recorded review"
	if _, err := reviewErr(s, task.ID, a); err != nil {
		t.Fatal(err)
	}
	// The recorded source reopened after its old terminal observation. The other PR's merge is not its event.
	f := &prsForge{byNumber: map[int]TodoPRStatus{11: {State: "open"}, 12: {State: "merged"}}}
	s.deploy.forge = f
	now := time.Now()
	s.sweepPRStatuses(ctx, now)
	got := todoNow(s, task.ID)
	if f.calls[11] != 1 || got.Supervision.State != reviewParked || pendingReviewSignal(s, task.ID) {
		t.Fatalf("a pre-park terminal fact resolved a reopened bound source: state %q, calls %v", got.Supervision.State, f.calls)
	}
	f.byNumber[11] = TodoPRStatus{State: "merged"}
	s.sweepPRStatuses(ctx, now.Add(deployRecheck))
	if got := todoNow(s, task.ID); got.Supervision.State != reviewPending || !pendingReviewSignal(s, task.ID) {
		t.Fatalf("the rechecked bound source did not resolve on its own terminal event: %+v", got.Supervision)
	}
}

func TestPRStatusRecordedSourceDoesNotDisplaceOtherPolledPRs(t *testing.T) {
	const prefix = "https://github.com/example/app/pull/"
	now := time.Now()
	task := Todo{
		PRURL: prefix + "17",
		PRs:   []string{prefix + "11", prefix + "12", prefix + "13", prefix + "14", prefix + "15", prefix + "16", prefix + "17"},
		OtherPRs: []TodoPRStatus{
			{URL: prefix + "11", State: "merged", CheckedAt: now.Add(-time.Hour)},
		},
		Supervision: &Supervision{State: reviewParked, Reviews: []TaskReview{{
			At: now, Verdict: reviewParked, WaitingOn: parkSomeoneElse,
			Evidence: &ParkEvidence{Kind: "merge_review", URL: prefix + "11", Ready: true},
		}}},
	}
	want := []string{prefix + "17", prefix + "16", prefix + "15", prefix + "14", prefix + "13", prefix + "11"}
	if got := polledPRs(task); !slices.Equal(got, want) {
		t.Fatalf("the bound source displaced an ordinary open/unknown PR: %v, want %v", got, want)
	}
}

func TestPRStatusRecordedWaitRecoversAfterLedgerFailure(t *testing.T) {
	database := &ledgerDown{DB: taskRecoveryDatabase(t)}
	s, _, task := newSupervisedServiceOn(t, overrideDB(database.DB, database))
	holdDigest(s)
	ctx := context.Background()
	const source = "https://github.com/example/app/pull/12"
	s.setTaskStage(ctx, task.ID, "review", source)
	if _, err := reviewErr(s, task.ID, mergePark(source)); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.applyPRStatus(ctx, todoNow(s, task.ID), TodoPRStatus{URL: source, State: "open", CheckedAt: now}); err != nil {
		t.Fatal(err)
	}
	database.down.Store(true)
	if err := s.applyPRStatus(ctx, todoNow(s, task.ID), TodoPRStatus{URL: source, State: "merged", CheckedAt: now.Add(time.Minute)}); err == nil {
		t.Fatal("expected the supervision write to fail")
	}
	before := todoNow(s, task.ID)
	if before.PRStatus.State != "merged" || before.Supervision.State != reviewParked || pendingReviewSignal(s, task.ID) {
		t.Fatalf("failed ledger write lost the saved observation or published a wake: %+v", before)
	}
	database.down.Store(false)
	again, _ := restartedOn(t, overrideDB(database.DB, database))
	quietDigest(again) // the recovered review hands work back and goes at once (#22427): keep it pending to read it
	if err := again.ensureTodosLoaded(ctx); err != nil {
		t.Fatal(err)
	}
	again.deploy.forge = &statusForge{status: TodoPRStatus{State: "merged"}}
	again.sweepPRStatuses(ctx, now.Add(2*deployRecheck))
	got := todoNow(again, task.ID)
	if got.Supervision.State != reviewPending || got.DoneAt != nil || !slices.Equal(pendingKinds(again, task.ID), []string{sigReview}) {
		t.Fatalf("saved terminal facts were not reconciled after restart: %+v, signals %v", got.Supervision, pendingKinds(again, task.ID))
	}
	if len(got.Supervision.Reviews) != 1 || !got.Supervision.Reviews[0].At.Equal(before.Supervision.parking().At) || got.Supervision.Reviews[0].Evidence.URL != source {
		t.Fatal("recovery replaced the recorded wait or its evidence")
	}
	again.sweepPRStatuses(ctx, now.Add(3*deployRecheck))
	if !slices.Equal(pendingKinds(again, task.ID), []string{sigReview}) {
		t.Fatalf("a repeated terminal observation queued another logical wake: %v", pendingKinds(again, task.ID))
	}
	rows, err := database.DB.ListTodoSupervision(ctx)
	if err != nil || len(rows) != 1 || rows[0].State != reviewPending {
		t.Fatalf("recovered review was not persisted: %+v, %v", rows, err)
	}
}

func TestAutomaticExactMergeWakeWithOtherDeliveryOutstanding(t *testing.T) {
	st := &todoReadyRepoStore{memStore: &memStore{}}
	s, _, task := newPRConflictTask(t, st)
	holdDigest(s)
	ctx := context.Background()
	const reference = "https://github.com/example/app/pull/10"
	const other = "https://github.com/example/app/pull/11"
	const source = "https://github.com/example/app/pull/12"
	s.setTaskStage(ctx, task.ID, "review", reference)
	s.setTaskStage(ctx, task.ID, "review", other)
	s.setTaskStage(ctx, task.ID, "review", source)
	st.setRepo(task.ID, repository.TaskSet{TodoID: task.ID, Repositories: []repository.TaskRepository{{
		RepoID: "app", Links: []repository.TaskLink{
			{Kind: "pull_request", CanonicalURL: source, Role: repository.LinkRoleDelivery},
			{Kind: "pull_request", CanonicalURL: reference, Role: repository.LinkRoleReference},
			{Kind: "pull_request", CanonicalURL: other, Role: repository.LinkRoleDelivery},
		},
	}}})
	at := time.Now().UTC()
	_, _, err := s.updateSupervision(ctx, task.ID, func(v *Supervision) bool {
		v.State = reviewParked
		v.Reviews = append(v.Reviews, TaskReview{At: at, Until: at.Add(time.Hour), Verdict: reviewParked,
			WaitingOn: parkExternalEvent, Reason: "Waiting for the published pull request to merge",
			Automatic: &automaticPark{}, Evidence: &ParkEvidence{Kind: parkExternalEvent, URL: source}})
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	held := todoNow(s, task.ID)
	if err := s.applyPRStatus(ctx, held, TodoPRStatus{URL: source, State: "merged", CheckedAt: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	got := todoNow(s, task.ID)
	if got.PRStatus == nil || got.PRStatus.State != "merged" {
		t.Fatalf("merge was not saved: %+v", got.PRStatus)
	}
	if got.Supervision.State != reviewPending || !pendingReviewSignal(s, task.ID) || got.DoneAt != nil {
		t.Fatalf("the bound merge must request review while the task stays open: state=%s", got.Supervision.State)
	}
}

func TestRuntimeProviderWaitSkipsHistoricalReference(t *testing.T) {
	const reference = "https://github.com/example/app/pull/10"
	const source = "https://github.com/example/app/pull/12"
	now := time.Now()
	stage := todoStage{
		PR: source, PRStatus: &TodoPRStatus{URL: source, State: "merged"},
		PRs: []string{reference}, EarlierPRStatus: map[string]TodoPRStatus{
			reference: {URL: reference, State: "open", Checks: "pending"},
		},
		Phase: assistantwire.TaskPhaseWaiting, ObservedWait: true, WaitState: &assistantwire.TaskWaitState{
			WaitingOn: assistantwire.WaitExternal, Target: assistantwire.TaskWaitTarget{Kind: assistantwire.WaitTargetPR, Ref: reference},
		},
	}
	stage.refreshRuntimeFromProviders(now, runtimeInputs{gate: func() string { return deliveryGateMerged }, excluded: map[string]bool{reference: true}}, source)
	if stage.Phase != assistantwire.TaskPhaseReviewing || stage.WaitState != nil || stage.Delivery.State != deliveryMerged {
		t.Fatalf("a reference was treated as pending delivery: phase=%s wait=%+v delivery=%+v", stage.Phase, stage.WaitState, stage.Delivery)
	}
}
