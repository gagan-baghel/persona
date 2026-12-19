package todohandoff

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

func TestHandoffRecordRoundTrip(t *testing.T) {
	want := assistantwire.TodoContextHandoff{
		ID: "handoff_fixture", OperationID: "operation", TodoID: "todo",
		SourceMachine: "source", SourceSession: "session", TargetMachine: "target", TargetSession: "successor",
		TodoHandoffMetadata: assistantwire.TodoHandoffMetadata{
			SourceModel: "initial-model", SourceTier: "fast", TargetModel: "next-model", TargetTier: "review",
			Budget: &assistantwire.TodoHandoffBudget{LimitTokens: 16000, KeptTokens: 3000, OmittedItems: 6},
		},
		SourceRanges:   []assistantwire.HandoffSourceRange{{MachineID: "source", SessionID: "session", FromSeq: 4, ToSeq: 9, ItemCount: 6, Omitted: true}},
		DiffRef:        &assistantwire.HandoffDiffRef{Scope: "uncommitted", BaseRef: "HEAD", FileCount: 1},
		MissingSources: []assistantwire.HandoffGap{{Source: "transcript", Reason: "earlier history unavailable"}},
	}
	got := todoContextHandoffFromRow(todoContextHandoffToRow(want))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip got %#v, want %#v", got, want)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["source_model"]) != `"initial-model"` || string(fields["target_tier"]) != `"review"` || fields["budget"] == nil {
		t.Fatalf("compact metadata must stay at the top level: %s", data)
	}
	for key, value := range map[string]string{
		"source_machine": `"source"`, "source_session": `"session"`,
		"target_machine": `"target"`, "target_session": `"successor"`,
	} {
		if string(fields[key]) != value {
			t.Errorf("%s = %s, want %s", key, fields[key], value)
		}
	}
}

func TestLegacyHandoffRecordWithoutCompactMetadata(t *testing.T) {
	got := todoContextHandoffFromRow(db.TodoContextHandoffRow{
		ID: "handoff_fixture", SourceRanges: json.RawMessage(`null`), MissingSources: json.RawMessage(`null`),
	})
	if got.SourceRanges == nil || got.MissingSources == nil || got.Budget != nil || got.TargetTier != "" {
		t.Fatalf("legacy record lost empty arrays or invented compact metadata: %#v", got)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"source_machine", "source_session", "target_machine", "target_session"} {
		if _, ok := fields[key]; ok {
			t.Errorf("empty %s must stay omitted: %s", key, encoded)
		}
	}
}
