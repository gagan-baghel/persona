package overviewdigest_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// TestWireJSONShape pins the JSON contract the web client depends on: named id/enum types marshal as plain
// strings, the typed reason params use snake_case keys, and a zero optional due clock is omitted.
func TestWireJSONShape(t *testing.T) {
	now := fixedNow
	rich := overviewdigest.Build(assistantwire.OverviewDigestInput{
		Now:       now,
		Axis:      overviewdigest.AxisCategory,
		TopNLimit: 10,
		Items: []assistantwire.OverviewDigestItem{
			{
				ID:             "todo_ask_wire",
				Kind:           assistantwire.OverviewDigestKindAsk,
				Title:          "wire shape",
				Open:           true,
				AskWaiting:     true,
				WaitingSince:   now.Add(-26 * time.Hour),
				LifecycleState: assistantwire.OverviewLifecycleNeedsRecheck,
				BoardBucket:    "needs_you",
			},
			{
				ID:           "todo_verification_wire",
				Kind:         assistantwire.OverviewDigestKindAcceptance,
				Title:        "wire acceptance",
				Open:         true,
				WaitingKind:  assistantwire.OverviewDigestWaitAcceptance,
				WaitingSince: now.Add(-26 * time.Hour),
			},
			{
				ID:    "todo_parent",
				Kind:  assistantwire.OverviewDigestKindTodo,
				Title: "parent",
				Open:  true,
			},
			{
				ID:     "todo_child",
				Kind:   assistantwire.OverviewDigestKindTodo,
				Title:  "child",
				Open:   true,
				PartOf: "todo_parent",
			},
		},
		Tasks: []assistantwire.OverviewDigestTask{
			{ID: "task_wire", Title: "lane", Enabled: true, DeterministicFails: 2, FailureBackoffUntil: now.Add(30 * time.Minute)},
		},
	})
	raw, err := json.Marshal(rich)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{
		`"generated_at":"2026-12-05T12:00:00Z"`,
		`"id":"todo_ask_wire"`,
		`"kind":"ask"`,
		`"kind":"acceptance"`,
		`"wait_kind":"acceptance"`,
		`"code":"acceptance_waiting_age"`,
		`"acceptance_pending":1`,
		`"lifecycle_state":"needs_recheck"`,
		`"code":"owner_decision_waiting_age"`,
		`"observed_at":"2026-12-04T10:00:00Z"`,
		`"age_days":1`,
		`"code":"lifecycle_needs_recheck"`,
		`"code":"blocks_children"`,
		`"children":1`,
		`"code":"deterministic_backoff"`,
		`"fails":2`,
		`"active":true`,
		`"task_id":"task_wire"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("wire JSON missing %s\n%s", want, text)
		}
	}
	// GeneratedAt is always the supplied clock (B3a); zero time must never leak.
	if strings.Contains(text, `"generated_at":"0001-01-01`) {
		t.Errorf("zero generated_at leaked: %s", text)
	}
	// The ask item has no due clock: no zero-time serialization.
	if strings.Contains(text, `"due_at":"0001-01-01`) {
		t.Errorf("zero due_at must be omitted: %s", text)
	}
}
