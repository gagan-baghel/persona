package northstarweekly

import (
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

func workersAgentDifference(weeks []Week, agents []db.TodoAgentRow, ready bool) Row {
	row := rowCells("workers_agent_difference", len(weeks))
	type leader struct {
		agent string
		at    time.Time
	}
	leaders := map[string]leader{}
	for _, agent := range agents {
		if agent.Source != "leader" {
			continue
		}
		if current, ok := leaders[agent.TodoID]; !ok || agent.LinkedAt.After(current.at) {
			leaders[agent.TodoID] = leader{agent: agent.Agent, at: agent.LinkedAt}
		}
	}
	for i, week := range weeks {
		if !ready {
			row.cells[i] = "unknown"
			continue
		}
		counts := map[string]int{"same": 0, "different": 0, "not_recorded": 0}
		workers := 0
		for _, worker := range agents {
			if worker.Source != "worker" || !contains(week, worker.LinkedAt) {
				continue
			}
			workers++
			leader, ok := leaders[worker.Via]
			switch {
			case !ok || worker.Agent == "" || leader.agent == "":
				counts["not_recorded"]++
			case worker.Agent == leader.agent:
				counts["same"]++
			default:
				counts["different"]++
			}
		}
		if workers == 0 {
			row.cells[i] = "not recorded"
		} else {
			row.cells[i] = map[string]any{"same": counts["same"], "different": counts["different"], "not_recorded": counts["not_recorded"], "n": workers}
		}
	}
	return row
}

func sessionsThatMayBeGone(agents []db.TodoAgentRow, archives map[string]time.Time, ready bool, now time.Time) Row {
	row := Row{id: "sessions_that_may_be_gone"}
	if !ready {
		row.snapshot = "unknown"
		return row
	}
	cutoff := now.Add(-recordingHistory)
	counts := map[string]int{"claude": 0, "agent_empty": 0, "reviewers": 0, "archived": 0}
	for _, agent := range agents {
		if !agent.LinkedAt.Before(cutoff) {
			continue
		}
		switch {
		case agent.Source == sourceReview:
			counts["reviewers"]++
		case agent.Agent == "claude":
			counts["claude"]++
		case agent.Agent == "":
			counts["agent_empty"]++
		}
	}
	for _, updatedAt := range archives {
		if updatedAt.Before(cutoff) {
			counts["archived"]++
		}
	}
	row.snapshot = map[string]any{
		"claude": counts["claude"], "agent_empty": counts["agent_empty"], "reviewers": counts["reviewers"],
		"archived": counts["archived"], "upper_bound": true,
	}
	return row
}

func continuations(weeks []Week, linked []time.Time, ready bool) Row {
	row := rowCells("continuations", len(weeks))
	for i, week := range weeks {
		if !ready {
			row.cells[i] = "unknown"
			continue
		}
		count := 0
		for _, at := range linked {
			if contains(week, at) {
				count++
			}
		}
		if count == 0 {
			row.cells[i] = "not recorded"
		} else {
			row.cells[i] = count
		}
	}
	return row
}

func dispatched(weeks []Week, tasks []time.Time, enabled, configUnknown bool) Row {
	row := rowCells("dispatched_tasks", len(weeks))
	oldest, latest := time.Time{}, time.Time{}
	for _, at := range tasks {
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		if latest.IsZero() || at.After(latest) {
			latest = at
		}
	}
	if len(tasks) < dispatchKeepMost {
		oldest = time.Time{}
	}
	for i, week := range weeks {
		switch {
		case configUnknown:
			row.cells[i] = "unknown"
		case !enabled:
			row.cells[i] = "not enabled"
		case !latest.IsZero() && !week.since.After(latest.Add(-dispatchKeep)):
			row.cells[i] = "unknown"
		case !oldest.IsZero() && oldest.After(week.since):
			row.cells[i] = "unknown"
		default:
			count := 0
			for _, at := range tasks {
				if contains(week, at) {
					count++
				}
			}
			row.cells[i] = count
		}
	}
	return row
}
