package todocli

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"pgregory.net/rapid"
)

// legacyLedgerEntry is one logical row of the pre-W2-S4 /todos ledger. The dual
// domains are two projections of that same row: Core Tasks own lifecycle and
// direction; the personal module owns checklist fields.
type legacyLedgerEntry struct {
	id           string
	title        string
	notes        string
	project      string
	manager      string
	section      string
	priority     string
	directionID  string
	direction    string
	created      time.Time
	updated      time.Time
	done         *time.Time
	cancelled    *time.Time
	due          *time.Time
	taskAsk      bool
	scheduleOnly bool
	// placement: 0 = Core task only, 1 = personal item only, 2 = both domains.
	placement int
}

func rapidTime(t *rapid.T, name string) time.Time {
	return time.Unix(int64(rapid.IntRange(0, 1_700_000_000).Draw(t, name+"-sec")), 0).UTC()
}

func optionalTime(t *rapid.T, name string) *time.Time {
	if rapid.Bool().Draw(t, name+"-present") {
		tm := rapidTime(t, name)
		return &tm
	}
	return nil
}

func drawEntry(t *rapid.T, i int) legacyLedgerEntry {
	kind := rapid.IntRange(0, 3).Draw(t, "id-kind")
	id := fmt.Sprintf("todo_%d", i)
	switch kind {
	case 1:
		id = fmt.Sprintf("todo_ask_%d", i)
	case 2:
		id = fmt.Sprintf("ask:%d", i)
	case 3:
		id = fmt.Sprintf("task_%d", i)
	}
	e := legacyLedgerEntry{
		id:           id,
		title:        rapid.StringMatching(`[A-Za-z]{1,16}`).Draw(t, "title"),
		notes:        rapid.StringMatching(`[A-Za-z]{0,24}`).Draw(t, "notes"),
		project:      rapid.StringMatching(`[a-z]{0,8}`).Draw(t, "project"),
		manager:      rapid.StringMatching(`[a-z]{1,8}`).Draw(t, "manager"),
		section:      rapid.StringMatching(`(today|tomorrow|week|later|)`).Draw(t, "section"),
		priority:     rapid.StringMatching(`(low|medium|high|)`).Draw(t, "priority"),
		directionID:  rapid.StringMatching(`dir-[0-9]{1,3}`).Draw(t, "direction-id"),
		direction:    rapid.StringMatching(`[A-Z][a-z]{1,8}`).Draw(t, "direction-name"),
		created:      rapidTime(t, "created"),
		updated:      rapidTime(t, "updated"),
		done:         optionalTime(t, "done"),
		due:          optionalTime(t, "due"),
		taskAsk:      rapid.Bool().Draw(t, "task-ask"),
		scheduleOnly: rapid.Bool().Draw(t, "schedule-only"),
		placement:    rapid.IntRange(0, 2).Draw(t, "placement"),
	}
	// Cancellation is a Core lifecycle state; the personal projection has no
	// cancelled field, so a cancelled row must live on the task side.
	if e.done == nil && rapid.Bool().Draw(t, "cancelled-present") {
		c := rapidTime(t, "cancelled")
		e.cancelled = &c
		if e.placement == 1 {
			e.placement = 0
		}
	}
	return e
}

func projectionsOf(entries []legacyLedgerEntry) ([]ext.TaskSummary, []ext.PersonalTodo) {
	var tasks []ext.TaskSummary
	var personal []ext.PersonalTodo
	for _, e := range entries {
		core := e.placement == 0 || e.placement == 2
		personalSide := e.placement == 1 || e.placement == 2
		if core {
			ts := ext.TaskSummary{
				ID:                     e.id,
				Manager:                e.manager,
				Title:                  e.title,
				Project:                e.project,
				EffectiveDirectionID:   e.directionID,
				EffectiveDirectionName: e.direction,
				CreatedAt:              e.created,
				UpdatedAt:              e.updated,
				AskPending:             e.taskAsk,
			}
			if e.done != nil {
				ts.DoneAt = *e.done
			}
			if e.cancelled != nil {
				ts.CancelledAt = *e.cancelled
			}
			if e.due != nil {
				ts.DueAt = *e.due
			}
			tasks = append(tasks, ts)
		}
		if personalSide {
			pt := ext.PersonalTodo{
				ID:           e.id,
				Title:        e.title,
				Notes:        e.notes,
				Section:      e.section,
				Priority:     e.priority,
				CreatedAt:    e.created,
				UpdatedAt:    e.updated,
				DoneAt:       e.done,
				DueAt:        e.due,
				ScheduleOnly: e.scheduleOnly,
			}
			personal = append(personal, pt)
		}
	}
	return tasks, personal
}

func isAskOwnerID(id string) bool {
	return strings.HasPrefix(id, "todo_ask_") || strings.HasPrefix(id, "ask:")
}

// oracleRow reconstructs the canonical legacy-ledger row the merge must yield
// for one entry, applying the same domain ownership the two projections imply.
func oracleRow(e legacyLedgerEntry) ext.OwnerLedgerRow {
	core := e.placement == 0 || e.placement == 2
	personalSide := e.placement == 1 || e.placement == 2
	row := ext.OwnerLedgerRow{
		ID:        e.id,
		Title:     e.title,
		CreatedAt: e.created,
		UpdatedAt: e.updated,
		DoneAt:    e.done,
		DueAt:     e.due,
	}
	// AskPending comes from the task flag on the Core side or the ask ID
	// convention on either side; a personal-only row has no ask flag field.
	if core {
		row.AskPending = e.taskAsk || isAskOwnerID(e.id)
	} else {
		row.AskPending = isAskOwnerID(e.id)
	}
	if core {
		row.Manager = e.manager
		row.Project = e.project
		row.DirectionID = e.directionID
		row.DirectionName = e.direction
		row.CancelledAt = e.cancelled
	} else {
		row.CancelledAt = nil
	}
	if personalSide {
		row.Notes = e.notes
		row.Section = e.section
		row.Priority = e.priority
		row.ScheduleOnly = e.scheduleOnly
	}
	return row
}

// expectedOrder mirrors the kernel's stable order: task rows first in task
// order, then personal-only rows in personal order.
func expectedOrder(entries []legacyLedgerEntry) []ext.OwnerLedgerRow {
	want := make([]ext.OwnerLedgerRow, 0, len(entries))
	for _, e := range entries {
		if e.placement == 0 || e.placement == 2 {
			want = append(want, oracleRow(e))
		}
	}
	for _, e := range entries {
		if e.placement == 1 {
			want = append(want, oracleRow(e))
		}
	}
	return want
}

// TestMergeOwnerLedgerEquivalentToLegacyPartition is the rapid equivalence
// gate: random legacy ledgers split across the two strict domains must merge
// back into exactly the canonical ledger (identity, field ownership, order and
// open/closed classification the old /todos consumers relied on).
func TestMergeOwnerLedgerEquivalentToLegacyPartition(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 40).Draw(t, "n")
		entries := make([]legacyLedgerEntry, n)
		seen := map[string]bool{}
		for i := range entries {
			e := drawEntry(t, i)
			// IDs are unique in the underlying ledger; regenerate the rare
			// prefix collision (kind prefixes are per-index, so this is a
			// defensive guard rather than a normal path).
			for seen[e.id] {
				e.id = fmt.Sprintf("todo_%d_%d", i, rapid.IntRange(0, 1_000_000).Draw(t, "collision"))
			}
			seen[e.id] = true
			entries[i] = e
		}
		tasks, personal := projectionsOf(entries)
		got := ext.MergeOwnerLedger(tasks, personal)
		want := expectedOrder(entries)

		if len(got) != len(want) {
			t.Fatalf("row count = %d, want %d", len(got), len(want))
		}
		if !reflect.DeepEqual(got, want) {
			for i := range want {
				if i >= len(got) {
					t.Fatalf("missing row %d: %+v", i, want[i])
				}
				if !reflect.DeepEqual(got[i], want[i]) {
					t.Fatalf("row %d (%s) mismatch\n got: %+v\nwant: %+v", i, want[i].ID, got[i], want[i])
				}
			}
			t.Fatalf("extra rows: %+v", got[len(want):])
		}

		// Consumer-facing legacy equivalence: the open set (no done and no
		// cancelled lifecycle) must be identical before and after the split.
		openGot := map[string]bool{}
		for _, row := range got {
			if row.DoneAt == nil && row.CancelledAt == nil {
				openGot[row.ID] = true
			}
		}
		openWant := map[string]bool{}
		for _, e := range entries {
			if e.done == nil && e.cancelled == nil {
				openWant[e.id] = true
			}
		}
		if !reflect.DeepEqual(openGot, openWant) {
			t.Fatalf("open set mismatch: got %v want %v", openGot, openWant)
		}
	})
}
