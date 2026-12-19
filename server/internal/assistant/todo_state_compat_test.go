//go:build !assistant_shard || assistant_todo

package assistant

import (
	"encoding/json"
	"testing"
)

func TestTodoStartFailureSurvivesTodosV2Rollback(t *testing.T) {
	ctx := t.Context()
	d := todoTestDB(t)
	e := newTodoEnv(t, d)
	for _, enabled := range []bool{false, true} {
		setProjectionUnifySettings(t, e.s, enabled, nil, nil)
		task, err := e.s.createTaskTodo(ctx, "Start the task", "", "assistant", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := e.s.failTodo(ctx, task.ID, "Could not start the agent"); err != nil {
			t.Fatal(err)
		}
		failed, err := d.ReadTodoState(ctx, task.ID)
		if err != nil || failed.State.Lifecycle != "open" || failed.State.ExecutionState != "start_failed" {
			t.Fatalf("todos_v2=%t: failed start = %+v, %v", enabled, failed.State, err)
		}
		path := "/api/v1/todos/" + task.ID
		assertLegacy := func() {
			t.Helper()
			var result struct{ Todo Todo }
			err := json.Unmarshal(e.must("GET", path, "").Body.Bytes(), &result)
			if err != nil || result.Todo.DoneAt == nil || failed.Legacy.DoneAt == nil ||
				!result.Todo.DoneAt.Equal(*failed.Legacy.DoneAt) || result.Todo.StartError != "Could not start the agent" {
				t.Fatalf("v1 detail lost its launch failure: %+v, %v", result.Todo, err)
			}
		}
		assertLegacy()
		setProjectionUnifySettings(t, e.s, false, nil, nil)
		assertLegacy()

		e.must("PATCH", path, `{"done":true}`)
		closed, err := d.ReadTodoState(ctx, task.ID)
		if err != nil || closed.State.Lifecycle != "closed" || closed.State.CloseReason != "user_done" ||
			closed.State.ExecutionState != "idle" || closed.Legacy.StartError != "" {
			t.Fatalf("completion after rollback = %+v, %v", closed, err)
		}
	}
}
