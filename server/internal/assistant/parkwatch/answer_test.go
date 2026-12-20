package parkwatch

import (
	"strings"
	"testing"
)

func TestReparkLimit(t *testing.T) {
	if got := ReparkLimit(false); got != MaxReparks || MaxReparks != 3 {
		t.Fatalf("ordinary limit = %d", got)
	}
	if got := ReparkLimit(true); got != MaxReparksModelLed || MaxReparksModelLed != 10 {
		t.Fatalf("model-led limit = %d", got)
	}
}

func TestEntryBudget(t *testing.T) {
	if count, left := EntryBudget(1, 0, false, 3); count != 1 || left != 3 {
		t.Fatalf("initial park budget = %d/%d", count, left)
	}
	if count, left := EntryBudget(4, 0, false, 10); count != 4 || left != 7 {
		t.Fatalf("model-led count 4 = %d/%d", count, left)
	}
	if count, left := EntryBudget(1, 2, false, 3); count != 2 || left != 0 {
		t.Fatalf("second reading budget = %d/%d", count, left)
	}
	if count, left := EntryBudget(1, 2, true, 3); count != 2 || left != 1 {
		t.Fatalf("reminder-only budget = %d/%d", count, left)
	}
}

func TestSuggestWatchAdvice(t *testing.T) {
	cases := []struct {
		name                                 string
		waitingOn                            string
		scheduled, nilEv, watch, interaction bool
		want                                 bool
	}{
		{"external empty evidence", "external_event", false, true, false, false, true},
		{"external unwatched", "external_event", false, false, false, false, true},
		{"external watch present", "external_event", false, false, true, false, false},
		{"external interaction present", "external_event", false, false, false, true, false},
		{"scheduled recheck", "external_event", true, true, false, false, false},
		{"date park", "date", false, true, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SuggestWatchAdvice(tc.waitingOn, tc.scheduled, tc.nilEv, tc.watch, tc.interaction); got != tc.want {
				t.Fatalf("SuggestWatchAdvice = %v want %v", got, tc.want)
			}
		})
	}
}

func TestParkedAnswerContainsGuardedGuidance(t *testing.T) {
	base := func() string {
		return ParkedAnswer("todo_1", "12-18 12:30", "external_event", 1, 3, false, false,
			false, true, false, false, "", 0, false, "")
	}
	got := base()
	for _, want := range []string{"todo_1", "12-18 12:30", "parked 1 time(s)", "add evidence.watch", "It can be parked again 3 more time(s)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("answer missing %q:\n%s", want, got)
		}
	}
	watch := ParkedAnswer("todo_1", "t", "external_event", 1, 3, false, true,
		false, false, true, false, "", 0, false, "")
	if strings.Contains(watch, "add evidence.watch") || !strings.Contains(watch, "Agent replies do not satisfy the watched condition") {
		t.Fatalf("watch park guidance wrong:\n%s", watch)
	}
	exhausted := ParkedAnswer("todo_1", "t", "date", 4, 3, false, false, false, false, false, false, "", 0, false, "")
	if !strings.Contains(exhausted, "cannot be parked again") {
		t.Fatalf("exhausted budget should refuse: %s", exhausted)
	}
	reading := ParkedAnswer("todo_1", "t", "external_event", 1, 3, false, false, false, false, false, false, "", 2, false, "; No progress: 2")
	if !strings.Contains(reading, "Unchanged wait readings are counted across Agent turns (2 reading(s))") {
		t.Fatalf("reading guidance missing: %s", reading)
	}
}

func TestHealthText(t *testing.T) {
	if got := HealthText("covered_by", "t", "r", true); !strings.Contains(got, "由另一个在跑的任务承接") {
		t.Fatalf("covered health = %q", got)
	}
	if got := HealthText("external_event", "01-02 15:04", "等待 CI", false); !strings.Contains(got, "已搁置到 01-02 15:04") || !strings.Contains(got, "等外部的事") {
		t.Fatalf("external health = %q", got)
	}
}
