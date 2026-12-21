package supervisionstore

import (
	"encoding/json"

	"github.com/nwverse/persona/sdk/go/wire"
)

// RedactLegacyGroups removes private work from every legacy display home before
// the conversation groups can be folded into the secretary projection. Raw fields
// preserve the existing group/task contract, including fields outside the SDK view.
func RedactLegacyGroups[G any](groups []G, hiddenTasks map[string]bool, hiddenSession func(string) bool, userCheck func(string) bool) ([]G, error) {
	if len(groups) == 0 {
		return groups, nil
	}
	raw, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	var rows []map[string]json.RawMessage
	if err = json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	kept := make([]map[string]json.RawMessage, 0, len(rows))
	for _, row := range rows {
		var id string
		if err = json.Unmarshal(row["id"], &id); err != nil {
			return nil, err
		}
		if hiddenSession(id) {
			continue
		}
		var tasks []json.RawMessage
		if err = json.Unmarshal(row["tasks"], &tasks); err != nil {
			return nil, err
		}
		visible := make([]json.RawMessage, 0, len(tasks))
		counts, running := wire.SupervisorProjectionCounts{}, false
		for _, task := range tasks {
			var view struct {
				ID     string                           `json:"id"`
				State  string                           `json:"state"`
				Agents []wire.SupervisorProjectionAgent `json:"agents"`
			}
			if err = json.Unmarshal(task, &view); err != nil {
				return nil, err
			}
			if hiddenTasks[view.ID] {
				continue
			}
			agents, changed := visibleAgents(view.Agents, hiddenSession)
			if changed {
				var fields map[string]json.RawMessage
				if err = json.Unmarshal(task, &fields); err != nil {
					return nil, err
				}
				fields["agents"], err = json.Marshal(agents)
				if err != nil {
					return nil, err
				}
				task, err = json.Marshal(fields)
				if err != nil {
					return nil, err
				}
			}
			AddTreeCount(&counts, view.State)
			if view.State == "review" && userCheck(view.ID) {
				counts.UserCheck++
			}
			running = running || agentsRunning(agents)
			visible = append(visible, task)
		}
		row["tasks"], err = json.Marshal(visible)
		if err != nil {
			return nil, err
		}
		row["counts"], err = json.Marshal(counts)
		if err != nil {
			return nil, err
		}
		if rawSessions, ok := row["sessions"]; ok {
			var sessions []json.RawMessage
			if err = json.Unmarshal(rawSessions, &sessions); err != nil {
				return nil, err
			}
			shown := make([]json.RawMessage, 0, len(sessions))
			for _, session := range sessions {
				var view struct {
					ID    string `json:"session_id"`
					State string `json:"state"`
				}
				if err = json.Unmarshal(session, &view); err != nil {
					return nil, err
				}
				if !hiddenSession(view.ID) {
					shown = append(shown, session)
					// A visible direct session at work keeps its home running, as the tree's setSessions marks it.
					running = running || view.State == "working"
				}
			}
			if len(shown) == 0 {
				delete(row, "sessions")
			} else {
				row["sessions"], err = json.Marshal(shown)
				if err != nil {
					return nil, err
				}
			}
		}
		row["running"], err = json.Marshal(running)
		if err != nil {
			return nil, err
		}
		kept = append(kept, row)
	}
	raw, err = json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	var out []G
	err = json.Unmarshal(raw, &out)
	return out, err
}

func visibleAgents(agents []wire.SupervisorProjectionAgent, hidden func(string) bool) ([]wire.SupervisorProjectionAgent, bool) {
	out := make([]wire.SupervisorProjectionAgent, 0, len(agents))
	changed := false
	for _, agent := range agents {
		if hidden(string(agent.SessionID)) {
			changed = true
			continue
		}
		children, nested := visibleAgents(agent.Children, hidden)
		if nested {
			agent.Children = children
			changed = true
		}
		out = append(out, agent)
	}
	return out, changed
}

func agentsRunning(agents []wire.SupervisorProjectionAgent) bool {
	for _, agent := range agents {
		if agent.State == "working" || agentsRunning(agent.Children) {
			return true
		}
	}
	return false
}
