package northstarweekly

import (
	"encoding/json"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func independentReview(weeks []Week, rawReviews []json.RawMessage, agents []db.TodoAgentRow, ready, enabled, configUnknown bool) Row {
	row := rowCells("independent_review", len(weeks))
	if configUnknown {
		row.cells = unknownCells(len(weeks))
		return row
	}
	if !enabled {
		for i := range row.cells {
			row.cells[i] = "not enabled"
		}
		return row
	}
	if !ready {
		row.cells = unknownCells(len(weeks))
		return row
	}
	runs := make([]map[string]bool, len(weeks))
	results := make([]map[string]int, len(weeks))
	starts := map[string]time.Time{}
	for i := range weeks {
		runs[i] = map[string]bool{}
		results[i] = map[string]int{}
	}
	for _, raw := range rawReviews {
		var review autoReview
		if err := json.Unmarshal(raw, &review); err != nil || review.ID == "" {
			row.cells = unknownCells(len(weeks))
			return row
		}
		if review.State != autoSkipped && !review.StartedAt.IsZero() {
			starts[review.ID] = review.StartedAt
		}
		for i, week := range weeks {
			if review.EndedAt != nil && contains(week, *review.EndedAt) {
				results[i][review.State]++
			}
		}
	}
	for _, agent := range agents {
		if agent.Source != sourceReview || agent.Via == "" {
			continue
		}
		if _, ok := starts[agent.Via]; !ok {
			starts[agent.Via] = agent.LinkedAt
		}
	}
	for id, started := range starts {
		for i, week := range weeks {
			if contains(week, started) {
				runs[i][id] = true
			}
		}
	}
	for i := range weeks {
		row.cells[i] = map[string]any{"by_result": results[i], "runs_started": len(runs[i]), "lower_bound": true}
	}
	return row
}

// IndependentReview exposes the review aggregation to the one root-package unit test that constructs a synthetic
// week. The returned cells retain the original map shapes.
func IndependentReview(rawReviews []json.RawMessage, agents []db.TodoAgentRow, start, until time.Time, ready, enabled, configUnknown bool) []any {
	weeks := []Week{{since: start, until: until}}
	return independentReview(weeks, rawReviews, agents, ready, enabled, configUnknown).cells
}
