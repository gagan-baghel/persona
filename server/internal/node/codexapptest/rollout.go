package codexapptest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func WriteFinishedRollout(t *testing.T, codexHome, threadID, cwd string, age time.Duration, extraLines ...string) string {
	t.Helper()
	at := time.Now().Add(-age).UTC()
	dir := filepath.Join(codexHome, "sessions", at.Format("2006"), at.Format("01"), at.Format("02"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{
		"timestamp": at.Add(-2 * time.Minute).Format(time.RFC3339Nano),
		"type":      "session_meta",
		"payload": map[string]any{
			"id":            threadID,
			"cwd":           cwd,
			"originator":    "Codex Desktop",
			"source":        "vscode",
			"thread_source": "user",
		},
	})
	userMsg, _ := json.Marshal(map[string]any{
		"timestamp": at.Add(-90 * time.Second).Format(time.RFC3339Nano),
		"type":      "event_msg",
		"payload": map[string]any{
			"type": "item_completed",
			"item": map[string]any{
				"type":    "UserMessage",
				"id":      "u1",
				"content": []any{map[string]any{"type": "text", "text": "Open a draft MR for the sync fix."}},
			},
		},
	})
	assistantMsg, _ := json.Marshal(map[string]any{
		"timestamp": at.Add(-30 * time.Second).Format(time.RFC3339Nano),
		"type":      "event_msg",
		"payload": map[string]any{
			"type": "item_completed",
			"item": map[string]any{
				"type":    "AgentMessage",
				"id":      "a1",
				"phase":   "final_answer",
				"content": []any{map[string]any{"type": "text", "text": "Draft MR is ready for follow-up."}},
			},
		},
	})
	lines := []string{
		string(meta),
		`{"timestamp":"` + at.Add(-95*time.Second).Format(time.RFC3339Nano) + `","type":"event_msg","payload":{"type":"task_started"}}`,
		string(userMsg),
		string(assistantMsg),
	}
	if len(extraLines) == 0 {
		lines = append(lines, `{"timestamp":"`+at.Format(time.RFC3339Nano)+`","type":"event_msg","payload":{"type":"task_complete"}}`)
	} else {
		lines = append(lines, extraLines...)
	}
	path := filepath.Join(dir, "rollout-"+at.Format("2006-01-02T15-04-05")+"-"+threadID+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	return path
}
