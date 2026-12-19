package db

import (
	"testing"
	"time"
)

func TestTodoEditApplyOwnerPriorityOverride(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	row := TodoRow{
		ID:             "todo_owner_1",
		Title:          "Direct request",
		OwnerRequested: true,
	}
	low := PriorityLow
	override := true
	TodoEdit{Priority: &low, OwnerPriorityOverride: &override}.Apply(&row, now)
	if !row.OwnerRequested {
		t.Fatal("OwnerRequested provenance must be preserved across edits")
	}
	if !row.OwnerPriorityOverride || row.Priority != PriorityLow {
		t.Fatalf("after demotion: priority=%q override=%v, want low/true", row.Priority, row.OwnerPriorityOverride)
	}

	// Legacy row defaults stay false and unaffected when OwnerPriorityOverride is nil.
	legacy := TodoRow{ID: "todo_legacy_1", Title: "Legacy"}
	title := "Updated legacy"
	TodoEdit{Title: &title}.Apply(&legacy, now)
	if legacy.OwnerRequested || legacy.OwnerPriorityOverride {
		t.Fatalf("legacy row unexpected flags: owner_requested=%v override=%v", legacy.OwnerRequested, legacy.OwnerPriorityOverride)
	}
}
