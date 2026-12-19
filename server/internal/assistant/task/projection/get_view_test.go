package projection

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTaskGetSummaryKeepsDecisionsAndDropsHistory(t *testing.T) {
	notes := strings.Repeat("long task note ", 800)
	full := map[string]any{
		"task": map[string]any{
			"id":    "todo-example",
			"phase": "running",
			"stage": "verify",
			"notes": notes,
			"brief": map[string]any{
				"criteria": []any{"tests pass", "draft PR open"},
				"log":      []any{map[string]any{"at": "2026-01-01", "text": strings.Repeat("history ", 500)}},
			},
			"supervision": map[string]any{
				"state":     "review",
				"round":     float64(3),
				"done_when": []any{"criterion one"},
				"reviews": []any{
					map[string]any{"verdict": "changes", "body": strings.Repeat("old review ", 300)},
					map[string]any{"verdict": "pass", "body": "latest progress summary"},
				},
			},
			"wait_state": map[string]any{"kind": "external", "summary": "waiting for CI"},
			"images":     []any{map[string]any{"url": "/api/v1/tasks/id/images/one"}},
		},
		"criteria": []any{
			map[string]any{"criterion": "tests pass", "state": "met", "evidence": strings.Repeat("evidence ", 300)},
			map[string]any{"criterion": "draft PR open", "state": "unchecked"},
		},
		"links": []any{map[string]any{"url": "https://example.invalid/pr/1", "title": "Delivery PR"}},
	}

	out, err := TaskGetReply("", full)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) >= len(notes)/2 {
		t.Fatalf("summary is still large: %d bytes", len(out))
	}
	var got struct {
		View string `json:"view"`
		Task struct {
			Phase string `json:"phase"`
			Stage string `json:"stage"`
			Notes string `json:"notes"`
			Brief struct {
				Log json.RawMessage `json:"log"`
			} `json:"brief"`
			Supervision struct {
				Reviews []map[string]any `json:"reviews"`
			} `json:"supervision"`
			Images json.RawMessage `json:"images"`
		} `json:"task"`
		Criteria []struct {
			State    string `json:"state"`
			Evidence string `json:"evidence"`
		} `json:"criteria"`
		Links []map[string]any `json:"links"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.View != TaskGetSummary || got.Task.Phase != "running" || got.Task.Stage != "verify" {
		t.Fatalf("summary lost current state: %+v", got)
	}
	if !strings.Contains(got.Task.Notes, "truncated") || len([]rune(got.Task.Notes)) > summaryNotesRunes+80 {
		t.Fatalf("notes were not bounded: %d runes", len([]rune(got.Task.Notes)))
	}
	if len(got.Task.Brief.Log) != 0 || len(got.Task.Images) != 0 {
		t.Fatalf("bulky history/images retained: log=%s images=%s", got.Task.Brief.Log, got.Task.Images)
	}
	if len(got.Task.Supervision.Reviews) != 1 || got.Task.Supervision.Reviews[0]["verdict"] != "pass" {
		t.Fatalf("latest review not retained: %+v", got.Task.Supervision.Reviews)
	}
	if len(got.Criteria) != 2 || got.Criteria[0].State != "met" || got.Criteria[1].State != "unchecked" {
		t.Fatalf("criterion states lost: %+v", got.Criteria)
	}
	if len(got.Criteria[0].Evidence) == 0 || len([]rune(got.Criteria[0].Evidence)) > summaryEvidenceRunes+80 {
		t.Fatalf("criterion evidence was not bounded: %q", got.Criteria[0].Evidence)
	}
	if len(got.Links) != 1 || got.Links[0]["title"] != "Delivery PR" {
		t.Fatalf("key links lost: %+v", got.Links)
	}

	complete, err := TaskGetReply(TaskGetFull, full)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(complete, notes) || !strings.Contains(complete, `"log"`) {
		t.Fatal("full view did not preserve notes and history")
	}
	if _, err := TaskGetReply("verbose", full); err == nil {
		t.Fatal("unknown view must be rejected")
	}
}
