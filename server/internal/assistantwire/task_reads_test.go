package assistantwire

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReadTaskPageFiltersCorePhases(t *testing.T) {
	for _, tc := range []struct {
		filter TaskListFilter
		phases []CoreTaskPhase
	}{
		{TaskListFilterAll, CoreTaskPhases},
		{TaskListFilterActive, []CoreTaskPhase{
			CoreTaskPhaseIdle, CoreTaskPhaseWorking, CoreTaskPhaseWaiting, CoreTaskPhaseNeedsYou, CoreTaskPhasePendingReview,
		}},
		{TaskListFilterNeedsYou, []CoreTaskPhase{CoreTaskPhaseNeedsYou, CoreTaskPhasePendingReview}},
		{TaskListFilterClosed, []CoreTaskPhase{CoreTaskPhaseDone, CoreTaskPhaseCancelled}},
	} {
		page, err := ReadTaskPage(url.Values{"filter": {string(tc.filter)}})
		if err != nil {
			t.Fatalf("parse filter %q: %v", tc.filter, err)
		}
		for _, phase := range CoreTaskPhases {
			if want := slices.Contains(tc.phases, phase); page.Matches(phase) != want {
				t.Errorf("filter %q matching %q: want %t", tc.filter, phase, want)
			}
		}
	}
}

func TestTaskPageErrorCodes(t *testing.T) {
	for _, tc := range []struct {
		query url.Values
		code  string
	}{
		{url.Values{"filter": {"working"}}, "invalid_task_filter"},
		{url.Values{"filter": {" active "}}, "invalid_task_filter"},
		{url.Values{"cursor": {"invalid!"}}, "invalid_task_cursor"},
		{url.Values{"limit": {"201"}}, "invalid_task_limit"},
		{url.Values{"q": {strings.Repeat("任", 201)}}, "invalid_task_search"},
	} {
		if _, err := ReadTaskPage(tc.query); err == nil || TaskPageErrorCode(err) != tc.code {
			t.Errorf("parse %v: %v, want %s", tc.query, err, tc.code)
		}
	}
}

// The list's search (#24893): the words in the title or notes within the filter, case and edge spaces ignored, and a
// cursor that goes on only with the words it was made for.
func TestTaskPageSearch(t *testing.T) {
	page, err := ReadTaskPage(url.Values{"filter": {"active"}, "q": {"  ReLease "}})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		phase        CoreTaskPhase
		title, notes string
		want         bool
	}{
		{CoreTaskPhaseIdle, "Plan the release", "", true},
		{CoreTaskPhaseWorking, "Tidy up", "Before the RELEASE day", true},
		{CoreTaskPhaseIdle, "Tidy up", "", false},
		{CoreTaskPhaseDone, "Plan the release", "", false},
	} {
		if got := page.Shows(tc.phase, tc.title, tc.notes); got != tc.want {
			t.Errorf("Shows(%s, %q, %q) = %t", tc.phase, tc.title, tc.notes, got)
		}
	}
	if all, _ := ReadTaskPage(url.Values{"q": {"   "}}); !all.Shows(CoreTaskPhaseDone, "Anything", "") {
		t.Error("blank words searched")
	}
	if long, err := ReadTaskPage(url.Values{"q": {strings.Repeat("任", 200)}}); err != nil || long.words == "" {
		t.Errorf("200 characters refused: %v", err)
	}

	now := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	rows := []TaskSummary{{ID: "a", Manager: "m", UpdatedAt: now}, {ID: "b", Manager: "m", UpdatedAt: now.Add(-time.Hour)}}
	cursor := func(q string) string {
		p, err := ReadTaskPage(url.Values{"q": {q}, "limit": {"1"}})
		if err != nil {
			t.Fatal(err)
		}
		_, next := p.Slice(slices.Clone(rows), false)
		if next == "" {
			t.Fatalf("q %q: no cursor", q)
		}
		return string(next)
	}
	searched, plain := cursor("release"), cursor("")
	for _, tc := range []struct {
		q, cursor string
		ok        bool
	}{
		{" RELEASE", searched, true},
		{"", plain, true},
		{"other", searched, false},
		{"", searched, false},
		{"release", plain, false},
	} {
		_, err := ReadTaskPage(url.Values{"q": {tc.q}, "cursor": {tc.cursor}})
		if tc.ok != (err == nil) || err != nil && TaskPageErrorCode(err) != "invalid_task_cursor" {
			t.Errorf("q %q with that cursor: %v, want accepted %t", tc.q, err, tc.ok)
		}
	}
}
