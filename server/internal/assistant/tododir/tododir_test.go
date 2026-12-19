package tododir

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMatchesSupervisorDirection(t *testing.T) {
	leaders := []string{"lead1", "lead2", "dir_outside"}
	cases := []struct {
		name                           string
		sup, dir, origin, self, closed string
		want                           bool
	}{
		{"supervisor_wins_matching", "lead2", "lead1", "main1", "lead2", "lead2", true},
		{"supervisor_wins_non_matching", "lead2", "lead1", "main1", "lead1", "lead1", false},
		{"current_label_belongs_to_lead", "", "lead1", "lead2", "lead1", "lead1", true},
		{"current_label_excludes_opener", "", "lead1", "lead2", "lead2", "lead2", false},
		{"outside_direction_label_is_nobodys_backlog", "", "dir_outside", "lead1", "lead1", "lead1", false},
		{"ended_direction_falls_back_to_opener", "", "ended1", "lead1", "lead1", "lead1", true},
		{"ended_direction_closedDir_match", "", "ended1", "main1", "lead1", "ended1", true},
		{"unlabelled_falls_back_to_opener", "", "", "lead1", "lead1", "lead1", true},
		{"unlabelled_other_opener", "", "", "main1", "lead1", "lead1", false},
	}
	for _, tc := range cases {
		if got := MatchesSupervisorDirection(tc.sup, tc.dir, tc.origin, tc.self, tc.closed, leaders); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCheckDirectionLabelAndPhrases(t *testing.T) {
	leaders := []string{"lead1", "lead2"}
	isLeader := func(id string) bool { return slices.Contains(leaders, id) }
	isMain := func(id string) bool { return id == "conv1" }
	describe := func(id string) string {
		return ConversationPhrase(id, isMain(id), isLeader(id), strings.HasPrefix(id, "tl:"))
	}

	if err := CheckDirectionLabel("", isLeader); err != nil {
		t.Fatalf("empty label refused: %v", err)
	}
	if err := CheckDirectionLabel("lead1", isLeader); err != nil {
		t.Fatalf("current leader refused: %v", err)
	}
	if err := CheckDirectionLabel("ghost", isLeader); err == nil || !strings.Contains(err.Error(), `direction_id "ghost" is not a current direction`) {
		t.Fatalf("unknown label error = %v", err)
	}
	if got := HolderPhrase("conv1", "lead1", "lead2", isLeader, describe); got != "The main conversation (conv1)" {
		t.Fatalf("holder with supervisor = %q", got)
	}
	if got := HolderPhrase("", "lead1", "conv1", isLeader, describe); got != "The direction lead lead1" {
		t.Fatalf("holder with current label = %q", got)
	}
	if got := HolderPhrase("", "ended1", "lead2", isLeader, describe); got != "The direction lead lead2" {
		t.Fatalf("holder with ended label = %q", got)
	}
	if got := HolderPhrase("", "", "", isLeader, describe); got != "The owner" {
		t.Fatalf("holder owner = %q", got)
	}
	if err := TaskTodoRefusal("todo_1", "The direction lead lead1"); !strings.Contains(err.Error(), "transfer_supervision") || strings.Contains(err.Error(), "leave todo_id out") {
		t.Fatalf("task refusal = %v", err)
	}
	if !CompleteCrossSession("lead1", "conv1", "conv1") || CompleteCrossSession("lead1", "conv1", "lead1") {
		t.Fatal("CompleteCrossSession supervisor mismatch")
	}
	if !CompleteCrossSession("", "conv1", "lead1") || CompleteCrossSession("", "", "lead1") {
		t.Fatal("CompleteCrossSession origin mismatch")
	}
}

func TestPlanSupervisionMoveAndOwnershipNotes(t *testing.T) {
	leaders := []string{"lead1", "lead2", "dir_outside"}
	isMain := func(id string) bool { return id == "conv1" }
	isLeader := func(id string) bool { return slices.Contains(leaders, id) }
	isOutside := func(id string) bool { return id == "dir_outside" }
	describe := func(id string) string { return ConversationPhrase(id, isMain(id), isLeader(id), false) }
	checkTarget := func(id string) error {
		if isOutside(id) {
			return errors.New("outside direction has no conversation")
		}
		return nil
	}
	strPtr := func(s string) *string { return &s }

	supervised := NewTodoRef("t1", "Ship fix", "conv1", "lead1", "", "conv1", true, false)
	if plan, err := PlanSupervisionMove("conv1", "conv1", supervised, nil, isMain, isLeader, describe, checkTarget); err != nil || plan.Target() != "lead1" || plan.RequireSupervisor() != "" {
		t.Fatalf("main move to current label: %+v %v", plan, err)
	}
	if plan, err := PlanSupervisionMove("conv1", "conv1", supervised, strPtr(""), isMain, isLeader, describe, checkTarget); err != nil || plan.Target() != "" {
		t.Fatalf("main already supervising hand-back should be no-op: %+v %v", plan, err)
	}
	ledByLead1 := NewTodoRef("t2", "Lead fix", "lead1", "lead1", "", "lead1", true, false)
	if plan, err := PlanSupervisionMove("lead1", "conv1", ledByLead1, strPtr("lead2"), isMain, isLeader, describe, checkTarget); err != nil || plan.Target() != "lead2" || plan.RequireSupervisor() != "lead1" {
		t.Fatalf("lead move own task: %+v %v", plan, err)
	}
	if _, err := PlanSupervisionMove("lead1", "conv1", supervised, strPtr("lead1"), isMain, isLeader, describe, checkTarget); err == nil || !strings.Contains(err.Error(), "only the main conversation or the owner can move it") {
		t.Fatalf("lead stealing main task: %v", err)
	}
	if _, err := PlanSupervisionMove("lead2", "conv1", ledByLead1, strPtr("lead2"), isMain, isLeader, describe, checkTarget); err == nil || !strings.Contains(err.Error(), "only that supervisor, the main conversation, or the owner can move it") {
		t.Fatalf("lead stealing other lead task: %v", err)
	}
	if _, err := PlanSupervisionMove("side1", "conv1", supervised, strPtr("lead1"), isMain, isLeader, describe, checkTarget); err == nil || !strings.Contains(err.Error(), "only the main conversation or a supervisor transfers supervision") {
		t.Fatalf("side conversation transfer: %v", err)
	}
	ownerTodo := NewTodoRef("t3", "Personal", "", "lead1", "", "", true, false)
	if _, err := PlanSupervisionMove("conv1", "conv1", ownerTodo, strPtr("lead1"), isMain, isLeader, describe, checkTarget); err == nil || !strings.Contains(err.Error(), "is the owner's own: it stays theirs") {
		t.Fatalf("owner todo transfer: %v", err)
	}
	legacyEmptyOrigin := NewTodoRef("t3_legacy", "Legacy task", "", "lead1", "lead1", "lead1", true, false)
	if plan, err := PlanSupervisionMove("lead1", "conv1", legacyEmptyOrigin, nil, isMain, isLeader, describe, checkTarget); err != nil || plan.Target() != "lead1" || plan.RequireSupervisor() != "lead1" {
		t.Fatalf("legacy empty-origin self-repair: %+v %v", plan, err)
	}
	if plan, err := PlanSupervisionMove("lead1", "conv1", legacyEmptyOrigin, strPtr("lead2"), isMain, isLeader, describe, checkTarget); err != nil || plan.Target() != "lead2" || plan.RequireSupervisor() != "lead1" {
		t.Fatalf("legacy empty-origin lead transfer: %+v %v", plan, err)
	}
	if plan, err := PlanSupervisionMove("conv1", "conv1", legacyEmptyOrigin, strPtr("lead2"), isMain, isLeader, describe, checkTarget); err != nil || plan.Target() != "lead2" || plan.RequireSupervisor() != "" {
		t.Fatalf("legacy empty-origin main transfer: %+v %v", plan, err)
	}
	if _, err := PlanSupervisionMove("lead2", "conv1", legacyEmptyOrigin, strPtr("lead2"), isMain, isLeader, describe, checkTarget); err == nil || !strings.Contains(err.Error(), "only that supervisor, the main conversation, or the owner can move it") {
		t.Fatalf("unrelated lead stealing legacy empty-origin task: %v", err)
	}
	if _, err := PlanSupervisionMove("conv1", "conv1", supervised, strPtr("dir_outside"), isMain, isLeader, describe, checkTarget); err == nil || !strings.Contains(err.Error(), "outside direction") {
		t.Fatalf("outside direction target: %v", err)
	}
	noLabel := NewTodoRef("t4", "Unlabelled", "conv1", "", "", "conv1", true, false)
	if _, err := PlanSupervisionMove("conv1", "conv1", noLabel, nil, isMain, isLeader, describe, checkTarget); err == nil || !strings.Contains(err.Error(), "is filed under no direction") {
		t.Fatalf("no label transfer: %v", err)
	}
	unsupervised := NewTodoRef("t5", "Backlog", "lead2", "lead1", "", "", false, false)
	if plan, err := PlanSupervisionMove("conv1", "conv1", unsupervised, strPtr("lead1"), isMain, isLeader, describe, checkTarget); err != nil || plan.Target() != "" {
		t.Fatalf("unsupervised transfer should be no-op: %+v %v", plan, err)
	}

	notes := OwnershipNotes(NewTodoRef("t1", "Ship", "conv1", "lead1", "conv1", "conv1", true, false), false, false, isLeader, isOutside, describe)
	if len(notes) != 2 || !strings.Contains(notes[0], "transfer_supervision=true") || !strings.Contains(notes[1], `conversation_id=""`) {
		t.Fatalf("label-only + room notes = %v", notes)
	}
	outNotes := OwnershipNotes(NewTodoRef("t1", "Ship", "conv1", "dir_outside", "", "conv1", true, false), false, false, isLeader, isOutside, describe)
	if len(outNotes) != 1 || !strings.Contains(outNotes[0], "outside direction") {
		t.Fatalf("outside direction notes = %v", outNotes)
	}
	noLedgerNotes := OwnershipNotes(unsupervised, true, false, isLeader, isOutside, describe)
	if len(noLedgerNotes) != 1 || !strings.Contains(noLedgerNotes[0], "has no supervision ledger, so there was none to transfer") {
		t.Fatalf("no-ledger notes = %v", noLedgerNotes)
	}
	clearedNotes := OwnershipNotes(NewTodoRef("t5", "Backlog", "lead2", "", "", "", false, false), false, false, isLeader, isOutside, describe)
	if len(clearedNotes) != 1 || !strings.Contains(clearedNotes[0], "the direction lead lead2 by the conversation that opened it") {
		t.Fatalf("cleared label notes = %v", clearedNotes)
	}
}

func TestToolArgHelpers(t *testing.T) {
	if got, err := ResolveToolConversationID(" self ", "conv1"); err != nil || got != "conv1" {
		t.Fatalf("resolve self: %q %v", got, err)
	}
	if _, err := ResolveToolConversationID("self", ""); err == nil {
		t.Fatal("expected error resolving self without caller")
	}
	if v, set, err := OptionalText(nil, "notes"); err != nil || set || v != "" {
		t.Fatalf("nil optional: %q %v %v", v, set, err)
	}
	if v, set, err := OptionalText(json.RawMessage("null"), "notes"); err != nil || !set || v != "" {
		t.Fatalf("null optional: %q %v %v", v, set, err)
	}
	if _, _, err := OptionalText(json.RawMessage("123"), "notes"); err == nil {
		t.Fatal("expected error on non-string optional")
	}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	parseErr := func(string, time.Time, *time.Location) (time.Time, error) { return time.Time{}, errors.New("bad") }
	dueAt, dueDate, set, err := ParseToolDue("2026-12-10", now, time.UTC, "2006-01-02", parseErr)
	if err != nil || !set || dueAt != nil || dueDate == nil || dueDate.Format("2006-01-02") != "2026-12-10" {
		t.Fatalf("parse day due: %v %v %v %v", dueAt, dueDate, set, err)
	}
	if _, _, err := ParseToolRemind("2026-12-07T09:00", now, time.UTC, "2006-01-02", "2006-01-02 Mon 15:04", parseErr); err == nil {
		t.Fatal("expected past reminder error")
	}
	if got := FormatDue(nil, "2026-12-10", now.Add(time.Hour), true, false, false, time.UTC, "2006-01-02", "2006-01-02 Mon 15:04",
		func(time.Time) string { return "1h ago" }, func(time.Time) string { return "in 1h" }); !strings.Contains(got, "the whole day") || !strings.Contains(got, "in 1h") {
		t.Fatalf("format due = %q", got)
	}
}

func TestCompareByDueAndFormatLine(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	if CompareByDue(false, true, time.Time{}, time.Time{}, false, false, "", "", t0, t0) >= 0 {
		t.Fatal("open item must sort before done item")
	}
	if CompareByDue(false, false, t0, time.Time{}, true, false, "", "", t0, t0) >= 0 {
		t.Fatal("item with due date must sort before item without due date")
	}
	if CompareByDue(false, false, time.Time{}, time.Time{}, false, false, "high", "low", t0, t0) >= 0 {
		t.Fatal("high priority must sort before low priority")
	}
	remind := t0.Add(time.Hour)
	line := FormatLine(NewLineInput(
		"todo_1", "Ship patch", "high", "core", false, false, false, true,
		"", " · due soon", "", &remind, true, 2, true, "person", "Alex", "conv1",
		"external", "vendor", true, "ci", "run_1", "running",
	), time.UTC, "2006-01-02 Mon 15:04", func(s string, _ int) string { return s })
	for _, want := range []string{`todo_1 "Ship patch" [open, high priority, task]`, "project core", "(pushed)", "2 agent(s) on it", "responsible person: Alex", "conv conv1", "waiting(external): vendor", "external run ci/run_1 running"} {
		if !strings.Contains(line, want) {
			t.Fatalf("FormatLine %q missing %q", line, want)
		}
	}
}
