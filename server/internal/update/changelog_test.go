package update

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/changelogwire"
)

func TestChangelogDelta(t *testing.T) {
	head, previous := strings.Repeat("a", 40), strings.Repeat("b", 40)
	other := "bbbbbbb" + strings.Repeat("c", 33)
	list := parseDeployedCommits(DeployedCommitsHeader + "\n# repo: nwverse/persona\n" +
		head + " feat: Show updates after an upgrade (#27)\n" + other + " ci: Adjust runner (#26)\n" +
		previous + " fix: Previous release (#25)\n")
	for _, tc := range []struct {
		name, since, wantSince string
		truncated              bool
		wantChanges            int
	}{
		{"previous", strings.ToUpper(previous), previous, false, 1},
		{"unique short SHA", head[:12], head, false, 0},
		{"same head", head, head, false, 0},
		{"absent", "", "", true, 2},
		{"unavailable", strings.Repeat("d", 40), "", true, 2},
		{"ambiguous", previous[:7], "", true, 2},
		{"malformed", "../../history", "", true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			since, changes, truncated := list.ChangesSince(tc.since)
			if since != tc.wantSince || len(changes) != tc.wantChanges || truncated != tc.truncated {
				t.Fatalf("since=%q changes=%+v truncated=%t", since, changes, truncated)
			}
		})
	}
}

func TestChangelogGroupsUserFacingCommits(t *testing.T) {
	var log strings.Builder
	log.WriteString(DeployedCommitsHeader + "\n# repo: nwverse/persona\n# pr: 13 " + fmt.Sprintf("%040x", 10) + "\n")
	subjects := []string{
		"feat(web)!: Add a simpler sidebar (#21)", "fix: Keep settings after restart (#20)",
		"perf(inbox): Open messages faster (#19)", "docs(internal): Explain release setup (#18)",
		"refactor(ui): Extract a helper (#17)", "test: Exercise old behavior (#16)",
		"ci: Change build order (#15)", "chore(deps): Upgrade toolchain (#14)",
		"Merge pull request #12 from contributor/branch", "fix(server): Restore unread counts",
		"fix: Duplicate subject with the same PR (#20)", "(head of PR 999)",
	}
	for i, subject := range subjects {
		fmt.Fprintf(&log, "%040x %s\n", i+1, subject)
	}
	list := parseDeployedCommits(log.String())
	_, changes, _ := list.ChangesSince("")
	if len(changes) != 4 {
		t.Fatalf("changes = %+v", changes)
	}
	for i, want := range []changelogwire.Change{
		{Kind: changelogwire.Feature, Title: "Add a simpler sidebar", PRNumber: 21, PRURL: "https://github.com/nwverse/persona/pull/21"},
		{Kind: changelogwire.Fix, Title: "Keep settings after restart", PRNumber: 20, PRURL: "https://github.com/nwverse/persona/pull/20"},
		{Kind: changelogwire.Fix, Title: "Restore unread counts", PRNumber: 13, PRURL: "https://github.com/nwverse/persona/pull/13"},
		{Kind: changelogwire.Performance, Title: "Open messages faster", PRNumber: 19, PRURL: "https://github.com/nwverse/persona/pull/19"},
	} {
		if changes[i] != want {
			t.Errorf("change %d = %+v, want %+v", i, changes[i], want)
		}
	}
}

func TestChangelogRecentWindowDoesNotTreatReceiptAsSince(t *testing.T) {
	var log strings.Builder
	log.WriteString(DeployedCommitsHeader + "\n# repo: nwverse/persona\n")
	for i := 1; i <= changelogRecentCommits+2; i++ {
		fmt.Fprintf(&log, "%040x fix: Change %d\n", i, i)
	}
	old := strings.Repeat("a", 40)
	fmt.Fprintf(&log, "%s (head of PR 999)\n", old)
	list := parseDeployedCommits(log.String())
	resolved, changes, truncated := list.ChangesSince(old)
	if resolved != "" || !truncated || len(changes) != changelogRecentCommits || !list.Contains(old) {
		t.Fatalf("resolved=%q count=%d truncated=%t", resolved, len(changes), truncated)
	}
}

// An upstream merge-base appended as "(upstream base)" when it falls outside the history window is a real deployed
// commit for the deploy proof (it stays in the commits map), but it is not a contiguous changelog boundary: the
// window between it and the oldest listed commit is missing. Requesting changes since it must stay truncated.
func TestChangelogRecentWindowDoesNotTreatBaseMarkerAsSince(t *testing.T) {
	cases := []struct {
		name   string
		marker string
	}{
		{"base marker only", "(upstream base)"},
		{"base marker after a pr receipt", "(upstream base)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var log strings.Builder
			log.WriteString(DeployedCommitsHeader + "\n# repo: nwverse/persona\n# base: " + strings.Repeat("b", 40) + "\n")
			for i := 1; i <= changelogRecentCommits+2; i++ {
				fmt.Fprintf(&log, "%040x fix: Change %d\n", i, i)
			}
			base := strings.Repeat("a", 40)
			if tc.name == "base marker after a pr receipt" {
				fmt.Fprintf(&log, "%s (head of PR 999)\n", strings.Repeat("c", 40))
			}
			fmt.Fprintf(&log, "%s %s\n", base, tc.marker)
			list := parseDeployedCommits(log.String())
			if !list.Contains(base) {
				t.Fatal("base marker sha must remain in the commits map for the deploy proof")
			}
			resolved, changes, truncated := list.ChangesSince(base)
			if resolved != "" || !truncated || len(changes) != changelogRecentCommits {
				t.Fatalf("resolved=%q count=%d truncated=%t", resolved, len(changes), truncated)
			}
		})
	}
}
