package reworkescalation

import (
	"reflect"
	"testing"
)

func TestNormalizeLadder(t *testing.T) {
	if got, ok := NormalizeLadder(nil); !ok || !reflect.DeepEqual(got, DefaultLadder) {
		t.Fatalf("empty ladder = %v ok=%v, want default %v", got, ok, DefaultLadder)
	}
	if _, ok := NormalizeLadder([]string{"retry", "bogus"}); ok {
		t.Fatal("unknown action must be rejected")
	}
	if _, ok := NormalizeLadder(make([]string, MaxLadderCells+1)); ok {
		t.Fatal("over-long ladder must be rejected")
	}
	got, ok := NormalizeLadder([]string{" retry ", "next"})
	if !ok || !reflect.DeepEqual(got, []string{"retry", "next"}) {
		t.Fatalf("trim/normalize = %v ok=%v", got, ok)
	}
}

func TestCountsTowardLadder(t *testing.T) {
	excluded := DefaultExcludedKinds
	cases := map[string]bool{
		"":                   true, // legacy/auto review counts
		"repeated_error":     true,
		"low_roi_edge":       true,
		"external_input":     false,
		"substantive_new":    false,
		"user_changed_needs": true, // unknown kinds are not silently excluded
	}
	for kind, want := range cases {
		if got := CountsTowardLadder(kind, excluded); got != want {
			t.Errorf("CountsTowardLadder(%q) = %v, want %v", kind, got, want)
		}
	}
}

func TestDecideDefaultLadder(t *testing.T) {
	// Round 1 retry, round 2 next, round 3+ stay (final cell persists).
	cases := []struct {
		round  int
		action string
	}{
		{1, ActionRetry}, {2, ActionNext}, {3, ActionStay}, {9, ActionStay},
	}
	for _, c := range cases {
		action, effort, skipped := Decide(c.round, nil, nil, "")
		if action != c.action || effort != "" || skipped {
			t.Errorf("round %d = %q effort=%q skipped=%v, want %q", c.round, action, effort, skipped, c.action)
		}
	}
}

func TestDecideEffortUp(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	// Current medium -> high.
	if a, e, s := Decide(1, []string{ActionEffortUp}, levels, "medium"); a != ActionEffortUp || e != "high" || s {
		t.Fatalf("medium->high got %q %q %v", a, e, s)
	}
	// Already max: no stronger level; the single effort+ cell has no later cell -> stay skipped.
	if a, _, s := Decide(1, []string{ActionEffortUp}, levels, "max"); a != ActionStay || !s {
		t.Fatalf("max effort got %q skipped=%v, want stay/true", a, s)
	}
	// Unknown current falls to the weakest advertised level.
	if a, e, _ := Decide(1, []string{ActionEffortUp}, levels, ""); a != ActionEffortUp || e != "low" {
		t.Fatalf("empty current got %q %q", a, e)
	}
}

func TestDecideEffortUpSkipsModelsWithoutLevels(t *testing.T) {
	// seed has no effort levels: effort+ at round 1 is skipped, advance to the next cell (next).
	ladder := []string{ActionEffortUp, ActionNext}
	a, _, skipped := Decide(1, ladder, nil, "max")
	if a != ActionNext || !skipped {
		t.Fatalf("effort-less model got %q skipped=%v, want next/true", a, skipped)
	}
	// A ladder of only effort+ on an effort-less model lands on stay.
	if a, _, skipped := Decide(1, []string{ActionEffortUp}, []string{}, ""); a != ActionStay || !skipped {
		t.Fatalf("effort-only ladder got %q skipped=%v, want stay/true", a, skipped)
	}
}

func TestNextEffortOrderAcrossVocabularies(t *testing.T) {
	// Codex vocab uses minimal..ultra; projection onto the canonical order still moves up.
	got, ok := NextEffort("low", []string{"minimal", "low", "medium", "high", "xhigh", "max", "ultra"})
	if !ok || got != "medium" {
		t.Fatalf("codex low->%q ok=%v", got, ok)
	}
}

func TestCountFailuresResetsAtAcceptance(t *testing.T) {
	verdicts := []string{"rework", "rework", "accepted", "rework"}
	kinds := []string{"repeated_error", "low_roi_edge", "", "external_input"}
	if n := CountFailures(verdicts, kinds, DefaultExcludedKinds); n != 0 {
		t.Fatalf("post-acceptance window should count only the trailing excluded rework = 0, got %d", n)
	}
	verdicts2 := []string{"rework", "rework"}
	kinds2 := []string{"repeated_error", "external_input"}
	if n := CountFailures(verdicts2, kinds2, DefaultExcludedKinds); n != 1 {
		t.Fatalf("one non-excluded failure expected, got %d", n)
	}
}
