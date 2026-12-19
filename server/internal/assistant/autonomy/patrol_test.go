package autonomy_test

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestFormatSupervisorBacklogHintCapacityModes(t *testing.T) {
	ready := []autonomy.BacklogItem{autonomy.NewBacklogItem("todo-ready", "Ready item", "")}
	for _, capLimit := range []int{0, -1} {
		got := autonomy.FormatSupervisorBacklogHint(ready, 5, 2, capLimit, "")
		if want := "active agents 2 (unlimited)):"; !strings.Contains(got, want) {
			t.Fatalf("cap %d must render an unlimited prompt, got %q", capLimit, got)
		}
		if strings.Contains(got, "active agents 2/") || strings.Contains(got, "/0") {
			t.Fatalf("cap %d must not render a zero denominator, got %q", capLimit, got)
		}
	}
	got := autonomy.FormatSupervisorBacklogHint(ready, 5, 1, 2, "")
	if want := "active agents 1/2):"; !strings.Contains(got, want) {
		t.Fatalf("positive cap must keep active/limit format, got %q", got)
	}
	if strings.Contains(got, "unlimited") {
		t.Fatalf("positive cap must not be labeled unlimited, got %q", got)
	}
}

func TestFormatPatrolStarvingLineAndBounds(t *testing.T) {
	now := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	first := now.Add(-2 * time.Hour)
	oldest := map[string]time.Time{}
	var dirs []assistantwire.SelfCheckAutopullDirection
	for i := range 5 {
		id := fmt.Sprintf("lead%d", i+1)
		oldest[id] = now.Add(-2 * time.Hour)
		dirs = append(dirs, assistantwire.SelfCheckAutopullDirection{
			DirectionID: wireids.ConversationID(id),
			Name:        "Direction " + id,
			Active:      0,
			Cap:         2,
			ReadyCount:  1,
			LastOutcome: assistantwire.SelfCheckAutopullLeaderBusy,
		})
	}
	status := &assistantwire.SelfCheckAutopullStatus{Enabled: true, Active: true, Directions: dirs}

	if got := autonomy.FormatPatrolStarvingLine(nil, oldest, first, now); got != "Starving directions: unknown" {
		t.Fatalf("nil status = %q", got)
	}
	if got := autonomy.FormatPatrolStarvingLine(&assistantwire.SelfCheckAutopullStatus{Unknown: true}, oldest, first, now); got != "Starving directions: unknown" {
		t.Fatalf("unknown status = %q", got)
	}
	if got := autonomy.FormatPatrolStarvingLine(status, oldest, time.Time{}, now); got != "Starving directions: 0" {
		t.Fatalf("before first sweep = %q", got)
	}
	if got := autonomy.FormatPatrolStarvingLine(status, oldest, first, first.Add(50*time.Minute)); got != "Starving directions: 0" {
		t.Fatalf("50m after first sweep = %q", got)
	}
	got := autonomy.FormatPatrolStarvingLine(status, oldest, first, now)
	if !strings.HasPrefix(got, "Starving directions (5): ") || !strings.HasSuffix(got, " (+2 more)") {
		t.Fatalf("two hours after first sweep = %q", got)
	}
	if n := utf8.RuneCountInString(got); n > autonomy.PatrolLineRunes {
		t.Fatalf("starving line exceeded %d runes: %d (%q)", autonomy.PatrolLineRunes, n, got)
	}

	// Recent wake or fresh ready todo excludes a direction.
	dirs[1].LastWakeAt = now.Add(-30 * time.Minute)
	oldest["lead3"] = now.Add(-20 * time.Minute)
	got = autonomy.FormatPatrolStarvingLine(status, oldest, first, now)
	if !strings.HasPrefix(got, "Starving directions (3): ") || strings.Contains(got, "lead2") || strings.Contains(got, "lead3") {
		t.Fatalf("after wake and fresh todo = %q", got)
	}
}

func TestFormatPatrolStarvingLineHidesDirectionsWhenInactive(t *testing.T) {
	now := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	first := now.Add(-2 * time.Hour)
	staleWake := now.Add(-90 * time.Minute)
	oldest := map[string]time.Time{
		"lead1": now.Add(-2 * time.Hour),
		"lead2": now.Add(-2 * time.Hour),
	}
	makeDirs := func(outcome assistantwire.SelfCheckAutopullOutcome) []assistantwire.SelfCheckAutopullDirection {
		return []assistantwire.SelfCheckAutopullDirection{
			{
				DirectionID: wireids.ConversationID("lead1"),
				Name:        "Direction lead1",
				Active:      0,
				Cap:         2,
				ReadyCount:  1,
				LastWakeAt:  staleWake,
				LastOutcome: outcome,
			},
			{
				DirectionID: wireids.ConversationID("lead2"),
				Name:        "Direction lead2",
				Active:      0,
				Cap:         2,
				ReadyCount:  1,
				LastOutcome: outcome,
			},
		}
	}

	for _, tc := range []struct {
		name    string
		enabled bool
		active  bool
		outcome assistantwire.SelfCheckAutopullOutcome
	}{
		{name: "switched_off", enabled: false, active: false, outcome: assistantwire.SelfCheckAutopullDisabled},
		{name: "standby_or_supervision_disallows", enabled: true, active: false, outcome: assistantwire.SelfCheckAutopullDisabled},
		{name: "disabled_flag_only", enabled: false, active: true, outcome: assistantwire.SelfCheckAutopullLeaderBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status := &assistantwire.SelfCheckAutopullStatus{
				Enabled:    tc.enabled,
				Active:     tc.active,
				Directions: makeDirs(tc.outcome),
			}
			if got := autonomy.FormatPatrolStarvingLine(status, oldest, first, now); got != "Starving directions: 0" {
				t.Fatalf("FormatPatrolStarvingLine(%s) = %q, want Starving directions: 0", tc.name, got)
			}
			lines := autonomy.BuildPatrolLines(nil, status, oldest, first, now)
			if lines[1] != "Starving directions: 0" {
				t.Fatalf("BuildPatrolLines(%s)[1] = %q, want Starving directions: 0", tc.name, lines[1])
			}
		})
	}

	unknown := &assistantwire.SelfCheckAutopullStatus{
		Enabled:    false,
		Active:     false,
		Unknown:    true,
		Directions: makeDirs(assistantwire.SelfCheckAutopullDisabled),
	}
	if got := autonomy.FormatPatrolStarvingLine(unknown, oldest, first, now); got != "Starving directions: unknown" {
		t.Fatalf("unknown inactive status = %q, want Starving directions: unknown", got)
	}

	active := &assistantwire.SelfCheckAutopullStatus{
		Enabled:    true,
		Active:     true,
		Directions: makeDirs(assistantwire.SelfCheckAutopullLeaderBusy),
	}
	if got := autonomy.FormatPatrolStarvingLine(active, oldest, first, now); !strings.HasPrefix(got, "Starving directions (2): ") {
		t.Fatalf("enabled and active status = %q, want both starving directions listed", got)
	}
}

func TestFormatUnattendedReportSplitsAndBounds(t *testing.T) {
	if got := autonomy.FormatUnattendedReport(nil, nil); got != "" {
		t.Fatalf("empty report = %q", got)
	}
	var many []autonomy.UnattendedItem
	for i := range autonomy.UnattendedListed {
		many = append(many, autonomy.NewUnattendedItem(fmt.Sprintf("o%d", i), "task", "conv2"))
	}
	queued := []autonomy.UnattendedItem{
		autonomy.NewUnattendedItem("q1", "queued 1", "lead1"),
		autonomy.NewUnattendedItem("q2", "queued 2", "lead1"),
		autonomy.NewUnattendedItem("q3", "queued 3", "lead1"),
	}
	got := autonomy.FormatUnattendedReport(many, queued)
	if !strings.Contains(got, "Handed-out tasks nothing works on: 13.") ||
		!strings.Contains(got, "\n- o9 ") ||
		!strings.HasSuffix(got, "Queued in a direction or with a supervisor (3):\n- and 3 more") {
		t.Fatalf("unexpected report:\n%s", got)
	}
}
