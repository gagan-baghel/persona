package gates

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestNormalizePRRefLowersOnlyAnHTTPURLsSchemeAndHost(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"  /  ", ""},
		{" https://GitHub.com/Org/Repo/pull/1/ ", "https://github.com/Org/Repo/pull/1"},
		{"HTTP://me@Example.COM/Org/Repo/pull/2", "http://me@example.com/Org/Repo/pull/2"},
		{"https://GITHUB.com?Q=Y#Frag", "https://github.com?Q=Y#Frag"},
		{"ftp://Host/Path", "ftp://Host/Path"},
		{"Org/Repo#12", "Org/Repo#12"},
	} {
		if got := NormalizePRRef(tc.in); got != tc.want {
			t.Errorf("NormalizePRRef(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseBlockedByPRsKeepsTheFirstOfEachPR(t *testing.T) {
	got, err := ParseBlockedByPRs([]string{
		"https://GitHub.com/o/r/pull/1/",
		"https://github.com/O/R/pull/1",
		"https://github.com/o/r/pull/2",
	})
	want := []string{"https://github.com/o/r/pull/1", "https://github.com/o/r/pull/2"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseBlockedByPRs = %q, %v; want %q", got, err, want)
	}
	if got, err := ParseBlockedByPRs(nil); got != nil || err != nil {
		t.Fatalf("ParseBlockedByPRs(nil) = %q, %v; want nothing", got, err)
	}
}

func TestParseBlockedByPRsRefusesWhatIsNoHTTPSURL(t *testing.T) {
	tooMany := make([]string, maxBlockedByPRURLs+1)
	for i := range tooMany {
		tooMany[i] = "https://github.com/o/r/pull/1"
	}
	for _, tc := range []struct {
		name string
		in   []string
		want string
	}{
		{"too many", tooMany, "at most 20"},
		{"empty", []string{"https://github.com/o/r/pull/1", " / "}, "empty URL"},
		{"plain http", []string{"http://github.com/o/r/pull/1"}, "valid https://"},
		{"no host", []string{"https:///o/r/pull/1"}, "valid https://"},
		{"no scheme", []string{"o/r#1"}, "valid https://"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseBlockedByPRs(tc.in)
			if got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseBlockedByPRs = %q, %v; want an error with %q", got, err, tc.want)
			}
		})
	}
}

func TestLaterResolutionOrdersByTimeThenID(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	resolved := func(id string, at time.Time) db.TodoBlockerRow { return db.TodoBlockerRow{ID: id, ResolvedAt: &at} }
	open := db.TodoBlockerRow{ID: "z"}
	for _, tc := range []struct {
		name          string
		row, previous db.TodoBlockerRow
		want          bool
	}{
		{"later beats earlier", resolved("a", t1), resolved("b", t0), true},
		{"earlier loses", resolved("b", t0), resolved("a", t1), false},
		{"resolved beats none", resolved("a", t0), open, true},
		{"unresolved never wins", open, db.TodoBlockerRow{}, false},
		{"same instant, greater id", resolved("b", t0), resolved("a", t0), true},
		{"same instant, smaller id", resolved("a", t0), resolved("b", t0), false},
	} {
		if got := LaterResolution(tc.row, tc.previous); got != tc.want {
			t.Errorf("%s: LaterResolution = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRepoGateWaitNamesTheBlockingPR(t *testing.T) {
	const pr = "https://github.com/org/web/pull/2"
	gate := func(state assistantwire.TodoRepoGateState, reason string) *assistantwire.RepoGate {
		return &assistantwire.RepoGate{State: state, TargetCount: 1, BlockingRepo: " org/web ", BlockingPr: " " + pr + " ", Reason: reason}
	}
	for _, tc := range []struct {
		name string
		gate *assistantwire.RepoGate
		want []assistantwire.TodoWaitPRBlocker
	}{
		{"checks failing", gate(assistantwire.TodoRepoGateStateBlockedCi, "ci_failed"),
			[]assistantwire.TodoWaitPRBlocker{assistantwire.TodoWaitPRBlockerChecksFailing}},
		{"conflicts", gate(assistantwire.TodoRepoGateStateBlockedConflict, "merge_conflicts"),
			[]assistantwire.TodoWaitPRBlocker{assistantwire.TodoWaitPRBlockerConflicts}},
		{"changes requested", gate(assistantwire.TodoRepoGateStateBlockedChanges, "changes_requested"),
			[]assistantwire.TodoWaitPRBlocker{assistantwire.TodoWaitPRBlockerChangesRequested}},
		{"review required", gate(assistantwire.TodoRepoGateStateAwaitingReview, "review_required"),
			[]assistantwire.TodoWaitPRBlocker{assistantwire.TodoWaitPRBlockerReviewRequired}},
		{"checks pending", gate(assistantwire.TodoRepoGateStateChecksPending, "checks_pending"),
			[]assistantwire.TodoWaitPRBlocker{assistantwire.TodoWaitPRBlockerChecksPending}},
		{"open, no reason to name", gate(assistantwire.TodoRepoGateStateChecksPending, "pr_open"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !OpenNonDraftPR(tc.gate) {
				t.Fatalf("OpenNonDraftPR(%+v) = false, want true", tc.gate)
			}
			w := RepoGateWait(tc.gate)
			if w == nil || w.Kind != assistantwire.TodoWaitKindPrMerge || w.URL != pr || !reflect.DeepEqual(w.PrBlockers, tc.want) {
				t.Fatalf("RepoGateWait = %+v, want a PR merge wait on %s with blockers %v", w, pr, tc.want)
			}
		})
	}
}

func TestRepoGateWaitIsNilWithoutAnOpenNonDraftPR(t *testing.T) {
	for _, tc := range []struct {
		name string
		gate *assistantwire.RepoGate
	}{
		{"no gate", nil},
		{"ready", &assistantwire.RepoGate{State: assistantwire.TodoRepoGateStateReady, TargetCount: 1}},
		{"missing PR", &assistantwire.RepoGate{State: assistantwire.TodoRepoGateStateMissingPr, TargetCount: 1}},
		{"reference only", &assistantwire.RepoGate{State: assistantwire.TodoRepoGateStateReferenceOnly}},
		{"draft", &assistantwire.RepoGate{State: assistantwire.TodoRepoGateStateAwaitingReview, TargetCount: 1, Reason: "draft_pr"}},
		{"no target", &assistantwire.RepoGate{State: assistantwire.TodoRepoGateStateBlockedCi}},
	} {
		if OpenNonDraftPR(tc.gate) || RepoGateWait(tc.gate) != nil {
			t.Errorf("%s: OpenNonDraftPR = %v, RepoGateWait = %+v; want false and nil", tc.name, OpenNonDraftPR(tc.gate), RepoGateWait(tc.gate))
		}
	}
}

func TestAssessDeliveryProvesMergeOnlyWhenEveryTargetMerged(t *testing.T) {
	merged := func(key, url string) Repo {
		return Repo{RepoKey: key, IsTarget: true, PRs: []RepoPR{{URL: url, State: "merged"}}}
	}
	reference := Repo{RepoKey: "docs", PRs: []RepoPR{{URL: "https://github.com/o/docs/pull/9", State: "open", Checks: "failure"}}}
	gate, proof := AssessDelivery([]Repo{merged("api", "https://github.com/o/api/pull/1"), reference, merged("web", "https://github.com/o/web/pull/2")})
	want := []string{"https://github.com/o/api/pull/1", "https://github.com/o/web/pull/2"}
	if gate == nil || gate.State != assistantwire.TodoRepoGateStateReady || gate.ReferenceCount != 1 || !reflect.DeepEqual(proof, want) {
		t.Fatalf("AssessDelivery = %+v, %q; want ready with proof %q", gate, proof, want)
	}
	approved := Repo{RepoKey: "web", IsTarget: true, PRs: []RepoPR{{URL: "https://github.com/o/web/pull/2", State: "open", Review: "approved", Checks: "success"}}}
	gate, proof = AssessDelivery([]Repo{merged("api", "https://github.com/o/api/pull/1"), approved})
	if gate == nil || gate.State != assistantwire.TodoRepoGateStateReady || proof != nil {
		t.Fatalf("AssessDelivery = %+v, %q; want ready with no proof while one target is unmerged", gate, proof)
	}
	if gate, proof := AssessDelivery(nil); gate != nil || proof != nil {
		t.Fatalf("AssessDelivery(nil) = %+v, %q; want nothing", gate, proof)
	}
}
