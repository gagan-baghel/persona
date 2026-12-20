package repository

import (
	"context"
	"strings"
	"testing"
)

func prLinkForTest(t *testing.T, url string) TaskLink {
	t.Helper()
	_, link, err := ParseTaskLink(url)
	if err != nil {
		t.Fatal(err)
	}
	return link
}

// A closed, unmerged superseded follow-up delivery PR may be reclassified only
// when the same task already has a confirmed merged delivery PR. Keys are built
// from live host reads, never from a caller's claim.
func TestPreserveDeliveryWithReleaseProof(t *testing.T) {
	mainPR := "https://github.com/o/r/pull/34570"
	followupPR := "https://github.com/o/r/pull/34764"
	openPR := "https://github.com/o/r/pull/34800"
	followup := prLinkForTest(t, followupPR)

	before := []TaskRepository{{RepoID: "r", Links: []TaskLink{
		prLinkForTest(t, mainPR), followup, prLinkForTest(t, openPR),
	}}}
	demoted := withTestRole(followup, LinkRoleReference)

	referenceAfter := []TaskRepository{{RepoID: "r", Links: []TaskLink{
		prLinkForTest(t, mainPR), demoted, prLinkForTest(t, openPR),
	}}}
	removedAfter := []TaskRepository{{RepoID: "r", Links: []TaskLink{
		prLinkForTest(t, mainPR), prLinkForTest(t, openPR),
	}}}

	keys := map[string]bool{followup.CanonicalURL: true}
	if err := PreserveDeliveryWithProof(before, referenceAfter, keys); err != nil {
		t.Fatalf("authorized demotion rejected: %v", err)
	}
	if err := PreserveDeliveryWithProof(before, removedAfter, keys); err != nil {
		t.Fatalf("authorized removal rejected: %v", err)
	}

	// Without a release key the owner-only guard still fires.
	if err := PreserveDelivery(before, referenceAfter); err == nil ||
		!strings.Contains(err.Error(), "only the owner can remove or reclassify") {
		t.Fatalf("unguarded demotion must stay blocked: %v", err)
	}
	if err := PreserveDeliveryWithProof(before, referenceAfter, map[string]bool{}); err == nil {
		t.Fatal("empty release keys must not authorize the demotion")
	}
	if err := PreserveDeliveryWithProof(before, referenceAfter, map[string]bool{"https://github.com/o/r/pull/99999": true}); err == nil {
		t.Fatal("a key for another URL must not authorize this demotion")
	}
}

// A closed redundant issue may be released under the same merged-sibling rule.
func TestPreserveDeliveryWithReleaseProofIssues(t *testing.T) {
	issueURL := "https://github.com/o/r/issues/34765"
	issue := prLinkForTest(t, issueURL)
	before := []TaskRepository{{RepoID: "r", Links: []TaskLink{issue}}}
	after := []TaskRepository{{RepoID: "r", Links: []TaskLink{withTestRole(issue, LinkRoleReference)}}}

	if err := PreserveDeliveryWithProof(before, after, map[string]bool{issue.CanonicalURL: true}); err != nil {
		t.Fatalf("closed issue key should be accepted by the pure guard: %v", err)
	}
}

// BuildDeliveryReleaseKeys reads every delivery link once and fails closed:
// a host error on the merged sibling yields no keys.
func TestBuildDeliveryReleaseKeys(t *testing.T) {
	mainPR := "https://github.com/o/r/pull/1"
	deadPR := "https://github.com/o/r/pull/2"
	openPR := "https://github.com/o/r/pull/3"
	links := []TaskLink{prLinkForTest(t, mainPR), prLinkForTest(t, deadPR), prLinkForTest(t, openPR)}
	states := map[string]ReviewStatus{
		prLinkForTest(t, mainPR).CanonicalURL: {State: ReviewMerged},
		prLinkForTest(t, deadPR).CanonicalURL: {State: ReviewClosed},
		prLinkForTest(t, openPR).CanonicalURL: {State: ReviewOpen},
	}
	read := func(_ context.Context, u string) (ReviewStatus, error) {
		return states[prLinkForTest(t, u).CanonicalURL], nil
	}
	keys := BuildDeliveryReleaseKeys(context.Background(), links, read)
	deadKey := prLinkForTest(t, deadPR).CanonicalURL
	if !keys[deadKey] {
		t.Fatalf("dead PR key missing from %+v", keys)
	}
	if keys[prLinkForTest(t, openPR).CanonicalURL] {
		t.Fatal("an open PR must not receive a release key")
	}

	// When the merged sibling cannot be read, no target is released.
	keys = BuildDeliveryReleaseKeys(context.Background(), links, func(_ context.Context, u string) (ReviewStatus, error) {
		if u == mainPR {
			return ReviewStatus{}, context.DeadlineExceeded
		}
		return read(context.Background(), u)
	})
	if len(keys) != 0 {
		t.Fatalf("unreadable merged sibling must fail closed, got %+v", keys)
	}

	// No merged sibling at all: even a closed target is not released.
	keys = BuildDeliveryReleaseKeys(context.Background(), links, func(_ context.Context, u string) (ReviewStatus, error) {
		return ReviewStatus{State: ReviewClosed}, nil
	})
	if len(keys) != 0 {
		t.Fatalf("without a merged sibling no key may exist, got %+v", keys)
	}
}

func withTestRole(l TaskLink, role string) TaskLink {
	l.Role = role
	return l
}

// OtherReviewLink must preserve the root helper's exact pre-move classification.
func TestOtherReviewLinkParity(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"https://github.com/o/r/pull/34764", false}, // GitHub /pull is the GitHub gate's
		{"https://github.com/Owner/Repo/pull/123", false},
		{"https://gitlab.com/g/r/-/merge_requests/1", true},
		{"http://gitlab.example.com/team/app/merge_requests/3", true},
		{"https://git.example.test/team/app/merge_requests/3", true},
		{"https://github.com/o/r/issues/9", false},
		{"", false},
		{"https://elsewhere.example.test/g/r/merge_requests", false}, // no numeric id
	} {
		if got := OtherReviewLink(tc.raw); got != tc.want {
			t.Errorf("OtherReviewLink(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

// Adapter state casing must not strand a legitimate closed MR: "Closed" is the
// same terminal state as the canonical "closed", while "Merged" stays excluded.
func TestBuildDeliveryReleaseKeysAcceptsStateCasing(t *testing.T) {
	mainPR := prLinkForTest(t, "https://github.com/o/r/pull/1")
	deadPR := prLinkForTest(t, "https://github.com/o/r/pull/2")
	links := []TaskLink{mainPR, deadPR}
	states := map[string]ReviewStatus{
		mainPR.CanonicalURL: {State: "Merged"}, // non-canonical casing from an adapter
		deadPR.CanonicalURL: {State: "Closed"},
	}
	read := func(_ context.Context, u string) (ReviewStatus, error) {
		return states[u], nil
	}
	keys := BuildDeliveryReleaseKeys(context.Background(), links, read)
	if !keys[deadPR.CanonicalURL] {
		t.Fatalf("capitalized Closed/Merged adapter states must still authorize, keys=%+v", keys)
	}
}
