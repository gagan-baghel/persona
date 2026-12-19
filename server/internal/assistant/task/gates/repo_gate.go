package gates

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// RepoPR is a single delivery pull request observation belonging to a bound repository.
type RepoPR struct {
	URL       string
	State     string // "open", "merged", "closed", or "" (unobserved)
	Draft     bool
	Review    string // "approved", "changes_requested", "required", "pending", or ""
	Checks    string // "success", "failure", "pending", "none", or ""
	Conflicts bool
}

// Repo is one bound repository's delivery gate input for RepoGate.
type Repo struct {
	RepoKey   string   // deterministic canonical identifier (e.g. canonical URL or repo ID)
	RepoLabel string   // human-readable repository name (e.g. "owner/repo")
	IsTarget  bool     // true when the repo has delivery/default links or no links; false for reference-only repos
	PRs       []RepoPR // delivery PRs belonging to this repository
}

type repoGateEval struct {
	severity int
	state    assistantwire.TodoRepoGateState
	repo     string
	pr       string
	reason   string
}

const (
	gateSeverityReady           = 0
	gateSeverityMissingPR       = 1
	gateSeverityChecksPending   = 2
	gateSeverityAwaitingReview  = 3
	gateSeverityBlockedChanges  = 4
	gateSeverityBlockedConflict = 5
	gateSeverityBlockedCI       = 6
)

// RepoGate computes a deterministic weakest-link ("barrel rule") delivery gate summary
// across a to-do's bound repositories. Reference-only repositories (IsTarget == false) are counted
// in ReferenceCount and strictly ignored for blocking and readiness calculations.
// Returns nil when repos is empty.
func RepoGate(repos []Repo) *assistantwire.RepoGate {
	gate, _ := AssessDelivery(repos)
	return gate
}

// AssessDelivery reports readiness for review or merge, and the PRs proving that every target has merged.
func AssessDelivery(repos []Repo) (*assistantwire.RepoGate, []string) {
	if len(repos) == 0 {
		return nil, nil
	}

	var targetCount, readyCount, refCount int
	var worst *repoGateEval
	var merged []string
	var mergedTargets int

	for _, repo := range repos {
		if !repo.IsTarget {
			refCount++
			continue
		}
		targetCount++
		ev, repoMerged := evaluateTargetRepo(repo)
		if len(repoMerged) > 0 {
			mergedTargets++
			merged = append(merged, repoMerged...)
		}
		if ev.severity == gateSeverityReady {
			readyCount++
			continue
		}
		if worst == nil || isWeakerEval(ev, *worst) {
			cp := ev
			worst = &cp
		}
	}

	if targetCount == 0 {
		return &assistantwire.RepoGate{
			State:          assistantwire.TodoRepoGateStateReferenceOnly,
			TargetCount:    0,
			ReadyCount:     0,
			ReferenceCount: refCount,
			Reason:         "reference_only",
		}, nil
	}

	if worst == nil {
		if mergedTargets != targetCount {
			merged = nil
		}
		return &assistantwire.RepoGate{
			State:          assistantwire.TodoRepoGateStateReady,
			TargetCount:    targetCount,
			ReadyCount:     readyCount,
			ReferenceCount: refCount,
			Reason:         "all_targets_ready",
		}, merged
	}

	return &assistantwire.RepoGate{
		State:          worst.state,
		TargetCount:    targetCount,
		ReadyCount:     readyCount,
		ReferenceCount: refCount,
		BlockingRepo:   worst.repo,
		BlockingPr:     worst.pr,
		Reason:         worst.reason,
	}, nil
}

func evaluateTargetRepo(repo Repo) (repoGateEval, []string) {
	name := strings.TrimSpace(repo.RepoLabel)
	if name == "" {
		name = strings.TrimSpace(repo.RepoKey)
	}

	var worst *repoGateEval
	activeOrMerged := 0
	var merged []string

	for _, pr := range repo.PRs {
		state := strings.ToLower(strings.TrimSpace(pr.State))
		if state == "closed" {
			continue
		}
		activeOrMerged++
		if state == "merged" {
			merged = append(merged, pr.URL)
		}
		ev := evaluateTargetPR(name, pr)
		if worst == nil || isWeakerEval(ev, *worst) {
			cp := ev
			worst = &cp
		}
	}

	if activeOrMerged == 0 {
		return repoGateEval{
			severity: gateSeverityMissingPR,
			state:    assistantwire.TodoRepoGateStateMissingPr,
			repo:     name,
			reason:   "missing_pr",
		}, nil
	}
	if len(merged) != activeOrMerged {
		merged = nil
	}
	return *worst, merged
}

func evaluateTargetPR(repoName string, pr RepoPR) repoGateEval {
	url := strings.TrimSpace(pr.URL)
	state := strings.ToLower(strings.TrimSpace(pr.State))
	review := strings.ToLower(strings.TrimSpace(pr.Review))
	checks := strings.ToLower(strings.TrimSpace(pr.Checks))

	if state == "merged" || state == "ready" {
		return repoGateEval{
			severity: gateSeverityReady,
			state:    assistantwire.TodoRepoGateStateReady,
			repo:     repoName,
			pr:       url,
		}
	}

	if isRepoGateCheckFailure(checks) {
		return repoGateEval{
			severity: gateSeverityBlockedCI,
			state:    assistantwire.TodoRepoGateStateBlockedCi,
			repo:     repoName,
			pr:       url,
			reason:   "ci_failed",
		}
	}
	if pr.Conflicts {
		return repoGateEval{
			severity: gateSeverityBlockedConflict,
			state:    assistantwire.TodoRepoGateStateBlockedConflict,
			repo:     repoName,
			pr:       url,
			reason:   "merge_conflicts",
		}
	}
	if review == "changes_requested" {
		return repoGateEval{
			severity: gateSeverityBlockedChanges,
			state:    assistantwire.TodoRepoGateStateBlockedChanges,
			repo:     repoName,
			pr:       url,
			reason:   "changes_requested",
		}
	}
	if pr.Draft {
		return repoGateEval{
			severity: gateSeverityAwaitingReview,
			state:    assistantwire.TodoRepoGateStateAwaitingReview,
			repo:     repoName,
			pr:       url,
			reason:   "draft_pr",
		}
	}
	if review == "required" || review == "review_required" || review == "pending" {
		return repoGateEval{
			severity: gateSeverityAwaitingReview,
			state:    assistantwire.TodoRepoGateStateAwaitingReview,
			repo:     repoName,
			pr:       url,
			reason:   "review_required",
		}
	}
	if checks == "pending" {
		return repoGateEval{
			severity: gateSeverityChecksPending,
			state:    assistantwire.TodoRepoGateStateChecksPending,
			repo:     repoName,
			pr:       url,
			reason:   "checks_pending",
		}
	}
	if review == "approved" && (checks == "success" || checks == "none") {
		return repoGateEval{
			severity: gateSeverityReady,
			state:    assistantwire.TodoRepoGateStateReady,
			repo:     repoName,
			pr:       url,
		}
	}
	return repoGateEval{
		severity: gateSeverityChecksPending,
		state:    assistantwire.TodoRepoGateStateChecksPending,
		repo:     repoName,
		pr:       url,
		reason:   "pr_open",
	}
}

func isRepoGateCheckFailure(checks string) bool {
	switch checks {
	case "failure", "error", "cancelled", "timed_out", "action_required", "startup_failure", "stale":
		return true
	default:
		return false
	}
}

// isWeakerEval reports whether candidate should beat current as the weakest link:
// strictly higher severity wins; ties break deterministically by lexicographically smallest
// repository label, then PR URL, then reason.
func isWeakerEval(candidate, current repoGateEval) bool {
	if candidate.severity != current.severity {
		return candidate.severity > current.severity
	}
	if candidate.repo != current.repo {
		return candidate.repo < current.repo
	}
	if candidate.pr != current.pr {
		return candidate.pr < current.pr
	}
	return candidate.reason < current.reason
}

// OpenNonDraftPR reports whether g represents at least one open non-draft delivery PR on a target repository.
// Draft PRs, missing PRs, reference-only repos and ready/merged gates return false.
func OpenNonDraftPR(g *assistantwire.RepoGate) bool {
	if g == nil || g.TargetCount <= 0 || strings.EqualFold(strings.TrimSpace(g.Reason), "draft_pr") {
		return false
	}
	switch g.State {
	case assistantwire.TodoRepoGateStateBlockedCi, assistantwire.TodoRepoGateStateBlockedConflict,
		assistantwire.TodoRepoGateStateBlockedChanges, assistantwire.TodoRepoGateStateAwaitingReview,
		assistantwire.TodoRepoGateStateChecksPending:
		return true
	default:
		return false
	}
}

// RepoGateWait is the "waiting on a PR" a to-do shows for gate g: the blocking repository and PR, and why it blocks;
// nil unless OpenNonDraftPR(g).
func RepoGateWait(g *assistantwire.RepoGate) *assistantwire.TodoWait {
	if !OpenNonDraftPR(g) {
		return nil
	}
	var blocker assistantwire.TodoWaitPRBlocker
	switch g.State {
	case assistantwire.TodoRepoGateStateBlockedConflict:
		blocker = assistantwire.TodoWaitPRBlockerConflicts
	case assistantwire.TodoRepoGateStateBlockedChanges:
		blocker = assistantwire.TodoWaitPRBlockerChangesRequested
	case assistantwire.TodoRepoGateStateBlockedCi:
		blocker = assistantwire.TodoWaitPRBlockerChecksFailing
	case assistantwire.TodoRepoGateStateAwaitingReview:
		blocker = assistantwire.TodoWaitPRBlockerReviewRequired
	case assistantwire.TodoRepoGateStateChecksPending:
		if strings.EqualFold(strings.TrimSpace(g.Reason), "checks_pending") {
			blocker = assistantwire.TodoWaitPRBlockerChecksPending
		}
	}
	return projection.RepoGateWait(strings.TrimSpace(g.BlockingRepo), strings.TrimSpace(g.BlockingPr), blocker)
}
