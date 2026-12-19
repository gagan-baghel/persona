package tray

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// TestTaskSlotsIncludeSupervisedRunningTask is the slot-level half of #28499: without the membership rule the task
// never gets a fallback slot in the leader's conversation. The predicate itself is pinned by
// cards_conversation_test.go (merged via #28503); these cases pin the slot and full Sort path end to end.
func TestTaskSlotsIncludeSupervisedRunningTask(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	task := &todo{
		ID:        "t-run",
		Title:     "Running supervised work",
		Origin:    "main-chat",
		CreatedAt: now.Add(-time.Hour),
		UpdatedAt: now,
		Agents:    []assistantwire.TrayAgent{{MachineID: "mac", SessionID: "w-run"}},
		Supervision: &assistantwire.TraySupervision{
			Supervisor: "leader-chat",
			State:      reviewPending,
		},
	}
	byID := map[wireids.TodoID]*todo{task.ID: task}
	slots := taskSlots("leader-chat", nil, nil, nil, []*todo{task}, byID, false)
	if len(slots) != 1 || slots[0].id != "task:t-run" {
		t.Fatalf("leader slots = %+v, want the single task:t-run fallback", slots)
	}

	mainSlots := taskSlots("main-chat", nil, nil, nil, []*todo{task}, byID, false)
	if len(mainSlots) != 1 || mainSlots[0].id != "task:t-run" {
		t.Fatalf("origin main slots = %+v, want task:t-run", mainSlots)
	}
}

// TestTrayListsSupervisedRunningTaskInProgress drives the full Sort path: the handed-over working task must count in
// the leader conversation's In progress entry.
func TestTrayListsSupervisedRunningTaskInProgress(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	in := assistantwire.TrayInput{
		Conversation: "leader-chat",
		Main:         "main-chat",
		Now:          now,
		Todos: []assistantwire.TrayTodo{{
			ID:        "t-run",
			Title:     "Running supervised work",
			Origin:    "main-chat",
			CreatedAt: now.Add(-time.Hour),
			UpdatedAt: now,
			Agents:    []assistantwire.TrayAgent{{MachineID: "mac", SessionID: "w-run"}},
			Supervision: &assistantwire.TraySupervision{
				Supervisor: "leader-chat",
				State:      reviewPending,
			},
		}},
		Sessions: []proto.Session{{
			MachineID: "mac", SessionID: "w-run", State: "working", Status: "working",
			UpdatedAt: now, StateSince: now.Add(-time.Minute),
		}},
	}
	got := Sort(in, time.UTC)
	if got.Running == nil || got.Running.N < 1 {
		t.Fatalf("leader running entry = %+v, want at least one row for the supervised task", got.Running)
	}
	found := false
	for _, row := range got.Running.Rows {
		if row.Key == "task:t-run" {
			found = true
		}
	}
	if !found {
		t.Fatalf("leader running rows %+v do not include task:t-run", got.Running.Rows)
	}
}
