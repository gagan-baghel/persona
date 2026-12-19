//go:build !assistant_shard || assistant_todo

package assistant

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The gate states only the root's tests name (the rules in task/gates read the contract's constants).
const (
	repoGateReady         = assistantwire.TodoRepoGateStateReady
	repoGateReferenceOnly = assistantwire.TodoRepoGateStateReferenceOnly
)

func TestRepoGateInputsUseExplicitDeliveryLinks(t *testing.T) {
	const repoURL = "https://github.com/org/core"
	delivery := TodoPRStatus{URL: repoURL + "/pull/1", State: "merged"}
	reference := TodoPRStatus{URL: repoURL + "/pull/2", State: "open", Checks: "failure"}
	unlinked := TodoPRStatus{URL: repoURL + "/pull/3", State: "open", Checks: "failure"}
	bound := []repository.TaskRepository{{
		SourceSnapshot: repository.SourceSnapshot{Identity: repository.Identity{CanonicalURL: repoURL}},
		Links: []repository.TaskLink{
			{Kind: "pull_request", CanonicalURL: delivery.URL, Role: repository.LinkRoleDelivery},
			{Kind: "pull_request", CanonicalURL: reference.URL, Role: repository.LinkRoleReference},
		},
	}}
	want := []repoGatePR{{URL: delivery.URL, State: "merged"}}

	for _, tc := range []struct {
		name string
		todo Todo
	}{
		{"unlinked current observation", Todo{PRStatus: &unlinked, OtherPRs: []TodoPRStatus{delivery, reference}}},
		{"unlinked earlier observation", Todo{PRStatus: &delivery, OtherPRs: []TodoPRStatus{unlinked, reference}}},
		{"unlinked URL without observation", Todo{PRURL: unlinked.URL, OtherPRs: []TodoPRStatus{delivery, reference}}},
		{"same-repo reference", Todo{PRStatus: &delivery, OtherPRs: []TodoPRStatus{reference}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inputs := buildRepoGateInputs(tc.todo, bound)
			if len(inputs) != 1 || !inputs[0].IsTarget || !reflect.DeepEqual(inputs[0].PRs, want) {
				t.Fatalf("repo gate inputs = %+v, want one target with PRs %+v", inputs, want)
			}
		})
	}
}

func TestTodosV2RepoGateTracksDeliveryAcrossTargets(t *testing.T) {
	const apiPR = "https://github.com/org/api/pull/1"
	const webPR = "https://github.com/org/web/pull/2"
	bound := []repository.TaskRepository{
		{
			RepoID:         "api",
			SourceSnapshot: repository.SourceSnapshot{Identity: repository.Identity{Path: "org/api"}},
			Links:          []repository.TaskLink{{Kind: "pull_request", CanonicalURL: apiPR, Role: repository.LinkRoleDelivery}},
		},
		{
			RepoID:         "web",
			SourceSnapshot: repository.SourceSnapshot{Identity: repository.Identity{Path: "org/web"}},
		},
	}
	for _, tc := range []struct {
		name     string
		pr       *TodoPRStatus
		want     assistantwire.TodoRepoGateState
		blocking bool
		ready    int
	}{
		{name: "binding only", want: repoGateMissingPR, ready: 1},
		{name: "closed without merging", pr: &TodoPRStatus{URL: webPR, State: "closed", Checks: "failure"}, want: repoGateMissingPR, ready: 1},
		{name: "checks running", pr: &TodoPRStatus{URL: webPR, State: "open", Checks: "pending"}, want: repoGateChecksPending, blocking: true, ready: 1},
		{name: "checks failed", pr: &TodoPRStatus{URL: webPR, State: "open", Checks: "failure"}, want: repoGateBlockedCI, blocking: true, ready: 1},
		{name: "review required", pr: &TodoPRStatus{URL: webPR, State: "open", Review: "required", Checks: "success"}, want: repoGateAwaitingReview, blocking: true, ready: 1},
		{name: "merged", pr: &TodoPRStatus{URL: webPR, State: "merged"}, want: repoGateReady, ready: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bindings := slices.Clone(bound)
			if tc.pr != nil {
				bindings[1].Links = []repository.TaskLink{{Kind: "pull_request", CanonicalURL: webPR, Role: repository.LinkRoleDelivery}}
			}
			todo := Todo{PRStatus: tc.pr, OtherPRs: []TodoPRStatus{{URL: apiPR, State: "merged"}}}
			gate := projectRepoGate(todo, bindings)
			if gate == nil || gate.State != tc.want || gate.ReadyCount != tc.ready || gate.TargetCount != 2 {
				t.Fatalf("repo gate = %+v, want %s with %d/2 targets ready", gate, tc.want, tc.ready)
			}
			wantRepo, wantPR := "", ""
			if tc.blocking {
				wantRepo, wantPR = "org/web", webPR
			}
			if gate.BlockingRepo != wantRepo || gate.BlockingPr != wantPR || (repoGateProjection(gate) != nil) != tc.blocking {
				t.Fatalf("repo gate = %+v, want blocker %q %q", gate, wantRepo, wantPR)
			}
		})
	}
}

func TestTodosV2MergedPrerequisiteUsesTargetDeliveryBindings(t *testing.T) {
	st := &todoReadyRepoStore{memStore: &memStore{}}
	s, _ := newTodoReadyService(t, st)
	ctx := t.Context()
	setTodosV2Enabled(t, s, true)

	root := createRequestAndPiece(t, s, "conv1", "Rollout", "", "", nil)
	pre := createRequestAndPiece(t, s, "conv1", "Two-repository delivery", "", root.ID, nil)
	dep := createRequestAndPiece(t, s, "conv1", "Downstream work", "", root.ID, []string{pre.ID})
	const api = "https://github.com/example/api/pull/1"
	const web = "https://github.com/example/web/pull/2"
	const reference = "https://github.com/example/docs/pull/3"
	bound := []repository.TaskRepository{
		{RepoID: "api", Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: api}}},
		{RepoID: "web"},
		{RepoID: "docs", Links: []repository.TaskLink{{Kind: "pull_request", CanonicalURL: reference, Role: repository.LinkRoleReference}}},
	}
	st.setRepo(pre.ID, repository.TaskSet{Repositories: bound})
	s.setTaskStage(ctx, pre.ID, "review", api)
	if _, err := s.updateTaskRuntime(ctx, pre.ID, func(_ Todo, stage *todoStage) (bool, error) {
		stage.Phase = assistantwire.TaskPhaseReviewing
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	observe := func(url, state string) {
		t.Helper()
		if err := s.applyPRStatus(ctx, todoNow(s, pre.ID), TodoPRStatus{
			URL: url, State: state, CheckedAt: time.Now(), Review: "approved", Checks: "success",
		}); err != nil {
			t.Fatal(err)
		}
	}
	assert := func(wantGate assistantwire.TodoRepoGateState, wantMerged bool) {
		t.Helper()
		current := todoNow(s, pre.ID)
		if gate := projectRepoGate(current, bound); gate == nil || gate.State != wantGate {
			t.Fatalf("repo gate = %+v, want %s", gate, wantGate)
		}
		for _, task := range []PlanTask{{}, {UnlockStage: "merged"}} {
			got, err := s.taskTodoReadiness(ctx, dep, task)
			if err != nil || got.ready() != wantMerged {
				t.Fatalf("after readiness for unlock_stage %q = %+v, %v, want %v", task.UnlockStage, got, err, wantMerged)
			}
			if wantMerged && (len(got.prerequisites) != 1 || !slices.Equal(got.prerequisites[0].MergedPRs, []string{api, web})) {
				t.Fatalf("delivery evidence = %+v, want both target PRs", got.prerequisites)
			}
		}
	}
	observe(api, "merged")
	assert(repoGateMissingPR, false)
	if current := todoNow(s, pre.ID); current.Stage != "review" || current.Delivery == nil || current.Delivery.State != deliveryPR {
		t.Fatalf("single PR advanced partial delivery: stage=%q, delivery=%+v", current.Stage, current.Delivery)
	}

	// Old progress markers and an approved green PR still cannot establish a merge.
	s.setTaskStage(ctx, pre.ID, "verify", api)
	bound = slices.Clone(bound)
	bound[1].Links = []repository.TaskLink{{Kind: "pull_request", CanonicalURL: web}}
	st.setRepo(pre.ID, repository.TaskSet{Repositories: bound})
	s.setTaskStage(ctx, pre.ID, "review", web)
	observe(web, "open")
	assert(repoGateReady, false)
	observe(web, "closed")
	assert(repoGateMissingPR, false)
	observe(web, "open")
	observe(web, "merged")
	assert(repoGateReady, true)
}
