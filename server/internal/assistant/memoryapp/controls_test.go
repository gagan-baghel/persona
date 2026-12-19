package memoryapp

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func useUnifiedBudgetControls(t *testing.T, settings assistantwire.MemoryQualitySettings) {
	t.Helper()
	store := platformtest.NewBase(t).MemStore()
	if err := store.PutSetting(t.Context(), memorycontrols.SettingsKey, settings); err != nil {
		t.Fatal(err)
	}
	if err := memorycontrols.Load(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memorycontrols.Load(t.Context(), nil) })
}

func TestUnifiedBudgetFairnessControlsSelection(t *testing.T) {
	entries := []proto.AssistantEntry{
		{ID: "qa-old", Text: "a"},
		{ID: "qa-middle", Text: "bb"},
		{ID: "qa-large", Text: strings.Repeat("界", 40)},
	}
	budget := len("- a\n- bb")
	useUnifiedBudgetControls(t, assistantwire.MemoryQualitySettings{BudgetFairness: true})
	got := MostImportantWithin(entries, budget)
	if ids := EntryIDs(got); !reflect.DeepEqual(ids, []string{"qa-old", "qa-middle"}) {
		t.Fatalf("unified budget ids=%v", ids)
	}

	enableBudgetV2(t)
	useUnifiedBudgetControls(t, assistantwire.MemoryQualitySettings{})
	got = MostImportantWithin(entries, budget)
	want := mostImportantWithinContiguous(entries, budget)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("explicit off did not restore contiguous budget: got=%v want=%v", EntryIDs(got), EntryIDs(want))
	}
}
