package workspace

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/conflict"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestDecisionGroupsKeepEachTasksRoundInGroupOrder(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 123, time.UTC)
	asks := map[wireids.TodoID]assistantwire.TodoDecisionAsk{
		"a": {AskedAt: at, Summary: "Approve the draft?"},
		"b": {AskedAt: at.Add(time.Nanosecond), Summary: "Publish the update?"},
	}
	grouped := assistantwire.TodoDecisionGroupsResponse{
		TotalPending: 2,
		Groups:       []assistantwire.TodoDecisionGroup{{Key: "release", Count: 2, TodoIds: []wireids.TodoID{"b", "a"}}},
	}
	got := DecisionGroups(grouped, asks)
	items := got.Groups[0].Items
	if len(items) != 2 || items[0].TaskID != "b" || items[0].AskID != "todo:decision@2026-01-01T00:00:00.000000124Z" ||
		items[0].Ask.Summary != asks["b"].Summary || items[1].TaskID != "a" || !items[1].AskedAt.Equal(at) {
		t.Fatalf("decision rounds = %+v", got)
	}
}

func TestWriteConflictsMatchEitherSideAndEncodeAnEmptyList(t *testing.T) {
	pairs := []conflict.PairConflict{{TodoA: "a", TodoB: "b"}, {TodoA: "a", TodoB: "c"}, {TodoA: "b", TodoB: "c"}}
	got := WriteConflicts(" b ", pairs).Conflicts
	if len(got) != 2 || got[0].TaskA != "a" || got[0].TaskB != "b" || got[1].TaskA != "b" || got[1].TaskB != "c" {
		t.Fatalf("conflicts for b = %+v", got)
	}
	if data, err := json.Marshal(WriteConflicts("d", pairs)); err != nil || string(data) != `{"conflicts":[]}` {
		t.Fatalf("conflicts for d = %s, %v", data, err)
	}
}
