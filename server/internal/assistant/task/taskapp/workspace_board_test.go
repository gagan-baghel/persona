package taskapp_test

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestWorkspaceBoardProgressUsesOnlyUnreleasedLinks(t *testing.T) {
	created := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	activity, updated := created.Add(time.Hour), created.Add(2*time.Hour)
	f := projection.Facts{
		CreatedAt: created, UpdatedAt: updated,
		Agents: []projection.Agent{
			{MachineID: "a", SessionID: "work"},
			{MachineID: "b", SessionID: "work", ReleasedAt: &created},
		},
		Sessions: []proto.Session{
			{MachineID: "a", SessionID: "work", LastText: "Running tests", ActivityAt: &activity, UpdatedAt: updated},
			{MachineID: "b", SessionID: "work", Activity: "Other work", UpdatedAt: updated},
		},
	}
	if got := taskapp.WorkspaceBoardProgressAt(&f, time.Time{}, true); !got.Equal(activity) {
		t.Fatalf("progress = %v, want linked activity %v", got, activity)
	}
	f.Sessions[0].LastText = " "
	for _, tc := range []struct {
		reported time.Time
		notes    bool
		want     time.Time
	}{
		{activity, true, activity},
		{time.Time{}, true, updated},
		{time.Time{}, false, created},
	} {
		if got := taskapp.WorkspaceBoardProgressAt(&f, tc.reported, tc.notes); !got.Equal(tc.want) {
			t.Errorf("report %v, responsible notes %t: got %v, want %v", tc.reported, tc.notes, got, tc.want)
		}
	}
}
