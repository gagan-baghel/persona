package taskapp_test

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
)

func TestInboxTaskRefsKeepKindOffGitHub(t *testing.T) {
	refs := taskapp.InboxRefs("https://git.example.com/example/project/pull/7 https://github.com/Example/Project/issues/7", false)
	if len(refs) != 2 || refs[0] != "https://git.example.com/example/project/pull/7" || refs[1] != "github.com/example/project#7" {
		t.Fatalf("refs %v", refs)
	}
	if got := taskapp.InboxBareRefs("#12, (#13) a#14 x/y#15 https://h/p#16 &#17;"); len(got) != 2 || got[0] != 12 || got[1] != 13 {
		t.Fatalf("bare %v", got)
	}
}

func TestInboxTaskIndexReusesMatchItemWithCurrentCloses(t *testing.T) {
	const repo = "example/project"
	const base = "https://github.com/" + repo
	idx := taskapp.NewInboxTaskIndex()
	idx.Add(taskapp.NewMatchTask("first-pr", base+"/pull/40", nil, "", "", nil), nil)
	idx.Add(taskapp.NewMatchTask("second-pr", base+"/pull/41", nil, "", "", nil), nil)
	idx.Add(taskapp.NewMatchTask("prose", "", nil, "", "Follow "+repo+"#8", nil), nil)

	pr := taskapp.NewMatchItem("See "+base+"/issues/8", repo, 40, base+"/pull/40/files")
	if got := idx.Match(pr, nil); got != "first-pr" {
		t.Errorf("direct PR match = %q, want first-pr", got)
	}
	prose := taskapp.NewMatchItem("See "+repo+"#8", repo, 7, "")
	issue := taskapp.NewMatchItem(base+"/issues/7", repo, 7, base+"/issues/7")
	for _, tc := range []struct {
		closingPR uint64
		want      string
	}{{40, "first-pr"}, {41, "second-pr"}} {
		closes := map[string][]uint64{taskapp.GitHubRef(repo, 7): {tc.closingPR}}
		if got := idx.Match(prose, closes); got != "prose" {
			t.Errorf("prose match = %q, want prose", got)
		}
		if got := idx.Match(issue, closes); got != tc.want {
			t.Errorf("closing PR %d matched %q, want %q", tc.closingPR, got, tc.want)
		}
	}
}

func TestNormalizeTaskLinkURLMultiHost(t *testing.T) {
	cases := []struct {
		raw      string
		wantURL  string
		wantKind string
		wantOK   bool
	}{
		{
			raw:      "https://git.example.com/Team/App/merge_requests/881?tab=diff#note_12",
			wantURL:  "https://git.example.com/team/app/merge_requests/881",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://git.example.com/Org/Sub/App/merge_requests/881/commits/abcdef)",
			wantURL:  "https://git.example.com/org/sub/app/merge_requests/881",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://gitlab.com/Group/Sub/App/merge_requests/42/diffs#note_9",
			wantURL:  "https://gitlab.com/group/sub/app/-/merge_requests/42",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://gitlab.example.com/Group/App/-/merge_requests/19/pipelines",
			wantURL:  "https://gitlab.example.com/group/app/-/merge_requests/19",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://codeberg.org/Owner/Repo/pulls/12/files",
			wantURL:  "https://codeberg.org/owner/repo/pulls/12",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://bitbucket.org/Workspace/Repo/pull-requests/9/diff",
			wantURL:  "https://bitbucket.org/workspace/repo/pull-requests/9",
			wantKind: "pull_request",
			wantOK:   true,
		},
		{
			raw:      "https://git.example.com/Org/Team/App/issues/55#note_1",
			wantURL:  "https://git.example.com/org/team/app/issues/55",
			wantKind: "issue",
			wantOK:   true,
		},
		{
			raw:    "https://github.com/owner/repo/merge_requests/7",
			wantOK: false,
		},
		{
			raw:    "https://user:pass@git.example.com/team/app/merge_requests/7",
			wantOK: false,
		},
	}
	for _, tc := range cases {
		gotURL, gotKind, gotOK := taskapp.NormalizeTaskLinkURL(tc.raw)
		if gotOK != tc.wantOK || gotURL != tc.wantURL || gotKind != tc.wantKind {
			t.Errorf("NormalizeTaskLinkURL(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.raw, gotURL, gotKind, gotOK, tc.wantURL, tc.wantKind, tc.wantOK)
		}
	}
}

func TestInboxLinkRefAndNormalizePRURLGitLabMR(t *testing.T) {
	refCases := []struct {
		raw      string
		wantRef  string
		wantKind string
	}{
		{
			raw:      "https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42",
			wantRef:  "https://gitlab.example.com/group/sub/project/-/merge_requests/42",
			wantKind: "pull_request",
		},
		{
			raw:      "https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42/diffs?view=parallel#note_99",
			wantRef:  "https://gitlab.example.com/group/sub/project/-/merge_requests/42",
			wantKind: "pull_request",
		},
		{
			raw:      "https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42/commits/",
			wantRef:  "https://gitlab.example.com/group/sub/project/-/merge_requests/42",
			wantKind: "pull_request",
		},
		{
			raw:      "https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42/pipelines",
			wantRef:  "https://gitlab.example.com/group/sub/project/-/merge_requests/42",
			wantKind: "pull_request",
		},
		{
			raw:      "https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42/notes",
			wantRef:  "https://gitlab.example.com/group/sub/project/-/merge_requests/42",
			wantKind: "pull_request",
		},
		{
			raw:      "https://gitlab.com/Group/Sub/Project/merge_requests/77/diffs#note_1",
			wantRef:  "https://gitlab.com/group/sub/project/-/merge_requests/77",
			wantKind: "pull_request",
		},
		{
			raw:      "https://www.gitlab.com/Group/Project/-/merge_requests/15/overview",
			wantRef:  "https://gitlab.com/group/project/-/merge_requests/15",
			wantKind: "pull_request",
		},
		{
			raw:      "https://gitlab.example.com/Group/Project/-/issues/88?state=opened#note_3",
			wantRef:  "https://gitlab.example.com/group/project/-/issues/88",
			wantKind: "issue",
		},
		{
			raw:      "https://github.com/Owner/Repo/pull/123/files",
			wantRef:  "github.com/owner/repo#123",
			wantKind: "pull_request",
		},
		{
			raw:      "https://user:secret@gitlab.example.com/group/project/-/merge_requests/42",
			wantRef:  "",
			wantKind: "",
		},
	}
	for _, tc := range refCases {
		gotRef, gotKind := taskapp.InboxLinkRef(tc.raw)
		if gotRef != tc.wantRef || gotKind != tc.wantKind {
			t.Errorf("InboxLinkRef(%q) = (%q, %q), want (%q, %q)", tc.raw, gotRef, gotKind, tc.wantRef, tc.wantKind)
		}
	}

	// Verify InboxRefs extracts identical canonical refs from prose containing GitLab MR subpaths.
	prose := "Please check https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42/diffs#note_9 and https://gitlab.example.com/Group/Project/-/issues/88."
	allRefs := taskapp.InboxRefs(prose, false)
	if len(allRefs) != 2 ||
		allRefs[0] != "https://gitlab.example.com/group/sub/project/-/merge_requests/42" ||
		allRefs[1] != "https://gitlab.example.com/group/project/-/issues/88" {
		t.Fatalf("InboxRefs(all) = %v", allRefs)
	}
	issueRefs := taskapp.InboxRefs(prose, true)
	if len(issueRefs) != 1 || issueRefs[0] != "https://gitlab.example.com/group/project/-/issues/88" {
		t.Fatalf("InboxRefs(issuesOnly) = %v", issueRefs)
	}

	// Verify NormalizePRURL matches canonical GitLab MR URLs across subpaths, legacy gitlab.com paths, and casing.
	pairs := [][2]string{
		{
			"https://gitlab.example.com/Group/Sub/Project/-/merge_requests/42/diffs?view=inline#note_1",
			"https://gitlab.example.com/group/sub/project/-/merge_requests/42",
		},
		{
			"https://gitlab.com/Group/Project/merge_requests/9/commits",
			"https://gitlab.com/group/project/-/merge_requests/9/",
		},
		{
			"https://www.gitlab.com/Group/Project/-/merge_requests/9/pipelines",
			"https://gitlab.com/group/project/-/merge_requests/9",
		},
		{
			"https://github.com/Owner/Repo/pull/5/files?w=1",
			"https://github.com/owner/repo/pull/5/",
		},
		{
			"https://custom.example.test/reviews/99?tab=1#top",
			"https://custom.example.test/reviews/99/",
		},
	}
	for _, p := range pairs {
		a, b := taskapp.NormalizePRURL(p[0]), taskapp.NormalizePRURL(p[1])
		if a == "" || a != b {
			t.Errorf("NormalizePRURL mismatch: %q -> %q vs %q -> %q", p[0], a, p[1], b)
		}
	}
}

// PRObjectURL keeps a page below a PR distinct from the PR, where NormalizePRURL folds it in: a park's evidence must name
// the PR itself (#24499).
func TestPRObjectURLKeepsPagesBelowThePR(t *testing.T) {
	for _, c := range []struct{ raw, object, normalized string }{
		{"https://github.com/Example/App/pull/12/", "https://github.com/example/app/pull/12", "https://github.com/example/app/pull/12"},
		{" https://github.com/example/app/pull/12?w=1#top ", "https://github.com/example/app/pull/12", "https://github.com/example/app/pull/12"},
		{"https://github.com/example/app/pull/12/files", "https://github.com/example/app/pull/12/files", "https://github.com/example/app/pull/12"},
		{"https://example.org/releases/next/", "https://example.org/releases/next", "https://example.org/releases/next"},
	} {
		if got := taskapp.PRObjectURL(c.raw); got != c.object {
			t.Errorf("PRObjectURL(%q) = %q, want %q", c.raw, got, c.object)
		}
		if got := taskapp.NormalizePRURL(c.raw); got != c.normalized {
			t.Errorf("NormalizePRURL(%q) = %q, want %q", c.raw, got, c.normalized)
		}
	}
}

// A pull or merge request has one key whatever form a link to it takes: its comment anchors, query, trailing slash,
// pages below it and the case of its host and path change nothing, the same in InboxLinkRef as in PRKey.
func TestPRKeyIsOneKeyForEveryFormOfAPR(t *testing.T) {
	for want, forms := range map[string][]string{
		"https://ghe.example.com/team/app/pull/5":             {"https://GHE.example.com/Team/App/pull/5#issuecomment-1", "https://ghe.example.com/team/app/PULL/5/files", "https://ghe.example.com/team/app/pull/5/?w=1"},
		"https://github.com/example/app/pull/6":               {"https://github.com/Example/App/PULL/6/commits", "https://www.github.com/example/app/pull/6#r1"},
		"https://gitlab.example.com/g/app/-/merge_requests/7": {"https://gitlab.example.com/G/App/-/MERGE_REQUESTS/7/diffs?view=inline#note_2"},
	} {
		wantRef, _ := taskapp.InboxLinkRef(want)
		for _, raw := range forms {
			if ref, kind := taskapp.InboxLinkRef(raw); taskapp.PRKey(raw) != want || taskapp.NormalizePRURL(raw) != want || ref != wantRef || kind != "pull_request" {
				t.Errorf("%s: key %q, normalized %q, ref %q %q; want %s (%s)", raw, taskapp.PRKey(raw), taskapp.NormalizePRURL(raw), ref, kind, want, wantRef)
			}
		}
	}
	if got := taskapp.PRKey("https://github.com/example/app/issues/6"); got != "" {
		t.Errorf("an issue has a PR key: %q", got)
	}
	if got := taskapp.NormalizePRURL("https://review.example.com/c/12/?tab=1#c3"); got != "https://review.example.com/c/12" {
		t.Errorf("a link on an unknown host kept its query or anchor: %q", got)
	}
}

// An Inbox item about one object is about that object alone, its connector's address first; only an item about none
// is about every PR or MR its mail text links.
func TestInboxItemPRsIsTheItemsOwnObjectFirst(t *testing.T) {
	const pr, mr = "https://github.com/example/app/pull/1", "https://gitlab.com/example/app/-/merge_requests/2"
	for _, tc := range []struct {
		name         string
		links, texts []string
		mailID       string
		want         []string
		own          bool
	}{
		{name: "its address over its tags", links: []string{pr + "#issuecomment-1", "", "", "", mr}, want: []string{pr}, own: true},
		{name: "its open link when its address names nothing", links: []string{"https://ci.example.com/run/3", mr + "/diffs"}, want: []string{mr}, own: true},
		{name: "an issue's thread", links: []string{"https://github.com/example/app/issues/4", mr}},
		{name: "a pull request's mail", mailID: "<example/app/pull/1/c5@example.com>", texts: []string{"See " + mr}, want: []string{pr}, own: true},
		{name: "a mail about no object", mailID: "<note_1@gitlab.example.com>", texts: []string{"See " + mr + "#note_1 and " + pr + "/files", "Again " + mr}, want: []string{mr, pr}},
	} {
		if prs, own := taskapp.InboxItemPRs(tc.links, tc.mailID, tc.texts); !slices.Equal(prs, tc.want) || own != tc.own {
			t.Errorf("%s: %v %v, want %v %v", tc.name, prs, own, tc.want, tc.own)
		}
	}
}

// A task's stage PR is its own whatever else it is bound to: a task delivering an issue, or another PR, keeps the
// Inbox items about the PR it opened.
func TestATaskKeepsItsStagePRBesideItsBindings(t *testing.T) {
	const base = "https://github.com/example/app"
	for bound, kind := range map[string]string{base + "/issues/70": "issue", base + "/pull/72": "pull_request"} {
		rows := []repository.TaskRepository{{Links: []repository.TaskLink{{CanonicalURL: bound, Kind: kind, Role: repository.LinkRoleDelivery}}}}
		idx := taskapp.NewInboxTaskIndex()
		idx.Add(taskapp.NewMatchTask("dev", base+"/pull/71", nil, "", "", nil), rows)
		ref, _ := taskapp.InboxLinkRef(base + "/pull/71")
		if !idx.IsStagePR(ref, "dev") || idx.OutsideTaskScope("dev", base+"/pull/71#issuecomment-1", []string{base + "/pull/71"}, "example/app", 71, false, true, rows) {
			t.Errorf("a task bound to %s lost the stage PR it opened", bound)
		}
		if got := idx.Match(taskapp.NewMatchItem("", "example/app", 71, base+"/pull/71"), nil); got != "dev" {
			t.Errorf("a comment on the stage PR of a task bound to %s matched %q", bound, got)
		}
	}
}

// A task waits on a PR an Inbox item is about while its wait names it and it has not made it a reference or removed it;
// a merge conflict notice is never a wait's.
func TestWaitsOnPRIsTheWaitedPRAlone(t *testing.T) {
	const pr = "https://github.com/example/app/pull/80"
	for _, tc := range []struct {
		name, wait, kind string
		excluded         map[string]bool
		want             bool
	}{
		{"a comment on the PR it waits on", pr + "/files", "mention", nil, true},
		{"a comment on another PR", "https://github.com/example/app/pull/81", "mention", nil, false},
		{"a merge conflict notice", pr, "review_conflict", nil, false},
		{"a PR it made a reference", pr, "mention", map[string]bool{pr: true}, false},
		{"no wait", "", "mention", nil, false},
	} {
		if got := taskapp.WaitsOnPR(tc.wait, tc.kind, []string{pr}, tc.excluded); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A wait on a PR the task made a reference or removed is no wait; a wait on anything else always is.
func TestWaitExcludedOnlyForAnExcludedPR(t *testing.T) {
	const pr = "https://github.com/example/app/pull/80"
	excluded := map[string]bool{pr: true, "": true}
	if !taskapp.WaitExcluded(pr+"#issuecomment-1", excluded) || taskapp.WaitExcluded("https://deploy.example.com/run/3", excluded) ||
		taskapp.WaitExcluded("https://github.com/example/app/pull/81", excluded) || taskapp.WaitExcluded("", excluded) {
		t.Error("a wait was excluded on something other than a PR the task made a reference or removed")
	}
}

// An item about PRs links to a task delivering any of them, never by an issue its text names.
func TestAnItemAboutPRsLinksByThemAlone(t *testing.T) {
	const base = "https://github.com/example/app"
	idx := taskapp.NewInboxTaskIndex()
	idx.Add(taskapp.NewMatchTask("issue-task", "", nil, "", "", nil), []repository.TaskRepository{{Links: []repository.TaskLink{{
		CanonicalURL: base + "/issues/60", Kind: "issue", Role: repository.LinkRoleDelivery}}}})
	idx.Add(taskapp.NewMatchTask("pr-task", base+"/pull/65", nil, "", "", nil), nil)
	in := taskapp.NewInboxTaskLinkInputs("mail", "", "", "CI failed on "+base+"/pull/64, which fixes "+base+"/issues/60", "", "", nil)
	if got := idx.Match(in.MatchItem(), nil); got != "issue-task" {
		t.Errorf("an item about no PR did not link by the issue its text names: %q", got)
	}
	if got := idx.Match(in.About([]string{base + "/pull/64"}).MatchItem(), nil); got != "" {
		t.Errorf("an item about a PR no task delivers linked by its text: %q", got)
	}
	if got := idx.Match(in.About([]string{base + "/pull/64", base + "/pull/65"}).MatchItem(), nil); got != "pr-task" {
		t.Errorf("an item about two PRs did not link to the task delivering one: %q", got)
	}
}
