package gates

import (
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/todo/topology"
	"github.com/nwverse/persona/server/internal/db"
)

func TestTodoBlockersEngineSharedActiveAggregation(t *testing.T) {
	active := []db.TodoBlockerRow{
		{ID: "b1", TodoID: "t3", Kind: topology.PRMerged, TargetRef: "pr/1", State: db.TodoBlockerStateActive},
		{ID: "b2", TodoID: "t1", Kind: topology.PRMerged, TargetRef: "pr/1", State: db.TodoBlockerStateActive},
		{ID: "b3", TodoID: "t2", Kind: topology.PRMerged, TargetRef: "pr/1", State: db.TodoBlockerStateActive},
		{ID: "b4", TodoID: "t2", Kind: topology.ManualWait, TargetRef: "pr/1", State: db.TodoBlockerStateActive},
		{ID: "b5", TodoID: "t9", Kind: topology.TodoDone, TargetRef: "solo", State: db.TodoBlockerStateActive},
		{ID: "b6", TodoID: "t8", Kind: topology.TodoDone, TargetRef: "solo", State: db.TodoBlockerStateSatisfied},
		{ID: "b7", TodoID: "t2", Kind: topology.TodoDone, TargetRef: "dep_b", State: db.TodoBlockerStateActive},
		{ID: "b8", TodoID: "t1", Kind: topology.TodoDone, TargetRef: "dep_b", State: db.TodoBlockerStateActive},
		{ID: "b9", TodoID: "t2", Kind: topology.TodoDone, TargetRef: "dep_a", State: db.TodoBlockerStateActive},
		{ID: "b10", TodoID: "t1", Kind: topology.TodoDone, TargetRef: "dep_a", State: db.TodoBlockerStateActive},
	}

	got := SharedBlockers(active)
	if len(got) != 3 {
		t.Fatalf("expected 3 shared groups, got %+v", got)
	}
	if got[0].TargetRef != "pr/1" || got[0].Count != 3 || !reflect.DeepEqual(got[0].TodoIDs, []string{"t1", "t2", "t3"}) {
		t.Fatalf("group[0] mismatch: %+v", got[0])
	}
	if got[1].TargetRef != "dep_a" || got[1].Count != 2 {
		t.Fatalf("group[1] mismatch: %+v", got[1])
	}
	if got[2].TargetRef != "dep_b" || got[2].Count != 2 {
		t.Fatalf("group[2] mismatch: %+v", got[2])
	}
}
