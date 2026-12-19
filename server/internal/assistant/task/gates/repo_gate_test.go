package gates

import (
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestRepoGateEmptyInput(t *testing.T) {
	if got := RepoGate(nil); got != nil {
		t.Fatalf("RepoGate(nil) = %+v, want nil", got)
	}
	if got := RepoGate([]Repo{}); got != nil {
		t.Fatalf("RepoGate(empty) = %+v, want nil", got)
	}
}

func TestRepoGateReferenceOnlyDoesNotBlock(t *testing.T) {
	repos := []Repo{
		{
			RepoKey:   "https://github.com/org/docs-ref",
			RepoLabel: "org/docs-ref",
			IsTarget:  false,
			PRs: []RepoPR{
				{URL: "https://github.com/org/docs-ref/pull/1", State: "open", Checks: "failure", Conflicts: true},
			},
		},
		{
			RepoKey:   "https://github.com/org/upstream-ref",
			RepoLabel: "org/upstream-ref",
			IsTarget:  false,
		},
	}
	want := &assistantwire.RepoGate{
		State:          assistantwire.TodoRepoGateStateReferenceOnly,
		TargetCount:    0,
		ReadyCount:     0,
		ReferenceCount: 2,
		Reason:         "reference_only",
	}
	if got := RepoGate(repos); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRepoGateIgnoresFailingReferenceReposWhenTargetsReady(t *testing.T) {
	repos := []Repo{
		{
			RepoKey:   "https://github.com/org/api",
			RepoLabel: "org/api",
			IsTarget:  true,
			PRs: []RepoPR{
				{URL: "https://github.com/org/api/pull/10", State: "merged"},
			},
		},
		{
			RepoKey:   "https://github.com/org/web",
			RepoLabel: "org/web",
			IsTarget:  true,
			PRs: []RepoPR{
				{URL: "https://github.com/org/web/pull/20", State: "open", Review: "approved", Checks: "success"},
			},
		},
		{
			RepoKey:   "https://github.com/org/reference-red",
			RepoLabel: "org/reference-red",
			IsTarget:  false,
			PRs: []RepoPR{
				{URL: "https://github.com/org/reference-red/pull/99", State: "open", Checks: "failure", Conflicts: true, Review: "changes_requested"},
			},
		},
		{
			RepoKey:   "https://github.com/org/reference-empty",
			RepoLabel: "org/reference-empty",
			IsTarget:  false,
		},
	}
	want := &assistantwire.RepoGate{
		State:          assistantwire.TodoRepoGateStateReady,
		TargetCount:    2,
		ReadyCount:     2,
		ReferenceCount: 2,
		Reason:         "all_targets_ready",
	}
	if got := RepoGate(repos); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestRepoGateWeakestLinkPriorityOrder(t *testing.T) {
	repoMissing := Repo{
		RepoKey: "k-missing", RepoLabel: "org/a-missing", IsTarget: true,
	}
	repoClosedOnly := Repo{
		RepoKey: "k-closed", RepoLabel: "org/b-closed", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/b-closed/pull/1", State: "closed"}},
	}
	repoOpen := Repo{
		RepoKey: "k-open", RepoLabel: "org/c-open", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/c-open/pull/2", State: "open"}},
	}
	repoChecksPending := Repo{
		RepoKey: "k-pending", RepoLabel: "org/d-pending", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/d-pending/pull/3", State: "open", Review: "approved", Checks: "pending"}},
	}
	repoDraft := Repo{
		RepoKey: "k-draft", RepoLabel: "org/e-draft", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/e-draft/pull/4", State: "open", Draft: true}},
	}
	repoReviewReq := Repo{
		RepoKey: "k-review", RepoLabel: "org/f-review", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/f-review/pull/5", State: "open", Review: "required", Checks: "success"}},
	}
	repoChanges := Repo{
		RepoKey: "k-changes", RepoLabel: "org/g-changes", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/g-changes/pull/6", State: "open", Review: "changes_requested", Checks: "success"}},
	}
	repoConflict := Repo{
		RepoKey: "k-conflict", RepoLabel: "org/h-conflict", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/h-conflict/pull/7", State: "open", Conflicts: true, Review: "changes_requested"}},
	}
	repoCIFail := Repo{
		RepoKey: "k-ci", RepoLabel: "org/i-ci", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/i-ci/pull/8", State: "open", Checks: "failure", Conflicts: true}},
	}
	repoReady := Repo{
		RepoKey: "k-ready", RepoLabel: "org/j-ready", IsTarget: true,
		PRs: []RepoPR{{URL: "https://github.com/org/j-ready/pull/9", State: "merged"}},
	}

	cases := []struct {
		name         string
		repos        []Repo
		wantState    assistantwire.TodoRepoGateState
		wantRepo     string
		wantPR       string
		wantReason   string
		wantTarget   int
		wantReady    int
		wantRefCount int
	}{
		{
			name:       "blocked_ci beats conflict and all others",
			repos:      []Repo{repoReady, repoMissing, repoChecksPending, repoReviewReq, repoChanges, repoConflict, repoCIFail},
			wantState:  assistantwire.TodoRepoGateStateBlockedCi,
			wantRepo:   "org/i-ci",
			wantPR:     "https://github.com/org/i-ci/pull/8",
			wantReason: "ci_failed",
			wantTarget: 7,
			wantReady:  1,
		},
		{
			name:       "blocked_conflict beats changes_requested",
			repos:      []Repo{repoReady, repoMissing, repoChecksPending, repoReviewReq, repoChanges, repoConflict},
			wantState:  assistantwire.TodoRepoGateStateBlockedConflict,
			wantRepo:   "org/h-conflict",
			wantPR:     "https://github.com/org/h-conflict/pull/7",
			wantReason: "merge_conflicts",
			wantTarget: 6,
			wantReady:  1,
		},
		{
			name:       "blocked_changes beats awaiting_review",
			repos:      []Repo{repoReady, repoMissing, repoChecksPending, repoDraft, repoReviewReq, repoChanges},
			wantState:  assistantwire.TodoRepoGateStateBlockedChanges,
			wantRepo:   "org/g-changes",
			wantPR:     "https://github.com/org/g-changes/pull/6",
			wantReason: "changes_requested",
			wantTarget: 6,
			wantReady:  1,
		},
		{
			name:       "awaiting_review draft beats checks_pending",
			repos:      []Repo{repoReady, repoMissing, repoChecksPending, repoDraft},
			wantState:  assistantwire.TodoRepoGateStateAwaitingReview,
			wantRepo:   "org/e-draft",
			wantPR:     "https://github.com/org/e-draft/pull/4",
			wantReason: "draft_pr",
			wantTarget: 4,
			wantReady:  1,
		},
		{
			name:       "awaiting_review required beats checks_pending",
			repos:      []Repo{repoReady, repoMissing, repoChecksPending, repoReviewReq},
			wantState:  assistantwire.TodoRepoGateStateAwaitingReview,
			wantRepo:   "org/f-review",
			wantPR:     "https://github.com/org/f-review/pull/5",
			wantReason: "review_required",
			wantTarget: 4,
			wantReady:  1,
		},
		{
			name:       "checks_pending beats missing_pr",
			repos:      []Repo{repoReady, repoMissing, repoChecksPending},
			wantState:  assistantwire.TodoRepoGateStateChecksPending,
			wantRepo:   "org/d-pending",
			wantPR:     "https://github.com/org/d-pending/pull/3",
			wantReason: "checks_pending",
			wantTarget: 3,
			wantReady:  1,
		},
		{
			name:       "open pr without approval counts as checks_pending over missing_pr",
			repos:      []Repo{repoReady, repoMissing, repoOpen},
			wantState:  assistantwire.TodoRepoGateStateChecksPending,
			wantRepo:   "org/c-open",
			wantPR:     "https://github.com/org/c-open/pull/2",
			wantReason: "pr_open",
			wantTarget: 3,
			wantReady:  1,
		},
		{
			name:       "missing_pr when target has no PRs",
			repos:      []Repo{repoReady, repoMissing},
			wantState:  assistantwire.TodoRepoGateStateMissingPr,
			wantRepo:   "org/a-missing",
			wantPR:     "",
			wantReason: "missing_pr",
			wantTarget: 2,
			wantReady:  1,
		},
		{
			name:       "closed-only PR treated as missing_pr",
			repos:      []Repo{repoReady, repoClosedOnly},
			wantState:  assistantwire.TodoRepoGateStateMissingPr,
			wantRepo:   "org/b-closed",
			wantPR:     "",
			wantReason: "missing_pr",
			wantTarget: 2,
			wantReady:  1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RepoGate(tc.repos)
			want := &assistantwire.RepoGate{
				State:          tc.wantState,
				TargetCount:    tc.wantTarget,
				ReadyCount:     tc.wantReady,
				ReferenceCount: tc.wantRefCount,
				BlockingRepo:   tc.wantRepo,
				BlockingPr:     tc.wantPR,
				Reason:         tc.wantReason,
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestRepoGateDeterministicTieBreakingAcrossOrders(t *testing.T) {
	repos := []Repo{
		{
			RepoKey:   "https://github.com/org/z-service",
			RepoLabel: "org/z-service",
			IsTarget:  true,
			PRs: []RepoPR{
				{URL: "https://github.com/org/z-service/pull/1", State: "open", Checks: "failure"},
			},
		},
		{
			RepoKey:   "https://github.com/org/a-service",
			RepoLabel: "org/a-service",
			IsTarget:  true,
			PRs: []RepoPR{
				{URL: "https://github.com/org/a-service/pull/9", State: "open", Checks: "failure"},
				{URL: "https://github.com/org/a-service/pull/2", State: "open", Checks: "failure"},
			},
		},
		{
			RepoKey:   "https://github.com/org/m-service",
			RepoLabel: "org/m-service",
			IsTarget:  true,
			PRs: []RepoPR{
				{URL: "https://github.com/org/m-service/pull/5", State: "merged"},
			},
		},
	}

	want := &assistantwire.RepoGate{
		State:          assistantwire.TodoRepoGateStateBlockedCi,
		TargetCount:    3,
		ReadyCount:     1,
		ReferenceCount: 0,
		BlockingRepo:   "org/a-service",
		BlockingPr:     "https://github.com/org/a-service/pull/2",
		Reason:         "ci_failed",
	}

	if got := RepoGate(repos); !reflect.DeepEqual(got, want) {
		t.Fatalf("forward order: got %+v, want %+v", got, want)
	}

	reversed := slices.Clone(repos)
	slices.Reverse(reversed)
	if got := RepoGate(reversed); !reflect.DeepEqual(got, want) {
		t.Fatalf("reverse order: got %+v, want %+v", got, want)
	}
}
