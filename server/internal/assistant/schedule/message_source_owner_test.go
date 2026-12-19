package schedule

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A scheduled run's message source says whether the owner subscribed to it, so a reader can tell an owner routine,
// follow-up or watch from a dashboard refresh, a supervised to-do, a workout report or an internal task without
// re-deriving the rule. It reuses Task.OwnerSubscribed, so the two never disagree.
func TestTaskMessageSourceOwnerSubscribed(t *testing.T) {
	for _, tc := range []struct {
		name string
		task Task
		want bool
	}{
		{"owner routine", Task{ID: "t_routine", Title: "Morning digest", Repeat: RepeatDaily, CreatedBy: "assistant"}, true},
		{"owner follow-up", Task{ID: "t_followup", Title: "Check the build", Repeat: RepeatOnce, CreatedBy: "assistant"}, true},
		{"owner watch", Task{ID: "t_watch", Title: "PR state", Repeat: RepeatInterval, CreatedBy: "assistant"}, true},
		{"dashboard refresh", Task{ID: "t_page", Title: "Dashboard", Repeat: RepeatDaily, PageID: "page_1", CreatedBy: "assistant"}, false},
		{"supervised to-do progress", Task{ID: "t_todo", Title: "Progress", Repeat: RepeatInterval, TodoID: "todo_1", CreatedBy: "assistant"}, false},
		{"device workout report", Task{ID: "t_workout", Title: "Workout", Repeat: RepeatOnce, WorkoutID: "wk_1", CreatedBy: "assistant"}, false},
		{"internal background task", Task{ID: "t_internal", Title: "Inbox sweep", Repeat: RepeatInterval, Internal: true, CreatedBy: "assistant"}, false},
		{"routine created by a device", Task{ID: "t_device", Title: "Sync", Repeat: RepeatDaily, CreatedBy: "device"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := TaskMessageSource(tc.task)
			if source == nil {
				t.Fatal("TaskMessageSource returned nil")
			}
			if source.OwnerSubscribed != tc.want {
				t.Fatalf("OwnerSubscribed = %v, want %v", source.OwnerSubscribed, tc.want)
			}
			if want := tc.task.OwnerSubscribed(); source.OwnerSubscribed != want {
				t.Fatalf("OwnerSubscribed = %v but Task.OwnerSubscribed() = %v", source.OwnerSubscribed, want)
			}
			if source.OwnerQuoted {
				t.Fatal("a scheduled run never carries the owner's quote")
			}
			if source.Kind != proto.SourcePatrol && source.Kind != proto.SourceFollowup {
				t.Fatalf("kind = %q, want a scheduled kind", source.Kind)
			}
		})
	}
}

// The kind still follows the task: a one-off is a follow-up, anything repeating a patrol.
func TestTaskMessageSourceKindUnchanged(t *testing.T) {
	if got := TaskMessageSource(Task{Repeat: RepeatOnce}).Kind; got != proto.SourceFollowup {
		t.Fatalf("one-off kind = %q, want %q", got, proto.SourceFollowup)
	}
	if got := TaskMessageSource(Task{Repeat: RepeatDaily}).Kind; got != proto.SourcePatrol {
		t.Fatalf("daily kind = %q, want %q", got, proto.SourcePatrol)
	}
}
