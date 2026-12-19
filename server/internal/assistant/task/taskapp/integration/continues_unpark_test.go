package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
)

// A task_plan(continues=...) takeover starts a replacement Agent on a parked to-do. The takeover's new supervision
// round must end the park even when it is an explicit command-watch park (the production incident shape: the old
// binary left todo_supervision.state="parked" forever after the replacement Agent had been active for hours).
func TestContinuesPlanUnparksWatchPark(t *testing.T) {
	svc, _, st, todoID := setupWaitUntilEnv(t)

	parkArgs, _ := json.Marshal(map[string]any{
		"todo_id":    todoID,
		"verdict":    "parked",
		"waiting_on": "external_event",
		"until":      time.Now().UTC().Add(6 * time.Hour).Format(time.RFC3339),
		"reason":     "Waiting for the watched PR state to change",
		"evidence": map[string]any{
			"kind":       "watch",
			"target":     "PR 42",
			"wake":       "PR state changed",
			"next_actor": "external",
			"watch": map[string]any{
				"machine":    "box",
				"command":    "gh pr view 42 --json state",
				"trigger":    "changed",
				"interval_s": 600,
				"timeout_s":  30,
				"max_wait_s": 7200,
			},
		},
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{MachineID: "server", SessionID: "lead0001", Name: "task_review", Arguments: parkArgs}); res.IsError {
		t.Fatalf("task_review(watch parked): %+v", res)
	}
	row, reviews := readStoredSupervision(t, st, todoID)
	if row.State != "parked" || len(reviews) == 0 {
		t.Fatalf("seed park failed: state=%q reviews=%d", row.State, len(reviews))
	}
	parkAt := reviews[len(reviews)-1].At

	out, err := runToolJSON(t, svc, "lead0001", "task_plan", map[string]any{"tasks": []map[string]any{{
		"title":         "Continue the watched work",
		"prompt":        "Carry on after the replacement Agent took over.",
		"machine":       "box",
		"cwd":           "/code/app",
		"workspace":     "none",
		"readonly":      true,
		"permission":    "bypassPermissions",
		"why":           "The repository is on box",
		"continues":     todoID,
		"continues_why": "Replacing the parked worker with a fresh Agent",
	}}})
	if err != nil {
		t.Fatalf("task_plan(continues) failed: %v (%s)", err, out)
	}

	row, reviews = readStoredSupervision(t, st, todoID)
	if row.State == "parked" {
		t.Fatalf("continues left the watch park stuck: state=%q reviews=%d", row.State, len(reviews))
	}
	var ended *storedReview
	for i := range reviews {
		if !reviews[i].At.Before(parkAt) && reviews[i].Verdict == "parked" {
			ended = &reviews[i]
			break
		}
	}
	if ended == nil || ended.ParkEndedAt.IsZero() {
		t.Fatalf("the continued park review is missing park_ended_at: %+v", reviews)
	}
	if !ended.WatchStopped {
		t.Fatalf("the continued park's watch was not marked stopped: %+v", ended)
	}
}

// A park the old build left stuck is healed by the first supervision sweep after upgrade once a replacement Agent
// was bound after the park. The test drives the real Run startup sweep; no direct internal call.
func TestSupervisionSweepHealsPostParkReplacement(t *testing.T) {
	svc, _, st, todoID := setupWaitUntilEnv(t)

	parkArgs, _ := json.Marshal(map[string]any{
		"todo_id": todoID, "verdict": "parked", "waiting_on": "external_event",
		"until": time.Now().UTC().Add(6 * time.Hour).Format(time.RFC3339), "reason": "Old build stuck park",
		"evidence": map[string]any{"kind": "watch", "target": "x", "wake": "w", "next_actor": "external",
			"watch": map[string]any{"machine": "box", "command": "gh pr view 1", "trigger": "changed", "interval_s": 600, "timeout_s": 30, "max_wait_s": 7200}},
	})
	if res := svc.Tool(t.Context(), assistant.ToolCall{MachineID: "server", SessionID: "lead0001", Name: "task_review", Arguments: parkArgs}); res.IsError {
		t.Fatalf("park: %+v", res)
	}
	if row, _ := readStoredSupervision(t, st, todoID); row.State != "parked" {
		t.Fatalf("seed state=%q", row.State)
	}
	// Replacement Agent bound strictly after the park (the production continuation shape).
	if code, body := resumeHTTPJSON(t, svc, http.MethodPut, "/api/v1/todos/"+todoID+"/agents/box/wrk00002", map[string]any{}); code != http.StatusOK {
		t.Fatalf("link replacement = %d: %s", code, body)
	}

	runCtx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); svc.Run(runCtx) }()
	t.Cleanup(func() { cancel(); <-done })

	waitSettleUntil(t, "post-park replacement healed by startup sweep", 10*time.Second, func() bool {
		r, _ := readStoredSupervision(t, st, todoID)
		return r.State != "parked"
	})
}
