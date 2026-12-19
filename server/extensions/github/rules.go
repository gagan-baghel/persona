package github

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/extensions/github/internal/wire"
)

// CI modes (InboxOptions.CI).
const (
	CIDefaultBranch = "default_branch" // only the default branch's failures
	CIMine          = "mine"           // and those of my own open PRs (the default); other branches as FYI
	CIAll           = "all"            // every branch's, as needing me
	CIOff           = "off"            // none
)

// Rules matches notification options. A nil pattern list selects the default,
// whereas an explicitly empty list allows every branch.
type Rules struct {
	ci            string
	muted, ignore []string
}

func NewRules(ci string, muted, ignore []string) Rules { return Rules{ci, muted, ignore} }

func (o Rules) CI() string {
	if o.ci == "" {
		return CIMine
	}
	return o.ci
}

func (o Rules) BranchPatterns() []string {
	if o.ignore == nil {
		return []string{"train/*"}
	}
	return o.ignore
}

func (o Rules) Muted(repo string) bool {
	return slices.ContainsFunc(o.muted, func(m string) bool { return strings.EqualFold(m, repo) })
}

func (o Rules) Ignored(branch string) bool {
	for _, p := range o.BranchPatterns() {
		if ok, _ := path.Match(p, branch); ok {
			return true
		}
	}
	return false
}

func (o Rules) Validate(validRepo func(string) bool) error {
	switch o.ci {
	case "", CIDefaultBranch, CIMine, CIAll, CIOff:
	default:
		return fmt.Errorf("ci must be %s, %s, %s or %s", CIDefaultBranch, CIMine, CIAll, CIOff)
	}
	for _, r := range o.muted {
		if !validRepo(r) {
			return fmt.Errorf("muted repository %q is not owner/name", r)
		}
	}
	for _, p := range o.ignore {
		if _, err := path.Match(p, ""); err != nil || p == "" {
			return fmt.Errorf("bad branch pattern %q", p)
		}
	}
	return nil
}

// ciTitle is a CheckSuite notification's title: "<workflow> workflow run[, Attempt #N] <status> for <branch> branch"
// (it has no URL: the branch is only in the title).
var ciTitle = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^(.+) workflow run(?:, Attempt #\d+)? (.+?) for (.+) branch$`)
})

type CIRun struct {
	workflow, status, branch string
}

func ParseCI(title string) (CIRun, bool) {
	m := ciTitle().FindStringSubmatch(strings.TrimSpace(title))
	if m == nil {
		return CIRun{}, false
	}
	return CIRun{workflow: m[1], status: strings.ToLower(m[2]), branch: m[3]}, true
}

func (r CIRun) Branch() string  { return r.branch }
func (r CIRun) Succeeded() bool { return r.status == "succeeded" }

func (r CIRun) Failed() bool {
	return r.status == "failed" || r.status == "timed out" || r.status == "failure"
}

// CIThread is the one item of a repository's branch: reruns and later failures join it.
func CIThread(repo, branch string) string { return "ci:" + repo + "@" + branch }

func SplitCIThread(thread string) (repo, branch string, ok bool) {
	rest, ok := strings.CutPrefix(thread, "ci:")
	if !ok {
		return "", "", false
	}
	repo, branch, ok = strings.Cut(rest, "@")
	return repo, branch, ok
}

const (
	Included = iota
	LegacyNotification
	IgnoredBranch
	DisabledCI
	MutedRepo
)

// BranchExclusion applies the same precedence on arrival and when settling an open item.
func (o Rules) BranchExclusion(branch string) int {
	switch {
	case o.Ignored(branch):
		return IgnoredBranch
	case o.CI() == CIOff:
		return DisabledCI
	}
	return Included
}

// Exclusion returns the first rule that retires the item without reading GitHub.
func (o Rules) Exclusion(thread string) int {
	if strings.HasPrefix(thread, "notification:") {
		return LegacyNotification
	}
	repo := thread
	if r, branch, ok := SplitCIThread(thread); ok {
		repo = r
		if why := o.BranchExclusion(branch); why != Included {
			return why
		}
	} else if r, _, ok := strings.Cut(thread, "#"); ok {
		repo = r
	}
	if o.Muted(repo) {
		return MutedRepo
	}
	return Included
}

func OpenPullsPath(repo, branch string) string {
	owner, _, _ := strings.Cut(repo, "/")
	q := url.Values{"head": {owner + ":" + branch}, "state": {"open"}}
	return "/repos/" + repo + "/pulls?" + q.Encode()
}

func ActionsURL(repoURL, branch string) string {
	return repoURL + "/actions?query=" + url.QueryEscape("branch:"+branch)
}

func RunsPath(repo, branch string) string {
	return "/repos/" + repo + "/actions/runs?" + url.Values{"branch": {branch}, "per_page": {"20"}}.Encode()
}

type WorkflowRun = wire.WorkflowRun

// LatestFailure examines the newest settled result of each workflow. A fresh
// failure prevents success but is left for its own notification to arrive first.
func LatestFailure(runs []WorkflowRun, now time.Time, foldAfter time.Duration) (workflow string, at time.Time, green bool) {
	settled, failing := map[string]bool{}, false
	for _, r := range runs {
		if settled[r.Name] || r.Status != "completed" {
			continue
		}
		switch r.Conclusion {
		case "success":
			settled[r.Name] = true
		case "failure", "timed_out", "startup_failure":
			settled[r.Name], failing = true, true
			if r.UpdatedAt.After(at) && now.Sub(r.UpdatedAt) >= foldAfter {
				workflow, at = r.Name, r.UpdatedAt
			}
		}
	}

	return workflow, at, len(settled) > 0 && !failing
}
