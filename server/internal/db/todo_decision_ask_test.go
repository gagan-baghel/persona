package db

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// A handoff can move execution to running while the owner decision remains the live card. The exact ask is then not
// in execution_ask_id; the acceptance book and the latest needs_user review must still prove it. Only that combination
// lets CheckTodoAsk pass, and every ended/superseded round stays stale.
func TestCheckTodoAskAfterHandoffUsesLiveDecisionRecord(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	at := time.Now().UTC().Truncate(time.Microsecond)
	const id = "decision-after-handoff"
	createTodoState(t, d, id, at)
	asked := at.Add(time.Second)
	ask := "todo:decision@" + asked.Format(time.RFC3339Nano)

	putReview := func(when time.Time, state string, extra map[string]any) {
		t.Helper()
		review := map[string]any{"at": when, "verdict": "needs_user"}
		for k, v := range extra {
			review[k] = v
		}
		raw, _ := json.Marshal([]any{review})
		if err := d.PutTodoSupervision(ctx, TodoSupervisionRow{
			TodoID: id, State: state, Reviews: raw, UpdatedAt: when,
		}); err != nil {
			t.Fatal(err)
		}
	}
	putAsk := func(when time.Time, mutate func(map[string]any)) {
		t.Helper()
		a := map[string]any{
			"asked_at": when, "accepted_at": time.Time{}, "conclusion": true, "outcome": "decide",
		}
		if mutate != nil {
			mutate(a)
		}
		if err := d.PutSetting(ctx, "assistant.acceptance", map[string]any{id: a}); err != nil {
			t.Fatal(err)
		}
	}
	putReview(asked, "needs_user", nil)
	putAsk(asked, nil)
	run, err := d.QueueTodoRun(ctx, id, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.LinkTodoAgentWithSource(ctx, id, "box", "replacement", "", "/code", "claude", "", "manual", "test", at.Add(2*time.Second), &run); err != nil {
		t.Fatal(err)
	}
	if got := readTodoState(t, d, id); got.State.ExecutionState != "running" || got.State.AskID != "" {
		t.Fatalf("handoff state = %+v", got.State)
	}
	if err := d.CheckTodoAsk(ctx, id, ask); err != nil {
		t.Fatalf("the live decision was refused after handoff: %v", err)
	}

	stale := func(name string, reviewState string, reviewAt time.Time, extra map[string]any, mutate func(map[string]any)) {
		t.Helper()
		putReview(reviewAt, reviewState, extra)
		putAsk(asked, mutate)
		if err := d.CheckTodoAsk(ctx, id, ask); !errors.Is(err, ErrTodoStateConflict) {
			t.Fatalf("%s: CheckTodoAsk = %v, want state conflict", name, err)
		}
	}
	stale("answered", "needs_user", asked, nil, func(a map[string]any) { a["accepted_at"] = asked.Add(time.Minute) })
	stale("withdrawn", "needs_user", asked, nil, func(a map[string]any) { a["withdrawn_at"] = asked.Add(time.Minute) })
	stale("superseded", "needs_user", asked, nil, func(a map[string]any) { a["superseded"] = true })
	stale("recheck", "needs_user", asked, map[string]any{"recheck_at": asked.Add(time.Minute)}, nil)
	stale("newer review", "needs_user", asked.Add(time.Minute), nil, nil)
}
