package memrecall

import (
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func useUnifiedRecallControls(t *testing.T, settings assistantwire.MemoryQualitySettings) {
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

func TestUnifiedWeightedLexicalRankingControlsSelection(t *testing.T) {
	t.Setenv(EnvMemoryLab, "")
	t.Setenv(EnvRecallScoreV2, "")
	useUnifiedRecallControls(t, assistantwire.MemoryQualitySettings{WeightedLexicalRanking: true})
	got := SelectRecallWithMode(false, weightedOrderFixture(), "cobalt", "", "", nil, "", 4096, nil)
	want := []string{"exact-tag", "partial-tag", "category", "body"}
	if ids := selectedRawIDs(got); !slices.Equal(ids, want) {
		t.Fatalf("unified ranking ids=%v, want %v", ids, want)
	}

	t.Setenv(EnvMemoryLab, "1")
	t.Setenv(EnvRecallScoreV2, "1")
	useUnifiedRecallControls(t, assistantwire.MemoryQualitySettings{})
	entries := weightedOrderFixture()
	got = SelectRecallWithMode(false, entries, "cobalt", "", "", nil, "", 4096, nil)
	legacy := SelectRecallLegacy(entries, "cobalt", "", "", nil, "", 4096, nil)
	if !reflect.DeepEqual(got, legacy) {
		t.Fatalf("explicit off did not restore legacy ranking: got=%+v want=%+v", got, legacy)
	}
}

func TestUnifiedProjectAliasControlsResolution(t *testing.T) {
	catalog := []KnownProject{
		NewKnownProject("proj-alpha", "Alpha Platform", "ab"),
		NewKnownProject("proj-beta", "Beta Console", "beta-ui"),
	}
	useUnifiedRecallControls(t, assistantwire.MemoryQualitySettings{UniqueProjectAlias: true})
	ctx := NewProjectContext(nil, "ab", "", catalog)
	slug, name := ResolveProjectWithContext("", false, "", "", ctx)
	if slug != "proj-alpha" || name != "Alpha Platform" {
		t.Fatalf("unified alias resolution=(%q, %q)", slug, name)
	}

	t.Setenv(EnvMemoryLab, "1")
	t.Setenv(memorycontrols.EnvUniqueProjectAlias, "1")
	useUnifiedRecallControls(t, assistantwire.MemoryQualitySettings{})
	slug, name = ResolveProjectWithContext("", false, "", "", ctx)
	if slug != "" || name != "" {
		t.Fatalf("explicit off retained exact alias resolution=(%q, %q)", slug, name)
	}
}

func TestUnifiedRepeatCooldownControlsTurnSelection(t *testing.T) {
	useUnifiedRecallControls(t, assistantwire.MemoryQualitySettings{RepeatMemoryCooldown: true})
	ledger := NewTurnRecallLedger(4)
	if !injectFatigueEntry(ledger, "unified-cooldown", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
		t.Fatal("first injection was suppressed")
	}
	if injectFatigueEntry(ledger, "unified-cooldown", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
		t.Fatal("the unified cooldown did not suppress the repeated entry")
	}

	t.Setenv(EnvMemoryLab, "1")
	t.Setenv(memorycontrols.EnvRepeatMemoryCooldown, "1")
	useUnifiedRecallControls(t, assistantwire.MemoryQualitySettings{})
	ledger = NewTurnRecallLedger(4)
	for turn := 1; turn <= 2; turn++ {
		if !injectFatigueEntry(ledger, "unified-cooldown-off", "status update", "/work/alpha", "memory-extension:backup", "verify backup checksum") {
			t.Fatalf("explicit off suppressed legacy turn %d", turn)
		}
	}
}
