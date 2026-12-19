package projection

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func parkedFact(id string, ev *ParkEvidence) Facts {
	return Facts{
		ID:        id,
		Title:     id,
		CreatedAt: hours(-5),
		UpdatedAt: hours(-2),
		Origin:    "conv_main",
		Supervision: &Supervision{
			State:     reviewParked,
			UpdatedAt: hours(-2),
			Parked: &Parked{
				Reason:    "Waiting on external blocker",
				Until:     testNow.Add(4 * time.Hour),
				WaitingOn: parkExternalEvent,
				Evidence:  ev,
			},
			Reviews: []Review{{At: hours(-2), Verdict: reviewParked}},
		},
	}
}

func prWaitingFact(id, prURL string) Facts {
	return Facts{
		ID:        id,
		Title:     id,
		CreatedAt: hours(-4),
		UpdatedAt: hours(-1),
		Origin:    "conv_main",
		PRURL:     prURL,
		PRStatus: &PRStatus{
			URL:       prURL,
			State:     prOpen,
			CheckedAt: testNow.Add(-5 * time.Minute),
		},
	}
}

func TestSharedBlockersGroupEquivalentPRLinks(t *testing.T) {
	list := []Facts{
		parkedFact("todo_a", &ParkEvidence{Kind: parkExternalEvent, URL: "https://github.com/Acme/App/pull/42"}),
		parkedFact("todo_b", &ParkEvidence{Kind: parkExternalEvent, URL: "https://github.com/acme/app/pull/42/?w=1"}),
	}
	views := Views(list, testNow)
	got := SharedBlockers(list, views)
	want := []assistantwire.TodoSharedBlocker{{
		Key:     "pull_request:https://github.com/acme/app/pull/42",
		Kind:    assistantwire.TodoSharedBlockerKindPullRequest,
		Label:   "acme/app#42",
		URL:     "https://github.com/acme/app/pull/42",
		TodoIds: []wireids.TodoID{"todo_a", "todo_b"},
		Count:   2,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SharedBlockers mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestSharedBlockersNormalizationFilteringAndDeterministicOrder(t *testing.T) {
	doneAt := hours(-1)
	cancelledAt := hours(-1)
	somedayUntil := testNow.Add(48 * time.Hour)

	// 3 open tasks share PR #100 (trailing slash, query, fragment, casing, PRURL vs Parked.Evidence.URL).
	pr1 := parkedFact("todo_pr_3", &ParkEvidence{
		Kind:   "merge_review",
		Target: "Upstream PR 100",
		URL:    "https://GitHub.com/NWVerse/Persona/pull/100/?w=1#discussion_r1",
	})
	pr2 := prWaitingFact("todo_pr_1", "https://github.com/nwverse/persona/pull/100/")
	pr3 := prWaitingFact("todo_pr_2", "https://github.com/nwverse/persona/pull/100#top")

	// Closed (Done), Cancelled, and Someday tasks on PR #100 must be excluded.
	prDone := prWaitingFact("todo_pr_done", "https://github.com/nwverse/persona/pull/100")
	prDone.DoneAt = &doneAt
	prCancelled := parkedFact("todo_pr_cancelled", &ParkEvidence{
		Kind: parkExternalEvent,
		URL:  "https://github.com/nwverse/persona/pull/100",
	})
	prCancelled.DoneAt = &cancelledAt
	prCancelled.CancelledAt = &cancelledAt
	prSomeday := Facts{
		ID:           "todo_pr_someday",
		Title:        "Deferred PR task",
		CreatedAt:    hours(-6),
		UpdatedAt:    hours(-6),
		PRURL:        "https://github.com/nwverse/persona/pull/100",
		SomedayUntil: &somedayUntil,
	}

	// 2 open tasks share GitHub Issue #77 (trailing slash + query + casing).
	issue1 := parkedFact("todo_iss_b", &ParkEvidence{
		Kind: parkExternalEvent,
		URL:  "https://GITHUB.COM/Org/Service/issues/77/?from=alert#event-9",
	})
	issue2 := parkedFact("todo_iss_a", &ParkEvidence{
		Kind: parkExternalEvent,
		URL:  "https://github.com/org/service/issues/77",
	})

	// 2 open tasks share a pure external target (whitespace + casing normalization).
	target1 := parkedFact("todo_tgt_2", &ParkEvidence{
		Kind:   "person_reply",
		Target: "  Alice   Rivera  ",
	})
	target2 := parkedFact("todo_tgt_1", &ParkEvidence{
		Kind:   "person_reply",
		Target: "alice rivera",
	})

	// Singletons must not be aggregated (including 1 open + 1 closed on the same PR).
	singletonPR := parkedFact("todo_single_pr", &ParkEvidence{
		Kind: parkExternalEvent,
		URL:  "https://github.com/org/service/pull/999",
	})
	singletonPRClosed := parkedFact("todo_single_pr_done", &ParkEvidence{
		Kind: parkExternalEvent,
		URL:  "https://github.com/org/service/pull/999",
	})
	singletonPRClosed.DoneAt = &doneAt
	singletonTarget := parkedFact("todo_single_tgt", &ParkEvidence{
		Kind:   "person_reply",
		Target: "Bob Only",
	})

	list := []Facts{
		pr1, pr2, pr3, prDone, prCancelled, prSomeday,
		issue1, issue2,
		target1, target2,
		singletonPR, singletonPRClosed, singletonTarget,
	}
	views := Views(list, testNow)
	got := SharedBlockers(list, views)

	// Expected order: Count desc (3 -> 2 -> 2), then Key asc ("issue:..." < "target:...").
	want := []assistantwire.TodoSharedBlocker{
		{
			Key:     "pull_request:https://github.com/nwverse/persona/pull/100",
			Kind:    assistantwire.TodoSharedBlockerKindPullRequest,
			Label:   "nwverse/persona#100",
			URL:     "https://github.com/nwverse/persona/pull/100",
			TodoIds: []wireids.TodoID{"todo_pr_1", "todo_pr_2", "todo_pr_3"},
			Count:   3,
		},
		{
			Key:     "issue:https://github.com/org/service/issues/77",
			Kind:    assistantwire.TodoSharedBlockerKindIssue,
			Label:   "org/service#77",
			URL:     "https://github.com/org/service/issues/77",
			TodoIds: []wireids.TodoID{"todo_iss_a", "todo_iss_b"},
			Count:   2,
		},
		{
			Key:     "target:alice rivera",
			Kind:    assistantwire.TodoSharedBlockerKindExternalTarget,
			Label:   "Alice Rivera",
			TodoIds: []wireids.TodoID{"todo_tgt_1", "todo_tgt_2"},
			Count:   2,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SharedBlockers mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}

	// Reversing input order must yield byte-identical output.
	rev := slices.Clone(list)
	slices.Reverse(rev)
	revViews := Views(rev, testNow)
	gotRev := SharedBlockers(rev, revViews)
	if !reflect.DeepEqual(gotRev, want) {
		t.Fatalf("SharedBlockers not deterministic on reversed input:\ngot:  %+v\nwant: %+v", gotRev, want)
	}
}
