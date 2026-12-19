package projection

import (
	"testing"
	"time"
)

func TestOwnerRequestPrioritySectionTodoRanking(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	due := now.Add(3 * time.Hour)

	makeList := func(prioritize bool) []Facts {
		return []Facts{
			{ID: "auto-high", Title: "Auto high", Priority: priorityHigh, CreatedAt: now.Add(-1 * time.Minute), PrioritizeOwnerRequests: prioritize},
			{ID: "owner-normal", Title: "Owner normal", OwnerRequested: true, CreatedAt: now.Add(-5 * time.Minute), PrioritizeOwnerRequests: prioritize},
			{ID: "owner-demoted", Title: "Owner demoted", OwnerRequested: true, OwnerPriorityOverride: true, CreatedAt: now.Add(-2 * time.Minute), PrioritizeOwnerRequests: prioritize},
			{ID: "due-auto", Title: "Due auto", DueAt: &due, Priority: priorityLow, CreatedAt: now.Add(-10 * time.Minute), PrioritizeOwnerRequests: prioritize},
		}
	}

	rankByID := func(prioritize bool) map[string]int {
		list := makeList(prioritize)
		views := Views(list, now)
		out := make(map[string]int, len(list))
		for i, f := range list {
			out[f.ID] = views[i].Rank
		}
		return out
	}

	// Default off: due-auto (0) < auto-high (1) < owner-demoted (2, newer) < owner-normal (3).
	off := rankByID(false)
	if !(off["due-auto"] < off["auto-high"] && off["auto-high"] < off["owner-demoted"] && off["owner-demoted"] < off["owner-normal"]) {
		t.Fatalf("prioritize=false ranks = %v", off)
	}

	// Opt-in on: due-auto (0, hard due constraint) < owner-normal (1, boosted) < auto-high (2) < owner-demoted (3).
	on := rankByID(true)
	if !(on["due-auto"] < on["owner-normal"] && on["owner-normal"] < on["auto-high"] && on["auto-high"] < on["owner-demoted"]) {
		t.Fatalf("prioritize=true ranks = %v", on)
	}
}
