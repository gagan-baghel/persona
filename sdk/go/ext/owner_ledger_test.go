package ext

import (
	"testing"
	"time"
)

func TestMergeOwnerLedgerDedupAndOrder(t *testing.T) {
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	done := now.Add(-time.Hour)
	tasks := []TaskSummary{
		{ID: "task_1", Title: "Core", Manager: "m", UpdatedAt: now},
		{ID: "shared_1", Title: "Task title", UpdatedAt: now},
		{ID: "sch_1", Title: "Scheduled", UpdatedAt: now},
		{ID: "todo_ask_3", Title: "Ask", AskPending: true, UpdatedAt: now},
		{ID: "ask:4", Title: "Ask id prefix", UpdatedAt: now},
		{ID: "  ", Title: "blank id skipped"},
	}
	personal := []PersonalTodo{
		{ID: "personal_1", Title: "Milk", Section: "today", Notes: "Oat", UpdatedAt: now},
		{ID: "shared_1", Section: "week", Notes: "shared notes", Priority: "high", DoneAt: &done},
		{ID: "sch_1", ScheduleOnly: true},
		{ID: "  ", Title: "blank skipped"},
	}
	rows := MergeOwnerLedger(tasks, personal)

	wantIDs := []string{"task_1", "shared_1", "sch_1", "todo_ask_3", "ask:4", "personal_1"}
	if len(rows) != len(wantIDs) {
		t.Fatalf("len=%d want %d: %+v", len(rows), len(wantIDs), rows)
	}
	for i, want := range wantIDs {
		if rows[i].ID != want {
			t.Errorf("order[%d]=%q want %q", i, rows[i].ID, want)
		}
	}
	byID := map[string]OwnerLedgerRow{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	shared := byID["shared_1"]
	if shared.Title != "Task title" {
		t.Errorf("task title must win, got %q", shared.Title)
	}
	if shared.Notes != "shared notes" || shared.Section != "week" || shared.Priority != "high" {
		t.Errorf("personal checklist fields must fill overlap: %+v", shared)
	}
	if shared.DoneAt == nil || !shared.DoneAt.Equal(done) {
		t.Errorf("personal done time must fill missing task lifecycle: %+v", shared.DoneAt)
	}
	sch := byID["sch_1"]
	if !sch.ScheduleOnly {
		t.Error("schedule_only flag must be OR-merged")
	}
	if !byID["todo_ask_3"].AskPending || !byID["ask:4"].AskPending {
		t.Error("ask rows must be pending from flag or ID convention")
	}
	if byID["personal_1"].Section != "today" || byID["personal_1"].Notes != "Oat" {
		t.Errorf("personal-only row mapped wrong: %+v", byID["personal_1"])
	}
}

func TestMergeOwnerLedgerTaskLifecycleWins(t *testing.T) {
	doneTask := time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
	donePersonal := doneTask.Add(2 * time.Hour)
	cancelled := doneTask.Add(-time.Hour)
	rows := MergeOwnerLedger(
		[]TaskSummary{{
			ID: "t1", Title: "T", DoneAt: doneTask, CancelledAt: cancelled,
			EffectiveDirectionID: "d1", EffectiveDirectionName: "Dir",
		}},
		[]PersonalTodo{{ID: "t1", DoneAt: &donePersonal}},
	)
	if len(rows) != 1 {
		t.Fatalf("want one row, got %d", len(rows))
	}
	row := rows[0]
	if row.DoneAt == nil || !row.DoneAt.Equal(doneTask) {
		t.Errorf("task done_at must win over personal: %v", row.DoneAt)
	}
	if row.CancelledAt == nil || !row.CancelledAt.Equal(cancelled) {
		t.Errorf("cancelled_at missing: %v", row.CancelledAt)
	}
	if row.DirectionID != "d1" || row.DirectionName != "Dir" {
		t.Errorf("direction must come from task: %+v", row)
	}
}

func TestIsAskOwnerID(t *testing.T) {
	for id, want := range map[string]bool{
		"todo_ask_1": true,
		"ask:abc":    true,
		"todo_1":     false,
		"task_1":     false,
		"":           false,
	} {
		if got := isAskOwnerID(id); got != want {
			t.Errorf("isAskOwnerID(%q)=%v want %v", id, got, want)
		}
	}
}
