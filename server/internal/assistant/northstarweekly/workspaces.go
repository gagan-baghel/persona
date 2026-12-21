package northstarweekly

func workspaces(finished [][]string, plans []PlanTask, ready bool) Row {
	row := rowCells("workspaces_of_closed_todos", len(finished))
	bindings := map[string]PlanTask{}
	legacyTargets := map[string]PlanTask{}
	for _, task := range plans {
		if task.todoID != "" {
			bindings[task.todoID] = task
		}
		for _, id := range []string{task.reuseTodo, task.reservedTodoID} {
			if id != "" {
				legacyTargets[id] = task
			}
		}
	}
	for i, ids := range finished {
		if !ready {
			row.cells[i] = "unknown"
			continue
		}
		counts := map[string]int{"created": 0, "reused": 0, "shared": 0, "existing": 0, "none": 0, "not_recorded": 0}
		for _, id := range ids {
			task, ok := bindings[id]
			if !ok {
				task, ok = legacyTargets[id]
			}
			if !ok || task.resolved == "" {
				counts["not_recorded"]++
				continue
			}
			switch task.resolved {
			case "created", "reused", "shared":
				counts[task.resolved]++
			default:
				switch task.mode {
				case "existing", "none":
					counts[task.mode]++
				default:
					counts["not_recorded"]++
				}
			}
		}
		row.cells[i] = map[string]any{
			"created": counts["created"], "reused": counts["reused"], "shared": counts["shared"],
			"existing": counts["existing"], "none": counts["none"], "not_recorded": counts["not_recorded"],
			"n": len(ids), "still_there_and_clean": "not probed",
		}
	}
	return row
}
