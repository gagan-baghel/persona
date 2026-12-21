package memorylab

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func useUnifiedLabControls(t *testing.T, settings *assistantwire.MemoryQualitySettings) {
	t.Helper()
	store := platformtest.NewBase(t).MemStore()
	if settings != nil {
		if err := store.PutSetting(t.Context(), memorycontrols.SettingsKey, *settings); err != nil {
			t.Fatal(err)
		}
	}
	if err := memorycontrols.Load(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memorycontrols.Load(t.Context(), nil) })
}

func TestUnifiedControlsDriveReplayAndTaskOutcomeCollection(t *testing.T) {
	store := useLiveTaskLoop(t)
	useUnifiedLabControls(t, nil)
	if ConfigFromEnv(nil).EvalEnabled() || TaskLoopEnabled(nil) {
		t.Fatal("default controls enabled replay or task collection")
	}

	useUnifiedLabControls(t, &assistantwire.MemoryQualitySettings{QualityReport: true, TaskOutcomeEvidence: true})
	if !ConfigFromEnv(nil).EvalEnabled() || !TaskLoopEnabled(nil) {
		t.Fatal("saved controls did not enable replay and task collection without environment gates")
	}
	at := time.Date(2026, 12, 16, 2, 0, 0, 0, time.UTC)
	entries := []proto.AssistantEntry{{ID: "unified-entry", Text: "private memory text"}}
	if delivered := RecordTaskInjections(nil, "unified-task", "main", entries, at); len(delivered) != 1 {
		t.Fatalf("delivered=%d, want 1", len(delivered))
	}
	RecordTaskOutcome(nil, "unified-task", at.Add(time.Minute), nil)
	report, err := Evaluate(store.ReplayBundle())
	if err != nil {
		t.Fatal(err)
	}
	wire := ProjectEvalReport(report)
	if wire.TotalInjections != 1 || wire.UnlabeledInjections != 1 || wire.OutcomeTasks != 1 || wire.OutcomeSuccessful != 1 ||
		wire.TotalInjectionBytes != int64(len(entries[0].Text)) {
		t.Fatalf("unexpected unified replay report: %+v", wire)
	}

	useUnifiedLabControls(t, &assistantwire.MemoryQualitySettings{})
	legacyOn := func(string) string { return "1" }
	if ConfigFromEnv(legacyOn).EvalEnabled() || TaskLoopEnabled(legacyOn) {
		t.Fatal("explicit all-off controls did not override legacy environment gates")
	}
	RecordTaskInjections(legacyOn, "disabled-task", "main", []proto.AssistantEntry{{ID: "disabled-entry", Text: "x"}}, at)
	RecordTaskOutcome(legacyOn, "disabled-task", at, nil)
	disabled, err := Evaluate(store.ReplayBundle())
	if err != nil {
		t.Fatal(err)
	}
	if ProjectEvalReport(disabled) != wire {
		t.Fatalf("disabled controls changed replay state: before=%+v after=%+v", wire, ProjectEvalReport(disabled))
	}
}
