package taskapp

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// PrepareReviewChecks cleans artifacts and updates raw in place for the review ledger.
// When returnedCriteria is present, checks outside the returned scope keep their prior evidence.
func PrepareReviewChecks(raw []assistantwire.ReviewCheck, returnedCriteria []db.TodoCriterion, cleanArtifacts func([]assistantwire.CriterionArtifact) ([]assistantwire.CriterionArtifact, error)) ([]assistantwire.ReviewCheck, error) {
	checks := make([]assistantwire.ReviewCheck, 0, len(raw))
	for i, c := range raw {
		for _, prior := range returnedCriteria {
			if SameCriterion(prior.Criterion, c.Criterion) && !prior.ReturnPending {
				c.Met = prior.State == "met" && !slices.ContainsFunc(prior.Artifacts, func(a assistantwire.CriterionArtifact) bool { return a.Stale })
				c.Evidence = prior.Evidence
				c.Artifacts = prior.Artifacts
				break
			}
		}
		var err error
		c.Artifacts, err = cleanArtifacts(c.Artifacts)
		if err != nil {
			return nil, err
		}
		raw[i] = c
		c.Criterion, c.Evidence = textfmt.Clip(textfmt.OneLine(c.Criterion), 200), textfmt.Clip(strings.TrimSpace(c.Evidence), 600)
		if c.Criterion != "" {
			checks = append(checks, c)
		}
	}
	return checks, nil
}

func DeliveryPRs(links []repository.TaskLink, stage []string, excluded map[string]bool, key func(string) string, isReview func(string) bool) []string {
	candidates := make([]string, 0, len(links)+len(stage))
	for _, raw := range stage {
		if url := strings.TrimSpace(raw); isReview(url) && !excluded[key(url)] {
			candidates = append(candidates, url)
		}
	}
	for _, link := range links {
		if !excluded[key(link.CanonicalURL)] {
			candidates = append(candidates, link.CanonicalURL)
		}
	}
	return CollectDeliveryPRs(candidates, key)
}

func DeliverySnapshotKeys(urls []string, normalize func(string) string) []string {
	var keys []string
	for _, raw := range urls {
		if url := strings.TrimSpace(raw); url != "" {
			keys = append(keys, cmp.Or(normalize(url), url))
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func RequiresDeliveryPR(mode assistantwire.CompletionMode) bool {
	return mode != "" && mode != assistantwire.CompletionModeInherit
}

// codeDeliveryWords match a code delivery asked for in a task's title, goal or done_when: a pull or merge request, a
// merge into a main line, a commit, a branch, Git, a repository or source code, in the owner's or the planner's words.
var codeDeliveryWords = lazyre.New(`(?i)(?:(?-i:\bPRs?\b|\bMRs?\b)|pull[ -]?requests?|merge[ -]?requests?|\bmerged?[ \t]+(?:in)?to[ \t]+(?:the[ \t]+)?(?:main|master|upstream|trunk)\b|\bcommit(?:s|ted)?\b|\bbranch(?:es)?\b|\bgit\b|\brepo(?:s|sitory|sitories)?\b|source[ \t]+code|code[ \t]+change|codebase|合入|合并(?:到|至|进|入)|代码|仓库|分支|コード|リポジトリ|ブランチ|コミット|マージ|プルリク)`) // i18n-ignore: task text supplied by the owner

// CodeDeliveryAsked reports whether any of texts (a task's title, goal and done_when) asks for a code delivery. It is
// one of the facts that keep an explicit completion contract's PR requirement (#36757): it can only add that
// requirement, never waive it, so a word it misses is still caught by the task's repositories, PRs and working tree.
func CodeDeliveryAsked(texts ...string) bool {
	for _, text := range texts {
		if codeDeliveryWords.MatchString(text) {
			return true
		}
	}
	return false
}

func CheckPRWithoutDeploymentTarget(taskID, pr, gate string, mode assistantwire.CompletionMode, merged bool) error {
	if !merged {
		if gate == DeliveryGateLive {
			return NotLiveError(taskID, pr, "unmerged", nil)
		}
		return NotMergedError(taskID, pr)
	}
	if mode == assistantwire.CompletionModeVerified {
		return NotLiveError(taskID, pr, "unverified", nil)
	}
	return nil
}

func CheckReviewPR(taskID, pr, gate string, mode assistantwire.CompletionMode, status repository.ReviewStatus) error {
	if gate != DeliveryGateOff {
		return CheckPRWithoutDeploymentTarget(taskID, pr, gate, mode, status.Merged())
	}
	if status.Merged() || status.State == repository.ReviewOpen && (mode == assistantwire.CompletionModeDraft || mode == assistantwire.CompletionModeReady && status.DraftKnown && !status.Draft) {
		return nil
	}
	return fmt.Errorf("task %s is not accepted: %s does not prove %s delivery. Verify an open PR (explicitly non-draft for ready) or a merged PR and retry task_review", taskID, pr, mode)
}
