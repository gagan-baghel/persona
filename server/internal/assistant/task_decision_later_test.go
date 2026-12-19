//go:build !assistant_shard || assistant_task

package assistant

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestTaskDecisionLaterPostgresRoundTrip(t *testing.T) {
	_, store := topologyPostgres(t)
	now := time.Now().UTC().Truncate(time.Second)
	round := now.Add(-time.Hour)
	env := dismissalEnv(t, store, round, false)
	env.s.tview.now = func() time.Time { return now }
	body, _ := json.Marshal(assistantwire.TodoDecisionLaterRequest{RoundAt: round})
	w := env.must(http.MethodPut, "/api/v1/tasks/task/decision-later", string(body))
	var state assistantwire.TodoDecisionLater
	stateErr := json.Unmarshal(w.Body.Bytes(), &state)
	restarted := dismissalEnv(t, store, round, false)
	restarted.s.tview.now = func() time.Time { return now }
	w = restarted.must(http.MethodGet, "/api/v1/todos/task", "")
	var response struct{ Todo listedTodo }
	if err := json.Unmarshal(w.Body.Bytes(), &response); stateErr != nil || err != nil || response.Todo.DecisionLater == nil || *response.Todo.DecisionLater != state {
		t.Fatalf("reading saved deferral on restart: %s (%v, %v)", w.Body, stateErr, err)
	}
}

func TestTaskDecisionLaterSurvivesRestartAndExpires(t *testing.T) {
	store := &memStore{}
	now := time.Now().UTC().Truncate(time.Second)
	round := now.Add(-time.Hour)
	env := dismissalEnv(t, store, round, true)
	env.s.tview.now = func() time.Time { return now }
	path := "/api/v1/todos/task/decision-later"
	read := func() listedTodo {
		t.Helper()
		w := env.must(http.MethodGet, "/api/v1/todos?fields=list", "")
		var out struct{ Todos []listedTodo }
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Todos) != 1 {
			t.Fatalf("to-do list: %s (%v)", w.Body, err)
		}
		return out.Todos[0]
	}
	deferRound := func(at time.Time) assistantwire.TodoDecisionLater {
		t.Helper()
		body, _ := json.Marshal(assistantwire.TodoDecisionLaterRequest{RoundAt: at})
		w := env.must(http.MethodPut, path, string(body))
		var later assistantwire.TodoDecisionLater
		if err := json.Unmarshal(w.Body.Bytes(), &later); err != nil || !later.RoundAt.Equal(at) || later.Receipt == "" {
			t.Fatalf("Later receipt: %s (%v)", w.Body, err)
		}
		return later
	}
	undo := func(later assistantwire.TodoDecisionLater) int {
		body, _ := json.Marshal(assistantwire.TodoDecisionLaterRequest{RoundAt: later.RoundAt, Receipt: later.Receipt})
		return env.do(http.MethodDelete, path, string(body)).Code
	}
	original := read()
	if original.Ask == nil || original.View.Section != assistantwire.TodoListSectionNeedsYou {
		t.Fatalf("expected a pending decision, got ask=%+v view=%+v", original.Ask, original.View)
	}
	at := original.Ask.AskedAt
	first := deferRound(at)
	if !first.LaterUntil.Equal(now.Add(2*time.Hour)) || deferRound(at) != first {
		t.Fatal("Later should use the hub's clock and return the same receipt on retry")
	}
	env = dismissalEnv(t, store, round, true)
	env.s.tview.now = func() time.Time { return now }
	if got := read(); got.DecisionLater == nil || *got.DecisionLater != first ||
		got.View.Section == assistantwire.TodoListSectionNeedsYou || got.Ask == nil {
		t.Fatalf("restart: Later=%+v view=%+v ask=%+v", got.DecisionLater, got.View, got.Ask)
	}
	if code := undo(first); code != http.StatusNoContent {
		t.Fatalf("Undo status = %d", code)
	}
	if got := read(); got.DecisionLater != nil || got.View.Section != assistantwire.TodoListSectionNeedsYou {
		t.Fatalf("Undo: Later=%+v view=%+v", got.DecisionLater, got.View)
	}
	second := deferRound(at)
	if code := undo(first); code != http.StatusConflict || first.Receipt == second.Receipt {
		t.Fatalf("old Undo = %d, first receipt %q, second %q", code, first.Receipt, second.Receipt)
	}
	now = second.LaterUntil
	if got := read(); got.DecisionLater != nil || got.View.Section != assistantwire.TodoListSectionNeedsYou {
		t.Fatalf("at resurface time: Later=%+v view=%+v", got.DecisionLater, got.View)
	}
	deferRound(at)
	newAt := at.Add(time.Minute)
	env.s.accept.asks["task"].AskedAt = newAt
	env.s.askChanged(t.Context())
	if got := read(); got.DecisionLater != nil || got.View.Section != assistantwire.TodoListSectionNeedsYou {
		t.Fatalf("new ask: Later=%+v view=%+v", got.DecisionLater, got.View)
	}
	if resp := env.do(http.MethodPut, path, `{"round_at":"`+at.Format(time.RFC3339Nano)+`"}`); resp.Code != http.StatusConflict ||
		!strings.Contains(resp.Body.String(), "decision_later_stale") {
		t.Fatalf("old Later was accepted: %d %s", resp.Code, resp.Body)
	}
}
