package transcript

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

var foldCreatedTask = lazyre.New(`Task #([A-Za-z0-9_-]+) created successfully`)
var foldListedTask = lazyre.New(`^#([A-Za-z0-9_-]+) \[(pending|in_progress|completed)\] (.+)$`)

type taskFields map[string]json.RawMessage

// str is the field as text: a string, or a number or boolean as written; nil for anything else. A value's first byte
// says which it can be, so a string is decoded as one and an object, array or null not at all (every plan result
// goes through here, and a planSeed reads thousands of them).
func (f taskFields) str(key string) *string {
	raw := f[key]
	switch {
	case len(raw) == 0 || raw[0] == '{' || raw[0] == '[' || raw[0] == 'n':
		return nil
	case raw[0] == '"':
		if s, ok := plainJSONString(raw); ok {
			return &s
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return nil
		}
		return &s
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	switch value.(type) {
	case float64, bool:
		s := string(raw)
		return &s
	}
	return nil
}

// plainJSONString is a JSON string with nothing to decode (no escape, no control character, valid UTF-8) as the text
// it holds; false for any other, which the decoder reads.
func plainJSONString(raw []byte) (string, bool) {
	if len(raw) < 2 || raw[len(raw)-1] != '"' {
		return "", false
	}
	body := raw[1 : len(raw)-1]
	for _, c := range body {
		if c == '\\' || c == '"' || c < 0x20 {
			return "", false
		}
	}
	if !utf8.Valid(body) {
		return "", false
	}
	return string(body), true
}

// taskObject is raw as a JSON object, nil when it is none. A tool's text answer ("Updated task #1 status") is not
// handed to the decoder: its error costs more than the rest of the result's parse.
func taskObject(raw []byte) taskFields {
	if !startsWith(raw, '{') {
		return nil
	}
	var fields taskFields
	_ = json.Unmarshal(raw, &fields)
	return fields
}

// startsWith says whether raw's first byte past white space is c.
func startsWith(raw []byte, c byte) bool {
	raw = bytes.TrimLeft(raw, " \t\r\n")
	return len(raw) > 0 && raw[0] == c
}

func foldTaskSnapshots(run []proto.Item, uses map[string]proto.Item) []proto.FoldTaskSnapshot {
	var snapshots []proto.FoldTaskSnapshot
	for _, result := range run {
		if result.Kind != proto.KindToolResult || result.IsError {
			continue
		}
		use, ok := uses[result.ToolUseID]
		if !ok || !planTools[use.ToolName] {
			continue
		}
		if snapshot, ok := taskSnapshot(use, result, taskObject(use.ToolInput)); ok {
			snapshots = append(snapshots, snapshot)
		}
	}
	return snapshots
}

// taskSnapshot is what a plan call's successful result did to the list (use's input decoded as input, which trackPlan
// also reads); false when it did nothing the list can take.
func taskSnapshot(use, result proto.Item, input taskFields) (proto.FoldTaskSnapshot, bool) {
	output := strings.TrimSpace(StripToolResultTimestampHeaders(result.Text))
	obj := taskObject([]byte(output))
	if string(obj["success"]) == "false" || (obj["error"] != nil && string(obj["error"]) != "null") {
		return proto.FoldTaskSnapshot{}, false
	}
	snapshot := proto.FoldTaskSnapshot{Entries: []proto.FoldTask{}, SourceItemID: use.ID, SourceToolUseID: use.ToolUseID, SourceSeq: use.Seq}
	switch use.ToolName {
	case "TodoWrite", claudeDesktopPlan:
		key := "todos"
		if use.ToolName == claudeDesktopPlan {
			key = "items"
		}
		raw, exists := obj[key]
		if !exists {
			raw = input[key]
		}
		var todos []taskFields
		if !startsWith(raw, '[') || json.Unmarshal(raw, &todos) != nil {
			return proto.FoldTaskSnapshot{}, false
		}
		valid := true
		for i, todo := range todos {
			subject := todo.str("content")
			if subject == nil || strings.TrimSpace(*subject) == "" {
				valid = false
				break
			}
			snapshot.Entries = append(snapshot.Entries, proto.FoldTask{ID: "todo:" + strconv.Itoa(i), Subject: subject, Description: todo.str("activeForm"), Status: normalizedTaskStatus(todo.str("status"))})
		}
		if !valid {
			return proto.FoldTaskSnapshot{}, false
		}
		snapshot.Replace = "todo"
	case "TaskCreate", "TaskUpdate":
		fields := taskObject(obj["task"])
		if fields == nil {
			fields = obj
		}
		id := fields.str("id")
		if id == nil {
			id = fields.str("taskId")
		}
		if id == nil && use.ToolName == "TaskUpdate" {
			id = input.str("taskId")
		}
		if id == nil && use.ToolName == "TaskCreate" {
			if match := foldCreatedTask.FindStringSubmatch(output); match != nil {
				id = &match[1]
			}
		}
		if id == nil {
			return proto.FoldTaskSnapshot{}, false
		}
		merged := taskFields{}
		for k, v := range input {
			merged[k] = v
		}
		for k, v := range fields {
			merged[k] = v
		}
		entry := proto.FoldTask{ID: "task:" + *id, Subject: merged.str("subject"), Description: merged.str("description"), Status: merged.str("status")}
		if use.ToolName == "TaskCreate" {
			snapshot.FallbackStatus = "pending"
		}
		snapshot.Entries = append(snapshot.Entries, entry)
	case "TaskList":
		raw, exists := obj["tasks"]
		if !exists {
			raw = json.RawMessage(output)
		}
		var entries []taskFields
		if !startsWith(raw, '[') || json.Unmarshal(raw, &entries) != nil {
			if output != "No tasks found" && output != "No tasks found." {
				valid := true
				for _, line := range strings.Split(output, "\n") {
					if strings.TrimSpace(line) == "" {
						continue
					}
					match := foldListedTask.FindStringSubmatch(strings.TrimSpace(line))
					if match == nil {
						valid = false
						break
					}
					fields := taskFields{}
					for k, v := range map[string]string{"id": match[1], "status": match[2], "subject": match[3]} {
						fields[k], _ = json.Marshal(v)
					}
					entries = append(entries, fields)
				}
				if !valid || len(entries) == 0 {
					return proto.FoldTaskSnapshot{}, false
				}
			}
		}
		valid := true
		for _, fields := range entries {
			id, subject := fields.str("id"), fields.str("subject")
			if id == nil || subject == nil {
				valid = false
				break
			}
			snapshot.Entries = append(snapshot.Entries, proto.FoldTask{ID: "task:" + *id, Subject: subject, Description: fields.str("description"), Status: fields.str("status")})
		}
		if !valid {
			return proto.FoldTaskSnapshot{}, false
		}
		snapshot.Replace = "task"
	default:
		return proto.FoldTaskSnapshot{}, false
	}
	return snapshot, true
}

// lastPlanSnapshot is the plan as the run's last call that changed it left it (Fold.PlanSnapshot), nil when none did.
func lastPlanSnapshot(run []proto.Item) *proto.PlanSnapshot {
	for i := len(run) - 1; i >= 0; i-- {
		if run[i].PlanSnapshot != nil {
			return run[i].PlanSnapshot
		}
	}
	return nil
}

func normalizedTaskStatus(status *string) *string {
	if status != nil && (*status == "pending" || *status == "in_progress" || *status == "completed") {
		return status
	}
	unknown := "unknown"
	return &unknown
}
