package update

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	oldHub   = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	newHub   = "cccccccccccccccccccccccccccccccccccccccc"
	mergeSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

func TestParseDeployedCommits(t *testing.T) {
	l := parseDeployedCommits(DeployedCommitsHeader + "\n# repo: Owner/Repo.git\n" +
		newHub + " feat: the newest (#12)\n" +
		mergeSHA + " Merge pull request #9 from someone/branch\n" +
		oldHub + " fix: an older one (#12)\n" +
		"not a line\n")
	if l == nil || l.repo != "owner/repo" || l.head != newHub || len(l.history) != 3 {
		t.Fatalf("%+v", l)
	}
	if l.prs[12] != (deploymentReceipt{sha: newHub}) || l.prs[9] != (deploymentReceipt{sha: mergeSHA}) || len(l.prs) != 2 {
		t.Fatalf("prs %+v", l.prs)
	}
	if !l.runs(newHub[:9]) || !l.runs(strings.ToUpper(newHub)) || l.runs(oldHub) || l.runs("cccc") {
		t.Fatal("runs")
	}
	for _, bad := range []string{"", "# repo: o/r\n" + newHub + " x (#1)\n", DeployedCommitsHeader + "\n" + newHub + " x (#1)\n",
		DeployedCommitsHeader + "\n# repo: o/r\n"} {
		if parseDeployedCommits(bad) != nil {
			t.Errorf("read %q as a file", bad)
		}
	}
}

func TestDeployedCommitsPRHeads(t *testing.T) {
	head, unlisted := strings.Repeat("d", 40), strings.Repeat("e", 40)
	l := parseDeployedCommits(DeployedCommitsHeader + "\n# repo: o/r\n# pr: 31 " + strings.ToUpper(head) + "\n# pr: #32 " + unlisted +
		"\n# pr: 9 " + oldHub + "\n# pr: x " + head + "\n" +
		newHub + " Merge branch 'fix/31-thing' into local\n" +
		head + " feat: the open PR's head\n" +
		mergeSHA + " Merge pull request #9 from someone/branch\n" +
		oldHub + " fix: an older one (#12)\n")
	if l == nil || l.head != newHub || len(l.history) != 4 {
		t.Fatalf("%+v", l)
	}
	if l.prs[31] != (deploymentReceipt{sha: head, byHead: true}) ||
		l.prs[9] != (deploymentReceipt{sha: mergeSHA}) || l.prs[12] != (deploymentReceipt{sha: oldHub}) || len(l.prs) != 3 {
		t.Fatalf("prs %+v", l.prs)
	}
}

type baseForgeStub struct {
	contains map[[2]string]bool // base, head → contains
	found    map[[2]string]bool
	err      error
	calls    int
}

func (f *baseForgeStub) Contains(_ context.Context, _ string, base, head string) (bool, bool, error) {
	f.calls++
	if f.err != nil {
		return false, false, f.err
	}
	key := [2]string{base, head}
	return f.contains[key], f.found[key], nil
}

// A merged PR whose merge commit fell outside the listed history window is still in a local integration build when
// the manifest records the upstream base that lists the merge.
func TestResolveUncertainDeployByBase(t *testing.T) {
	const (
		merge = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		base  = "cccccccccccccccccccccccccccccccccccccccc"
	)
	list := parseDeployedCommits(DeployedCommitsHeader + "\n# repo: o/r\n# base: " + base + "\n" +
		"dddddddddddddddddddddddddddddddddddddddd local integration head\n" + base + " main baseline\n")
	if list == nil || list.Base() != base {
		t.Fatalf("base not parsed: %+v", list)
	}
	f := &baseForgeStub{contains: map[[2]string]bool{{merge, base}: true}, found: map[[2]string]bool{{merge, base}: true}}
	got, err := list.ResolveUncertainDeploy(context.Background(), f, "o/r", "unverified", merge, nil)
	if err != nil || got != DeployStateIn || f.calls != 1 {
		t.Fatalf("merged PR via base: state=%q err=%v calls=%d", got, err, f.calls)
	}
}

// The strict side: a merge not contained by the base, a base missing from the history, an absent base line, an
// unconfirmed merge, a missing manifest and a compare error all stay fail-closed at not_in (or keep the state).
func TestResolveUncertainDeployStrict(t *testing.T) {
	const merge = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const base = "cccccccccccccccccccccccccccccccccccccccc"
	withBase := func(history string) *DeploymentHistory {
		return parseDeployedCommits(DeployedCommitsHeader + "\n# repo: o/r\n# base: " + base + "\n" + history)
	}
	cases := []struct {
		name    string
		list    *DeploymentHistory
		state   string
		merge   string
		forge   *baseForgeStub
		want    string
		wantErr bool
		calls   int
	}{
		{
			name:  "merge not ancestor of base",
			list:  withBase("dddddddddddddddddddddddddddddddddddddddd head\n" + base + " base\n"),
			state: "unverified", merge: merge,
			forge: &baseForgeStub{contains: map[[2]string]bool{{merge, base}: false}, found: map[[2]string]bool{{merge, base}: true}},
			want:  DeployStateNotIn, calls: 1,
		},
		{
			name:  "base outside listed history",
			list:  withBase("dddddddddddddddddddddddddddddddddddddddd head\n"),
			state: "unverified", merge: merge, forge: &baseForgeStub{}, want: DeployStateNotIn,
		},
		{
			name:  "no base line",
			list:  parseDeployedCommits(DeployedCommitsHeader + "\n# repo: o/r\ndddddddddddddddddddddddddddddddddddddddd head\n"),
			state: "unverified", merge: merge, forge: &baseForgeStub{}, want: DeployStateNotIn,
		},
		{
			name:  "unconfirmed merge",
			list:  withBase("dddddddddddddddddddddddddddddddddddddddd head\n" + base + " base\n"),
			state: "unverified", merge: "", forge: &baseForgeStub{}, want: DeployStateNotIn,
		},
		{
			name:  "github outage keeps prior error",
			list:  withBase("dddddddddddddddddddddddddddddddddddddddd head\n" + base + " base\n"),
			state: "unknown", merge: merge, forge: &baseForgeStub{}, want: DeployStateNotIn,
		},
		{
			name:  "base compare fails closed",
			list:  withBase("dddddddddddddddddddddddddddddddddddddddd head\n" + base + " base\n"),
			state: "unverified", merge: merge, forge: &baseForgeStub{err: errors.New("network")},
			want: DeployStateNotIn, wantErr: true, calls: 1,
		},
		{
			name:  "base unknown to github",
			list:  withBase("dddddddddddddddddddddddddddddddddddddddd head\n" + base + " base\n"),
			state: "unverified", merge: merge, forge: &baseForgeStub{found: map[[2]string]bool{{merge, base}: false}},
			want: DeployStateNotIn, calls: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prior := errors.New("prior")
			got, err := tc.list.ResolveUncertainDeploy(context.Background(), tc.forge, "o/r", tc.state, tc.merge, prior)
			if got != tc.want || tc.forge.calls != tc.calls {
				t.Fatalf("state=%q calls=%d, want %q calls=%d", got, tc.forge.calls, tc.want, tc.calls)
			}
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "base compare") {
					t.Fatalf("err=%v, want base compare failure", err)
				}
			} else if tc.state == "unknown" && !errors.Is(err, prior) {
				t.Fatalf("prior error lost: %v", err)
			}
		})
	}
}

// A merge commit directly present in the listed history is local proof with no forge call.
func TestResolveUncertainDeployMergeListed(t *testing.T) {
	const merge = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	list := parseDeployedCommits(DeployedCommitsHeader + "\n# repo: o/r\n" +
		"dddddddddddddddddddddddddddddddddddddddd head\n" + merge + " merge (#9)\n")
	f := &baseForgeStub{}
	got, err := list.ResolveUncertainDeploy(context.Background(), f, "o/r", "unverified", merge, nil)
	if err != nil || got != DeployStateIn || f.calls != 0 {
		t.Fatalf("state=%q err=%v calls=%d", got, err, f.calls)
	}
}

func TestPruneStaleDeployedCommits(t *testing.T) {
	dir := t.TempDir()
	oldSHA := "1111111111111111111111111111111111111111"
	curSHA := "2222222222222222222222222222222222222222"
	stale := filepath.Join(dir, "stale.txt")
	matching := filepath.Join(dir, "matching.txt")
	other := filepath.Join(dir, "other.txt")
	target := filepath.Join(dir, "target.txt")
	link := filepath.Join(dir, "link.txt")
	for path, body := range map[string]string{
		stale:    DeployedCommitsHeader + "\n# repo: example/persona\n" + oldSHA + " fix: old (#1)\n",
		matching: DeployedCommitsHeader + "\n# repo: example/persona\n" + curSHA + " fix: current (#2)\n",
		other:    "not a deployed commits manifest\n",
		target:   DeployedCommitsHeader + "\n# repo: example/persona\n" + oldSHA + " fix: linked (#1)\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	paths := []string{stale, stale, matching, other, link, filepath.Join(dir, "missing.txt")}

	// Unknown or too-short head must not remove anything.
	if removed, err := PruneStaleDeployedCommits(paths, "short"); err != nil || len(removed) != 0 {
		t.Fatalf("short head: removed=%v err=%v", removed, err)
	}
	removed, err := PruneStaleDeployedCommits(paths, curSHA)
	if err != nil {
		t.Fatalf("PruneStaleDeployedCommits: %v", err)
	}
	if len(removed) != 1 || removed[0] != stale {
		t.Fatalf("removed = %v, want [%s]", removed, stale)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale file still present: %v", err)
	}
	for _, keep := range []string{matching, other, target, link} {
		if _, err := os.Lstat(keep); err != nil {
			t.Fatalf("expected %s to remain: %v", filepath.Base(keep), err)
		}
	}
}
