package inboxview

import (
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// Pure classification of PR review/comment text: whether a review is routine/acknowledgment (informational)
// or carries a failure or other actionable finding. These rules are shared by the PR feedback book and the
// PR-status router and live here so the assistant root package keeps shrinking (#34981).

const (
	prCheckStatusPrefix    = `(?:(?:all )?ci(?: checks?| status)?|all checks|checks|(?:all )?tests|test suite|build|lint)(?:: ?| (?:has |have |is |are )?)`
	prCoverageStatusPrefix = `(?:code )?coverage(?: report)?(?:: ?| (?:is )?)`
)

var (
	prCheckStatusLine    = lazyre.New(`^` + prCheckStatusPrefix + `(?:✅ ?)?(?:passed|passing|green|succeeded|successful|success|pending|complete|completed)$`)
	prCoverageStatusLine = lazyre.New(`^` + prCoverageStatusPrefix + `(?:[0-9]+(?:\.[0-9]+)?%|updated|passed|unchanged)$`)
	prFailureStatusLine  = lazyre.New(`^(?:` + prCheckStatusPrefix + `|` + prCoverageStatusPrefix + `)(?:❌ ?)?(?:failed|failing|red|failure)\b`)
	// ReviewNoWakeRe matches an explicit opt-out marker telling the hub not to wake supervision for the review.
	ReviewNoWakeRe      = lazyre.New(`(?i)<!--[[:space:]]*persona[[:space:]]*:[[:space:]]*no-wake[[:space:]]*-->`)
	prWatcherReviewLine = lazyre.New("^automated independent semantic review(?: at `[0-9a-f]+`)? found no blocking defects$")
	prWatcherCheckLine  = lazyre.New("^- `[^`]+`$")
)

// CommentedReviewLooksInformational reports whether every line of a review body is an acknowledgment or a known
// routine status line. Any additional finding keeps the review actionable.
func CommentedReviewLooksInformational(body string) bool {
	watcher := false
	for line := range strings.SplitSeq(body, "\n") {
		if FeedbackLineReportsFailure(line) {
			return false
		}
		line = NormalizedFeedbackLine(line)
		switch line {
		case "", "lgtm", "looks good", "looks good to me", "approved", "ship it", "thanks", "thank you", "great work", "nice work",
			"all green", "qa passed", "verified", "verified on a separate machine", "no blocking defects",
			"no blocking issues", "found no blocking defects", "found no blocking issues", "no defects found", "no issues found", "nothing blocking",
			"the watcher merged current main into the same-repository branch to resolve the stale base. the new head will be reviewed",
			"the verification branch was behind main. the watcher merged current main into the same-repository branch and will review the new head":
			continue
		}
		if prWatcherReviewLine.MatchString(line) {
			watcher = true
			continue
		}
		if watcher {
			switch line {
			case "local checks completed", "- no additional successful lanes",
				"this records only the checks listed above; it does not claim unrun device or visual acceptance",
				"semantic-only mode: no full build/vet, cross-platform, build-tag or full-test suite was run. only the lightweight checks listed above and the exact-head merge gates apply",
				"screenshot acceptance was not performed: no ui evidence adapter is configured":
				continue
			}
			if prWatcherCheckLine.MatchString(line) {
				continue
			}
		}
		if !prCheckStatusLine.MatchString(line) && !prCoverageStatusLine.MatchString(line) {
			return false
		}
	}
	return true
}

// NormalizedFeedbackLine collapses whitespace and trims punctuation/emoji so status lines compare canonically.
func NormalizedFeedbackLine(line string) string {
	return strings.Trim(strings.ToLower(strings.Join(strings.Fields(line), " ")), " .!:✅👍🎉*_")
}

// FeedbackReportsFailure reports whether any line of a review body is an explicit failure status line.
func FeedbackReportsFailure(body string) bool {
	for line := range strings.SplitSeq(body, "\n") {
		if FeedbackLineReportsFailure(line) {
			return true
		}
	}
	return false
}

// FeedbackLineReportsFailure reports whether a single line is a known failure status line.
func FeedbackLineReportsFailure(line string) bool {
	line = strings.TrimLeft(strings.TrimSpace(line), "#>-*`❌ ")
	return prFailureStatusLine.MatchString(NormalizedFeedbackLine(line))
}
