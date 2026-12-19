package projection

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Task-get views. The default summary is what a supervisor needs to decide the next action; full keeps the complete
// notes and history for a deliberate read.
const (
	TaskGetSummary = "summary"
	TaskGetFull    = "full"
)

const (
	summaryNotesRunes    = 1600
	summaryEvidenceRunes = 800
	summaryProgressRunes = 1200
	summaryStateRunes    = 800
)

// ReplyJSON marshals a task tool reply, preserving the handler's error before encoding.
func ReplyJSON(result any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(result)
	return string(raw), err
}

// TaskGetReply renders a task_get MCP result. An empty view means summary. Unknown views are rejected instead of
// silently returning an unexpected shape.
func TaskGetReply(view string, reply any) (string, error) {
	raw, err := json.Marshal(reply)
	if err != nil {
		return "", err
	}
	switch strings.TrimSpace(view) {
	case TaskGetFull:
		return string(raw), nil
	case "", TaskGetSummary:
		compacted, err := compactTaskGet(raw)
		if err != nil {
			return "", err
		}
		return string(compacted), nil
	default:
		return "", fmt.Errorf("view must be %q or %q", TaskGetSummary, TaskGetFull)
	}
}

func compactTaskGet(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	root["view"] = TaskGetSummary

	if task, ok := root["task"].(map[string]any); ok {
		if notes, present := task["notes"]; present {
			task["notes"] = clipJSONString(notes, summaryNotesRunes)
		}
		for _, key := range []string{"done_reason", "cancelled_reason", "start_error", "result_report", "ask", "decision_review",
			"decision_later", "check", "delivery", "wait_state", "external_run", "start_failure", "retry_with"} {
			if value, present := task[key]; present {
				task[key] = clipJSONTree(value, summaryStateRunes)
			}
		}
		if brief, ok := task["brief"].(map[string]any); ok {
			delete(brief, "log") // the chronological scope log is the largest historical field
			if result, ok := brief["result"].(map[string]any); ok {
				clipJSONTree(result, summaryProgressRunes)
			}
		}
		if supervision, ok := task["supervision"].(map[string]any); ok {
			keepLastArrayItem(supervision, "reviews")
			clipJSONTree(supervision, summaryProgressRunes)
		}
		if agents, ok := task["agents"].([]any); ok {
			for _, agent := range agents {
				if row, ok := agent.(map[string]any); ok {
					clipJSONTree(row, summaryStateRunes)
				}
			}
		}
		delete(task, "images") // display URLs add bytes without helping supervision decisions
	}

	if criteria, ok := root["criteria"].([]any); ok {
		for _, item := range criteria {
			if criterion, ok := item.(map[string]any); ok {
				if evidence, present := criterion["evidence"]; present {
					criterion["evidence"] = clipJSONString(evidence, summaryEvidenceRunes)
				}
				if change, present := criterion["change"]; present {
					criterion["change"] = clipJSONString(change, summaryEvidenceRunes)
				}
			}
		}
	}
	// These records are not in the current MCP detail reply, but trimming them here keeps the summary honest if the
	// handler starts attaching them again.
	keepLastArrayItems(root, "rounds", 5)
	keepLastArrayItems(root, "results", 5)
	keepLastArrayItems(root, "decisions", 10)
	keepLastArrayItems(root, "handoffs", 1)
	return json.Marshal(root)
}

func clipJSONString(value any, maxRunes int) any {
	text, ok := value.(string)
	if !ok {
		return value
	}
	return clipSummaryText(text, maxRunes)
}

func clipSummaryText(text string, maxRunes int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= maxRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxRunes]) + " … [truncated; request view=full for the complete text]"
}

// clipJSONTree bounds long prose inside current-state objects while leaving booleans, numbers, IDs and short status
// values untouched. Arrays keep all their entries here; only explicitly historical arrays are truncated by key.
func clipJSONTree(value any, maxRunes int) any {
	switch x := value.(type) {
	case string:
		return clipSummaryText(x, maxRunes)
	case []any:
		for i := range x {
			x[i] = clipJSONTree(x[i], maxRunes)
		}
	case map[string]any:
		for key, item := range x {
			x[key] = clipJSONTree(item, maxRunes)
		}
	}
	return value
}

func keepLastArrayItem(object map[string]any, key string) {
	keepLastArrayItems(object, key, 1)
}

func keepLastArrayItems(object map[string]any, key string, keep int) {
	items, ok := object[key].([]any)
	if !ok || len(items) <= keep {
		return
	}
	object[key] = items[len(items)-keep:]
}
