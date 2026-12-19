package prfacts

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
)

// Getter decodes a GitHub API path into out.
type Getter func(ctx context.Context, path string, out any) error

// SubmittedReview holds the latest qualifying current-head review submission timestamp and state.
type SubmittedReview struct {
	id          int64
	state       string
	submittedAt time.Time
}

func (r SubmittedReview) ID() int64              { return r.id }
func (r SubmittedReview) State() string          { return r.state }
func (r SubmittedReview) SubmittedAt() time.Time { return r.submittedAt }

// ActionableReview holds the latest active changes-requested review on the PR head.
type ActionableReview struct {
	id          int64
	author      string
	state       string
	body        string
	url         string
	submittedAt time.Time
}

func (r ActionableReview) ID() int64              { return r.id }
func (r ActionableReview) Author() string         { return r.author }
func (r ActionableReview) State() string          { return r.state }
func (r ActionableReview) Body() string           { return r.body }
func (r ActionableReview) URL() string            { return r.url }
func (r ActionableReview) SubmittedAt() time.Time { return r.submittedAt }

// FailingCheck summarizes current-head failing CI checks for Agent routing.
type FailingCheck struct {
	id         int64
	name       string
	conclusion string
	url        string
	summary    string
	count      int
	digest     string
}

func (f FailingCheck) ID() int64          { return f.id }
func (f FailingCheck) Name() string       { return f.name }
func (f FailingCheck) Conclusion() string { return f.conclusion }
func (f FailingCheck) URL() string        { return f.url }
func (f FailingCheck) Summary() string    { return f.summary }
func (f FailingCheck) Count() int         { return f.count }
func (f FailingCheck) Digest() string     { return f.digest }

// CommentReview captures one COMMENTED review row when feedback inspection is requested.
type CommentReview struct {
	id                int64
	body              string
	htmlURL           string
	authorAssociation string
	userLogin         string
	userType          string
	at                time.Time
	commitID          string
}

func (c CommentReview) ID() int64                 { return c.id }
func (c CommentReview) Body() string              { return c.body }
func (c CommentReview) HTMLURL() string           { return c.htmlURL }
func (c CommentReview) AuthorAssociation() string { return c.authorAssociation }
func (c CommentReview) UserLogin() string         { return c.userLogin }
func (c CommentReview) UserType() string          { return c.userType }
func (c CommentReview) At() time.Time             { return c.at }
func (c CommentReview) CommitID() string          { return c.commitID }

// GitHubFeedback holds auxiliary feedback paths and commented reviews from a GitHub PR read.
type GitHubFeedback struct {
	pullPath      string
	commentsPath  string
	author        string
	viewer        string
	viewerChecked bool
	reviews       []CommentReview
}

func (f GitHubFeedback) PullPath() string         { return f.pullPath }
func (f GitHubFeedback) CommentsPath() string     { return f.commentsPath }
func (f GitHubFeedback) Author() string           { return f.author }
func (f GitHubFeedback) Viewer() string           { return f.viewer }
func (f GitHubFeedback) ViewerChecked() bool      { return f.viewerChecked }
func (f GitHubFeedback) Reviews() []CommentReview { return f.reviews }

// GitHubPRStatus holds the decoded GitHub PR status, reviews, and check summary.
type GitHubPRStatus struct {
	title               string
	headOID             string
	mergeProof          *taskworkspace.MergeProof
	baseOID             string
	state               string
	draft               bool
	own                 bool
	review              string
	changesRequestedAt  *time.Time
	mergedAt            *time.Time
	checks              string
	conflicts           bool
	terminalAt          time.Time
	currentHeadReviewed *bool
	submittedReview     SubmittedReview
	actionableReview    ActionableReview
	failingCheck        FailingCheck
}

func (s GitHubPRStatus) Title() string                         { return s.title }
func (s GitHubPRStatus) HeadOID() string                       { return s.headOID }
func (s GitHubPRStatus) MergeProof() *taskworkspace.MergeProof { return s.mergeProof }
func (s GitHubPRStatus) BaseOID() string                       { return s.baseOID }
func (s GitHubPRStatus) State() string                         { return s.state }
func (s GitHubPRStatus) Draft() bool                           { return s.draft }
func (s GitHubPRStatus) Own() bool                             { return s.own }
func (s GitHubPRStatus) Review() string                        { return s.review }
func (s GitHubPRStatus) ChangesRequestedAt() *time.Time        { return s.changesRequestedAt }
func (s GitHubPRStatus) MergedAt() *time.Time                  { return s.mergedAt }
func (s GitHubPRStatus) Checks() string                        { return s.checks }
func (s GitHubPRStatus) Conflicts() bool                       { return s.conflicts }
func (s GitHubPRStatus) TerminalAt() time.Time                 { return s.terminalAt }
func (s GitHubPRStatus) CurrentHeadReviewed() *bool            { return s.currentHeadReviewed }
func (s GitHubPRStatus) SubmittedReview() SubmittedReview      { return s.submittedReview }
func (s GitHubPRStatus) ActionableReview() ActionableReview    { return s.actionableReview }
func (s GitHubPRStatus) FailingCheck() FailingCheck            { return s.failingCheck }

// ReadPages reads all pages of a GitHub list endpoint (100 items per page, up to 100 pages).
func ReadPages[T any](ctx context.Context, get Getter, path string) ([]T, error) {
	const pageSize = 100
	const maxPages = 100
	first := fmt.Sprintf("%s?per_page=%d", path, pageSize)
	var all []T
	for page := 1; page <= maxPages; page++ {
		request := first
		if page > 1 {
			request += "&page=" + strconv.Itoa(page)
		}
		var rows []T
		if err := get(ctx, request, &rows); err != nil {
			return nil, fmt.Errorf("%s page %d: %w", path, page, err)
		}
		if rows == nil {
			return nil, fmt.Errorf("%s page %d: expected a list", path, page)
		}
		all = append(all, rows...)
		if len(rows) < pageSize {
			return all, nil
		}
	}
	return nil, fmt.Errorf("%s: pagination exceeded %d pages", path, maxPages)
}

type githubReviewRow struct {
	ID                int64  `json:"id"`
	Body              string `json:"body"`
	HTMLURL           string `json:"html_url"`
	AuthorAssociation string `json:"author_association"`
	User              struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	State       string    `json:"state"`
	CommitID    string    `json:"commit_id"`
	SubmittedAt time.Time `json:"submitted_at"`
}

// ReadGitHubPRStatus fetches a pull request, its paginated reviews, commit statuses, and check runs.
func ReadGitHubPRStatus(ctx context.Context, get Getter, repo string, number int, wantFeedback bool) (GitHubPRStatus, GitHubFeedback, error) {
	path := fmt.Sprintf("/repos/%s/pulls/%d", repo, number)
	var pr struct {
		Number         int       `json:"number"`
		Title          string    `json:"title"`
		State          string    `json:"state"`
		Draft          bool      `json:"draft"`
		Merged         bool      `json:"merged"`
		MergedAt       time.Time `json:"merged_at"`
		MergeCommitSHA string    `json:"merge_commit_sha"`
		ClosedAt       time.Time `json:"closed_at"`
		Mergeable      *bool     `json:"mergeable"`
		MergeableState string    `json:"mergeable_state"`
		Head           struct {
			SHA string `json:"sha"`
		} `json:"head"`
		Base struct {
			SHA  string `json:"sha"`
			Repo struct {
				FullName string `json:"full_name"`
			} `json:"repo"`
		} `json:"base"`
		User struct {
			Login string `json:"login"`
		} `json:"user"`
		Reviewers []any `json:"requested_reviewers"`
		Teams     []any `json:"requested_teams"`
	}
	if err := get(ctx, path, &pr); err != nil {
		return GitHubPRStatus{}, GitHubFeedback{}, err
	}
	out := GitHubPRStatus{
		title:     pr.Title,
		headOID:   pr.Head.SHA,
		baseOID:   pr.Base.SHA,
		state:     pr.State,
		draft:     pr.Draft,
		review:    "pending",
		checks:    "none",
		conflicts: pr.MergeableState == "dirty" || pr.Mergeable != nil && !*pr.Mergeable,
	}
	if pr.Merged {
		out.state = "merged"
		out.terminalAt = pr.MergedAt
		if !pr.MergedAt.IsZero() {
			at := pr.MergedAt.UTC()
			out.mergedAt = &at
			if pr.Number == number && strings.EqualFold(pr.Base.Repo.FullName, repo) {
				id, link, err := repositorywire.ParseTaskLink(fmt.Sprintf("https://github.com/%s/pull/%d", repo, number))
				proof := taskworkspace.MergeProof{Repository: id, PRURL: link.CanonicalURL, HeadOID: repositorywire.CommitOID(pr.Head.SHA), ResultOID: repositorywire.CommitOID(pr.MergeCommitSHA), MergedAt: at}
				if err == nil && proof.Valid() {
					out.mergeProof = &proof
				}
			}
		}
	} else if pr.State == "closed" {
		out.terminalAt = pr.ClosedAt
	}
	if out.state != "open" {
		return out, GitHubFeedback{}, nil
	}
	viewerChecked := (out.draft || out.conflicts) && pr.User.Login != ""
	viewer := ""
	if viewerChecked {
		var u struct {
			Login string `json:"login"`
		}
		if err := get(ctx, "/user", &u); err == nil {
			viewer = strings.TrimSpace(u.Login)
		}
		out.own = viewer != "" && strings.EqualFold(viewer, pr.User.Login)
	}
	if pr.Head.SHA == "" {
		return GitHubPRStatus{}, GitHubFeedback{}, fmt.Errorf("PR has no head commit")
	}
	reviews, err := ReadPages[githubReviewRow](ctx, get, path+"/reviews")
	if err != nil {
		return GitHubPRStatus{}, GitHubFeedback{}, err
	}
	currentHeadReviewed := false
	out.currentHeadReviewed = &currentHeadReviewed
	latest := map[string]githubReviewRow{}
	for _, r := range reviews {
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "COMMENTED":
			if r.ID > 0 && r.User.Login != "" && !strings.EqualFold(r.User.Login, pr.User.Login) &&
				r.User.Type != "Bot" && r.CommitID == pr.Head.SHA && !r.SubmittedAt.IsZero() {
				currentHeadReviewed = true
			}
			if r.ID > 0 && r.User.Login != "" && r.CommitID == pr.Head.SHA && !r.SubmittedAt.IsZero() &&
				(r.SubmittedAt.After(out.submittedReview.submittedAt) ||
					r.SubmittedAt.Equal(out.submittedReview.submittedAt) && r.ID > out.submittedReview.id) {
				out.submittedReview = SubmittedReview{id: r.ID, state: r.State, submittedAt: r.SubmittedAt.UTC()}
			}
		}
		switch r.State {
		case "APPROVED", "CHANGES_REQUESTED", "DISMISSED":
			latest[r.User.Login] = r
		}
	}
	for _, r := range latest {
		if r.State == "APPROVED" {
			out.review = "approved"
		}
	}
	for _, r := range latest {
		if r.State == "CHANGES_REQUESTED" {
			out.review = "changes_requested"
			if strings.TrimSpace(r.User.Login) != "" && r.CommitID == pr.Head.SHA && !r.SubmittedAt.IsZero() &&
				(out.changesRequestedAt == nil || r.SubmittedAt.After(*out.changesRequestedAt) ||
					r.SubmittedAt.Equal(*out.changesRequestedAt) && r.ID > out.actionableReview.id) {
				at := r.SubmittedAt.UTC()
				out.changesRequestedAt = &at
				out.actionableReview = ActionableReview{
					id:          r.ID,
					author:      strings.TrimSpace(r.User.Login),
					state:       r.State,
					body:        strings.TrimSpace(r.Body),
					url:         strings.TrimSpace(r.HTMLURL),
					submittedAt: at,
				}
			}
		}
	}
	if out.review != "changes_requested" && len(pr.Reviewers)+len(pr.Teams) > 0 {
		out.review = "required"
	}
	checks, failing, err := readGitHubChecks(ctx, get, repo, pr.Head.SHA)
	if err != nil {
		return GitHubPRStatus{}, GitHubFeedback{}, err
	}
	out.checks = checks
	out.failingCheck = failing
	var fb GitHubFeedback
	if wantFeedback {
		fb = GitHubFeedback{
			pullPath:      path,
			commentsPath:  fmt.Sprintf("/repos/%s/issues/%d/comments", repo, number),
			author:        pr.User.Login,
			viewer:        viewer,
			viewerChecked: viewerChecked,
		}
		for _, r := range reviews {
			if r.State == "COMMENTED" {
				fb.reviews = append(fb.reviews, CommentReview{
					id: r.ID, body: r.Body, htmlURL: r.HTMLURL, authorAssociation: r.AuthorAssociation,
					userLogin: r.User.Login, userType: r.User.Type, at: r.SubmittedAt, commitID: r.CommitID,
				})
			}
		}
	}
	return out, fb, nil
}

type githubCheckRun struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	Conclusion  string    `json:"conclusion"`
	DetailsURL  string    `json:"details_url"`
	HTMLURL     string    `json:"html_url"`
	StartedAt   time.Time `json:"started_at"`
	CompletedAt time.Time `json:"completed_at"`
	CheckSuite  struct {
		ID int64 `json:"id"`
	} `json:"check_suite"`
	App struct {
		ID   int64  `json:"id"`
		Slug string `json:"slug"`
	} `json:"app"`
	Output struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	} `json:"output"`
}

func isGitHubActionsCheckRun(r githubCheckRun) bool {
	return strings.EqualFold(strings.TrimSpace(r.App.Slug), "github-actions")
}

func checkRunWorkflowRunID(r githubCheckRun) int64 {
	for _, raw := range []string{r.DetailsURL, r.HTMLURL} {
		_, after, ok := strings.Cut(raw, "/actions/runs/")
		if !ok {
			continue
		}
		if idStr, _, _ := strings.Cut(after, "/"); idStr != "" {
			if id, err := strconv.ParseInt(idStr, 10, 64); err == nil && id > 0 {
				return id
			}
		}
	}
	return 0
}

type githubWorkflowIdentities struct {
	workflowBySuite map[int64]int64
	workflowByRun   map[int64]int64
	suiteByRun      map[int64]int64
}

func (w githubWorkflowIdentities) workflowID(r githubCheckRun) int64 {
	if r.CheckSuite.ID > 0 {
		if id := w.workflowBySuite[r.CheckSuite.ID]; id > 0 {
			return id
		}
	}
	if runID := checkRunWorkflowRunID(r); runID > 0 {
		if id := w.workflowByRun[runID]; id > 0 {
			return id
		}
	}
	return 0
}

func (w githubWorkflowIdentities) checkSuiteID(r githubCheckRun) int64 {
	if r.CheckSuite.ID > 0 {
		return r.CheckSuite.ID
	}
	if runID := checkRunWorkflowRunID(r); runID > 0 {
		return w.suiteByRun[runID]
	}
	return 0
}

func sameCheckSuite(a, b githubCheckRun, workflows githubWorkflowIdentities) bool {
	if sa, sb := workflows.checkSuiteID(a), workflows.checkSuiteID(b); sa > 0 && sb > 0 {
		return sa == sb
	}
	if wa, wb := checkRunWorkflowRunID(a), checkRunWorkflowRunID(b); wa > 0 && wb > 0 {
		return wa == wb
	}
	return false
}

// compareCheckRunOrder orders check runs on one head SHA transitively and independently of the
// API listing order (a total preorder; strict on distinct positive GitHub check-run IDs).
// Positive GitHub check-run IDs are assigned monotonically at creation time, which avoids
// cancellation-timestamp races when a never-started job is cancelled right as a newer run queues.
// Secondary keys apply only when IDs are absent (0).
func compareCheckRunOrder(a, b githubCheckRun) int {
	if c := cmp.Compare(a.ID, b.ID); c != 0 {
		return c
	}
	if c := cmp.Compare(a.CheckSuite.ID, b.CheckSuite.ID); c != 0 {
		return c
	}
	if c := a.StartedAt.Compare(b.StartedAt); c != 0 {
		return c
	}
	return a.CompletedAt.Compare(b.CompletedAt)
}

// checkRunNeverRan reports whether a completed run ended within [-5s, +1s] of its start. GitHub
// reports a job cancelled before any runner acquired it with completed_at within ~1s of started_at
// (including -1s when GitHub stamps started_at a second after cancellation), while a real job-level
// timeout runs for at least timeout-minutes (minimum 5 minutes in this repository) and a
// runner-acquisition cancellation runs for ~15 minutes. Bounding negative skew at -5s avoids
// treating arbitrarily skewed timestamps as never-ran.
func checkRunNeverRan(r githubCheckRun) bool {
	if r.StartedAt.IsZero() || r.CompletedAt.IsZero() {
		return false
	}
	d := r.CompletedAt.Sub(r.StartedAt)
	return d >= -5*time.Second && d <= time.Second
}

// checkRunSupersedes reports whether newer (same workflow and name, another suite, created later)
// replaces the completed cancelled run: any executed or in-flight run does; a completed skipped
// run does only when the cancelled run never ran. Completed neutral runs never supersede, and
// neither do completed cancelled runs: otherwise a real timeout superseded by a never-ran
// cancellation, itself superseded by a newer skip, would disappear with the chain.
func checkRunSupersedes(newer, cancelled githubCheckRun) bool {
	if newer.Status == "completed" && strings.EqualFold(strings.TrimSpace(newer.Conclusion), "cancelled") {
		return false
	}
	if checkRunExecuted(newer) {
		return true
	}
	return newer.Status == "completed" &&
		strings.EqualFold(strings.TrimSpace(newer.Conclusion), "skipped") &&
		checkRunNeverRan(cancelled)
}

func checkRunExecuted(r githubCheckRun) bool {
	if r.Status != "completed" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(r.Conclusion)) {
	case "skipped", "neutral":
		return false
	default:
		return true
	}
}

// hasSupersededCancelledCandidate reports whether runs contains a completed GitHub Actions
// "cancelled" check run with a newer GitHub Actions run of the same normalized name in a
// different check suite that can supersede it. Used to avoid extra /actions/runs API calls when
// no cancellation can possibly be superseded.
func hasSupersededCancelledCandidate(runs []githubCheckRun) bool {
	byName := make(map[string][]githubCheckRun)
	var cancelled []githubCheckRun
	for _, run := range runs {
		if !isGitHubActionsCheckRun(run) {
			continue
		}
		name := NormalizedFailingCheckIdentity(run.Name, 0)
		if name == "" {
			continue
		}
		byName[name] = append(byName[name], run)
		if run.Status == "completed" && strings.EqualFold(run.Conclusion, "cancelled") {
			cancelled = append(cancelled, run)
		}
	}
	for _, run := range cancelled {
		name := NormalizedFailingCheckIdentity(run.Name, 0)
		for _, other := range byName[name] {
			if !sameCheckSuite(other, run, githubWorkflowIdentities{}) &&
				checkRunSupersedes(other, run) &&
				compareCheckRunOrder(other, run) > 0 {
				return true
			}
		}
	}
	return false
}

func checkRunWorkflowGroupKey(r githubCheckRun, workflows githubWorkflowIdentities) string {
	if !isGitHubActionsCheckRun(r) {
		return ""
	}
	name := NormalizedFailingCheckIdentity(r.Name, 0)
	if name == "" {
		return ""
	}
	wfID := workflows.workflowID(r)
	if wfID <= 0 {
		return ""
	}
	return "github-actions\x00" + strconv.FormatInt(wfID, 10) + "\x00" + name
}

// filterSupersededCancelledCheckRuns drops only completed GitHub Actions "cancelled" check runs
// that have a newer run of the same (github-actions, workflow_id, normalized name) check in a
// different check suite on the same head SHA that supersedes them (executed/in-flight, or skipped
// when the cancelled run never ran). Every other run is evaluated unchanged.
//
// Trade-offs:
//   - Workflow identity: GitHub Actions runs are grouped by (github-actions, workflow_id, name)
//     resolved from /actions/runs?head_sha=... so a passing job in a different workflow never hides
//     a cancelled or timed-out job of the same name. Non-Actions apps and any run whose workflow
//     identity cannot be resolved (including lookup failures) are never dropped.
//   - Same check suite: never folded here; GitHub's filter=latest already keeps the latest attempt
//     within one check suite, so same-suite duplicates (such as matrix siblings) remain independent.
//   - Same-workflow timeout rerun and multi-event triggers: GitHub Actions reports job-level
//     timeout-minutes with conclusion "cancelled". Within the same workflow — including when the
//     same workflow is triggered by different events on one head (e.g. on: [push, pull_request]) —
//     a timed-out (cancelled) run superseded by a newer executed passing run of the same check
//     evaluates to "success" (agreed rule), whereas a non-cancelled failure alongside a newer
//     cross-suite pass stays "failure".
//   - Non-cancelled failures (failure, timed_out, action_required, startup_failure, stale): never
//     superseded across check suites. Re-running a failed job to success within the same check
//     suite still yields "success" via filter=latest, while a cross-suite failure alongside a
//     later success stays "failure" (matching GitHub's rollup).
//   - Completed skipped/neutral/cancelled runs: skipped supersedes only a cancelled run that never
//     ran (completed_at - started_at in [-5s, +1s]; real job timeouts run at least timeout-minutes,
//     minimum 5m in this repo). Completed neutral and completed cancelled runs never supersede.
//   - Unnamed runs stay independent and are never dropped.
func filterSupersededCancelledCheckRuns(runs []githubCheckRun, workflows githubWorkflowIdentities) []githubCheckRun {
	byGroup := make(map[string][]githubCheckRun, len(runs))
	for _, run := range runs {
		if key := checkRunWorkflowGroupKey(run, workflows); key != "" {
			byGroup[key] = append(byGroup[key], run)
		}
	}
	kept := make([]githubCheckRun, 0, len(runs))
	for _, run := range runs {
		if run.Status == "completed" && strings.EqualFold(run.Conclusion, "cancelled") {
			if key := checkRunWorkflowGroupKey(run, workflows); key != "" {
				superseded := false
				for _, other := range byGroup[key] {
					if !sameCheckSuite(other, run, workflows) && checkRunSupersedes(other, run) && compareCheckRunOrder(other, run) > 0 {
						superseded = true
						break
					}
				}
				if superseded {
					continue
				}
			}
		}
		kept = append(kept, run)
	}
	return kept
}

var lastWorkflowLookupErrLog atomic.Int64

func logWorkflowLookupFailure(ctx context.Context, repo, headSHA string, err error) {
	now := time.Now().Unix()
	prev := lastWorkflowLookupErrLog.Load()
	if now-prev < 60 || !lastWorkflowLookupErrLog.CompareAndSwap(prev, now) {
		return
	}
	slog.WarnContext(ctx, "prfacts: github actions workflow lookup failed; keeping cancelled check runs as failures",
		"repo", repo, "head_sha", headSHA, "err", err)
}

func readGitHubWorkflowIDs(ctx context.Context, get Getter, repo, headSHA string) (githubWorkflowIdentities, error) {
	type workflowRun struct {
		ID           int64 `json:"id"`
		WorkflowID   int64 `json:"workflow_id"`
		CheckSuiteID int64 `json:"check_suite_id"`
	}
	type workflowRunsPage struct {
		Total int           `json:"total_count"`
		Runs  []workflowRun `json:"workflow_runs"`
	}
	const maxWorkflowRunPages = 10
	base := fmt.Sprintf("/repos/%s/actions/runs?head_sha=%s&per_page=100", repo, url.QueryEscape(headSHA))
	var first workflowRunsPage
	if err := get(ctx, base, &first); err != nil {
		return githubWorkflowIdentities{}, err
	}
	out := githubWorkflowIdentities{
		workflowBySuite: make(map[int64]int64, len(first.Runs)),
		workflowByRun:   make(map[int64]int64, len(first.Runs)),
		suiteByRun:      make(map[int64]int64, len(first.Runs)),
	}
	seenRuns := 0
	seenRunID := make(map[int64]bool, len(first.Runs))
	addRuns := func(runs []workflowRun) int {
		added := 0
		for _, r := range runs {
			if r.ID > 0 {
				if seenRunID[r.ID] {
					continue
				}
				seenRunID[r.ID] = true
			}
			added++
			if r.WorkflowID > 0 {
				if r.CheckSuiteID > 0 {
					out.workflowBySuite[r.CheckSuiteID] = r.WorkflowID
				}
				if r.ID > 0 {
					out.workflowByRun[r.ID] = r.WorkflowID
				}
			}
			if r.ID > 0 && r.CheckSuiteID > 0 {
				out.suiteByRun[r.ID] = r.CheckSuiteID
			}
		}
		seenRuns += added
		return added
	}
	addRuns(first.Runs)
	total := first.Total
	for page := 2; total > seenRuns && len(first.Runs) > 0 && page <= maxWorkflowRunPages; page++ {
		var next workflowRunsPage
		if err := get(ctx, fmt.Sprintf("%s&page=%d", base, page), &next); err != nil {
			return githubWorkflowIdentities{}, err
		}
		if next.Total > total {
			total = next.Total
		}
		if len(next.Runs) == 0 || addRuns(next.Runs) == 0 {
			break
		}
	}
	return out, nil
}

func readGitHubChecks(ctx context.Context, get Getter, repo, headSHA string) (string, FailingCheck, error) {
	commit := fmt.Sprintf("/repos/%s/commits/%s", repo, headSHA)
	var status struct {
		State    string `json:"state"`
		Total    int    `json:"total_count"`
		Statuses []struct {
			ID          int64  `json:"id"`
			Context     string `json:"context"`
			State       string `json:"state"`
			Description string `json:"description"`
			TargetURL   string `json:"target_url"`
		} `json:"statuses"`
	}
	if err := get(ctx, commit+"/status", &status); err != nil {
		return "", FailingCheck{}, err
	}
	type failedCheckItem struct {
		id         int64
		name       string
		conclusion string
		url        string
		summary    string
	}
	checks := "none"
	var failedItems []failedCheckItem
	if status.Total > 0 {
		checks = CheckState(status.State)
		for _, st := range status.Statuses {
			if CheckState(st.State) != "failure" {
				continue
			}
			name := strings.TrimSpace(st.Context)
			if st.ID == 0 && name == "" {
				continue
			}
			failedItems = append(failedItems, failedCheckItem{
				id: st.ID, name: name, conclusion: strings.ToLower(strings.TrimSpace(st.State)),
				url: strings.TrimSpace(st.TargetURL), summary: strings.TrimSpace(st.Description),
			})
		}
	}
	type checkRunsPage struct {
		Total int              `json:"total_count"`
		Runs  []githubCheckRun `json:"check_runs"`
	}
	const maxCheckRunPages = 10
	var firstChecks checkRunsPage
	if err := get(ctx, commit+"/check-runs?per_page=100&filter=latest", &firstChecks); err != nil {
		return "", FailingCheck{}, err
	}
	totalChecks := firstChecks.Total
	allRuns := make([]githubCheckRun, 0, len(firstChecks.Runs))
	seenRunID := make(map[int64]bool, len(firstChecks.Runs))
	appendRuns := func(runs []githubCheckRun) {
		for _, run := range runs {
			if run.ID > 0 {
				if seenRunID[run.ID] {
					continue
				}
				seenRunID[run.ID] = true
			}
			allRuns = append(allRuns, run)
		}
	}
	appendRuns(firstChecks.Runs)
	for page := 2; totalChecks > len(allRuns) && len(firstChecks.Runs) > 0 && page <= maxCheckRunPages; page++ {
		var next checkRunsPage
		if err := get(ctx, fmt.Sprintf("%s/check-runs?per_page=100&filter=latest&page=%d", commit, page), &next); err != nil {
			return "", FailingCheck{}, err
		}
		if next.Total > totalChecks {
			totalChecks = next.Total
		}
		if len(next.Runs) == 0 {
			break
		}
		before := len(allRuns)
		appendRuns(next.Runs)
		if len(allRuns) == before {
			break
		}
	}
	checksTruncated := totalChecks > len(allRuns) || (len(status.Statuses) > 0 && status.Total > len(status.Statuses))
	if totalChecks > len(allRuns) {
		checks = JoinCheckState(checks, "pending")
	}
	filteredRuns := allRuns
	if hasSupersededCancelledCandidate(allRuns) {
		workflows, err := readGitHubWorkflowIDs(ctx, get, repo, headSHA)
		if err != nil {
			logWorkflowLookupFailure(ctx, repo, headSHA, err)
		} else {
			filteredRuns = filterSupersededCancelledCheckRuns(allRuns, workflows)
		}
	}
	for _, run := range filteredRuns {
		state := "pending"
		if run.Status == "completed" {
			state = CheckState(run.Conclusion)
		}
		checks = JoinCheckState(checks, state)
		if state == "failure" {
			name := strings.TrimSpace(run.Name)
			if run.ID == 0 && name == "" {
				continue
			}
			failedItems = append(failedItems, failedCheckItem{
				id: run.ID, name: name, conclusion: strings.ToLower(strings.TrimSpace(run.Conclusion)),
				url:     cmp.Or(strings.TrimSpace(run.HTMLURL), strings.TrimSpace(run.DetailsURL)),
				summary: cmp.Or(strings.TrimSpace(run.Output.Title), strings.TrimSpace(run.Output.Summary)),
			})
		}
	}
	var failing FailingCheck
	if len(failedItems) > 0 {
		sort.Slice(failedItems, func(i, j int) bool {
			li, lj := strings.ToLower(failedItems[i].name), strings.ToLower(failedItems[j].name)
			if li != lj {
				return li < lj
			}
			if failedItems[i].name != failedItems[j].name {
				return failedItems[i].name < failedItems[j].name
			}
			return failedItems[i].id < failedItems[j].id
		})
		var names, digest []string
		for _, item := range failedItems {
			if item.name != "" && !slices.Contains(names, item.name) && len(names) < 3 {
				names = append(names, item.name)
			}
			if key := NormalizedFailingCheckIdentity(item.name, item.id); key != "" && !slices.Contains(digest, key) {
				digest = append(digest, key)
			}
		}
		sort.Strings(digest)
		digestStr := strings.Join(digest, ",")
		if checksTruncated {
			digestStr = "truncated"
		}
		failing = FailingCheck{
			id:         failedItems[0].id,
			name:       strings.Join(names, ", "),
			conclusion: failedItems[0].conclusion,
			url:        failedItems[0].url,
			summary:    failedItems[0].summary,
			count:      len(failedItems),
			digest:     digestStr,
		}
	}
	return checks, failing, nil
}

// NormalizedFailingCheckIdentity normalizes a failing check's name or falls back to its numeric ID.
func NormalizedFailingCheckIdentity(name string, id int64) string {
	if norm := strings.ToLower(strings.Join(strings.Fields(name), " ")); norm != "" {
		return norm
	}
	if id > 0 {
		return "id:" + strconv.FormatInt(id, 10)
	}
	return ""
}

// CheckState collapses GitHub status/conclusion strings to success, failure, or pending.
func CheckState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "success", "neutral", "skipped":
		return "success"
	case "failure", "error", "cancelled", "timed_out", "action_required", "startup_failure", "stale":
		return "failure"
	default:
		return "pending"
	}
}

// JoinCheckState merges two check states by severity (failure > pending > success > none).
func JoinCheckState(a, b string) string {
	for _, state := range []string{"failure", "pending", "success"} {
		if a == state || b == state {
			return state
		}
	}
	return "none"
}
