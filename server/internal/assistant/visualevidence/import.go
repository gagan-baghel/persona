package visualevidence

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ParseImportRequest validates the minimal todo_evidence_add arguments after the MCP schema.
// It returns primitive values rather than an exported record to keep the library API small.
func ParseImportRequest(raw json.RawMessage) (todoID, path, machineID, label string, err error) {
	var in struct {
		TodoID    string `json:"todo_id"`
		Path      string `json:"path"`
		MachineID string `json:"machine_id"`
		Label     string `json:"label"`
	}
	if err = json.Unmarshal(raw, &in); err != nil {
		return "", "", "", "", fmt.Errorf("arguments: %w", err)
	}
	todoID, path = strings.TrimSpace(in.TodoID), strings.TrimSpace(in.Path)
	machineID, label = strings.TrimSpace(in.MachineID), strings.TrimSpace(in.Label)
	if todoID == "" || path == "" {
		err = errors.New("todo_id and path are required")
	}
	return
}

// ImportResult is the JSON tool result carrying only the opaque task-scoped evidence reference.
func ImportResult(evidenceID, todoID, mime string, size int) string {
	raw, _ := json.Marshal(map[string]any{"evidence_id": evidenceID, "todo_id": todoID, "mime": mime,
		"size": size, "usage": "put this id in visual_evidence.screenshots[].evidence_id on task_review(verdict=needs_user) for the same todo_id"})
	return string(raw)
}
