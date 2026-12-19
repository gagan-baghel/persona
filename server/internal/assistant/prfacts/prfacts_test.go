package prfacts_test

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/prfacts"
)

func TestMergeIsDatedOnceAndNeverGuessedLater(t *testing.T) {
	day1 := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	day3 := day1.Add(48 * time.Hour)
	for _, tc := range []struct {
		name         string
		state        string
		mergedAt     *time.Time
		terminalAt   time.Time
		checkedAt    time.Time
		prevState    string
		prevMergedAt *time.Time
		want         *time.Time
	}{
		{"forge time", "merged", &day1, time.Time{}, day3, "open", nil, &day1},
		{"host terminal time", "merged", nil, day1, day3, "", nil, &day1},
		{"first seen merged", "merged", nil, time.Time{}, day3, "open", nil, &day3},
		{"first facts at all", "merged", nil, time.Time{}, day3, "", nil, &day3},
		{"kept time is carried", "merged", nil, time.Time{}, day3, "merged", &day1, &day1},
		{"old record stays undated", "merged", nil, time.Time{}, day3, "merged", nil, nil},
		{"not merged", "closed", &day1, time.Time{}, day3, "", nil, nil},
	} {
		got := prfacts.DatedMerge(tc.state, tc.mergedAt, tc.terminalAt, tc.checkedAt, tc.prevState, tc.prevMergedAt)
		if (got == nil) != (tc.want == nil) || got != nil && !got.Equal(*tc.want) {
			t.Errorf("%s: merged_at = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestStillFollowedWindow(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-23 * time.Hour)
	expired := now.Add(-prfacts.FinalLookWindow)
	if !prfacts.StillFollowed(nil, false, now) {
		t.Fatal("open task should be followed")
	}
	if !prfacts.StillFollowed(&recent, false, now) {
		t.Fatal("recently closed task should be followed")
	}
	if prfacts.StillFollowed(&recent, true, now) {
		t.Fatal("cancelled task must not be followed")
	}
	if prfacts.StillFollowed(&expired, false, now) {
		t.Fatal("task closed 24h ago must not be followed")
	}
}

func TestCountMergedSinceDeduplicatesAndSkipsUndated(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	inWindow := now.Add(-10 * time.Minute)
	beforeWindow := now.Add(-2 * time.Hour)
	normalize := func(u string) string { return strings.TrimSuffix(u, "/files") }
	records := []prfacts.MergedRecord{
		prfacts.NewMergedRecord("https://github.com/example/app/pull/22", "merged", &inWindow),
		prfacts.NewMergedRecord("https://github.com/example/app/pull/22/files", "merged", &inWindow),
		prfacts.NewMergedRecord("https://github.com/example/app/pull/21", "merged", &beforeWindow),
		prfacts.NewMergedRecord("https://github.com/example/app/pull/20", "merged", nil),
		prfacts.NewMergedRecord("https://github.com/example/app/pull/23", "open", &inWindow),
	}
	if got := prfacts.CountMergedSince(records, now.Add(-time.Hour), now, normalize); got != 1 {
		t.Fatalf("CountMergedSince = %d, want 1", got)
	}
}
