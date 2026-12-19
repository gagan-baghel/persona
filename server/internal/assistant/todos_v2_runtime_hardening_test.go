//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"testing"
	"time"
)

func TestTodosV2RuntimeHardeningBypassWhenFlagOff(t *testing.T) {
	ctx := context.Background()
	store := newMemBlockerStore()
	s, _ := newQuietServiceOn(t, store)
	s.superviseTimes = superviseTimings{gather: time.Hour, every: time.Hour, urgent: time.Hour}
	setTodosV2Enabled(t, s, false)

	prURL := "https://github.com/example/off-repo/pull/55"
	task := newMergeTrainTask(t, s, "Off flag task", prURL)
	_ = s.linkTodoAgent(ctx, task.ID, "box", "sess-off", "Off flag task", "/code/app", "claude")
	task = todoNow(s, task.ID)

	// Merge-train conflicts under todos_v2=false must write zero rows to todo_blockers.
	now := time.Now().UTC()
	for i, head := range []string{"off-1", "off-2"} {
		if err := s.applyPRStatus(ctx, task, TodoPRStatus{
			URL:       prURL,
			State:     "open",
			HeadOID:   head,
			Review:    "approved",
			Checks:    "failure",
			Conflicts: true,
			CheckedAt: now.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := store.ListTodoBlockersByTodo(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("todos_v2=false wrote todo_blockers rows: %+v", rows)
	}
}
