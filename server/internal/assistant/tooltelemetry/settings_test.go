package tooltelemetry

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/toolfold"
)

// The persona_settings report is the one Settings opens on: Main's own budget, loading states and recommendations,
// not the read-only all-scenes aggregate (#30305), which has neither a budget nor a recommendation.
func TestWeeklyUsageForSettingsReportsTheEditableMainScene(t *testing.T) {
	store := testDatabase(t)
	c := New("owner", func() Database { return store }, t.Errorf)
	now := time.Now()
	for range 6 {
		c.Record(assistantwire.CapabilityTool, "inbox_move", toolfold.SceneMain, true, false, 0, now)
	}
	for range 3 {
		c.Record(assistantwire.CapabilityTool, "inbox_move", toolfold.SceneLeader, false, false, 0, now)
	}
	c.flush(true)
	catalog, sensitivity := testCapabilityCatalog()
	raw, err := c.WeeklyUsageForSettings(t.Context(), func() Catalog { return catalog }, sensitivity)
	if err != nil {
		t.Fatal(err)
	}
	var usage assistantwire.CapabilityUsage
	if err := json.Unmarshal([]byte(raw), &usage); err != nil {
		t.Fatal(err)
	}
	if usage.Window != "7d" || usage.Scene != "main" || usage.LoadingScene != "main" || usage.EagerContextBytes == 0 ||
		usage.RecommendedBudgetBytes != toolfold.SceneBudget(toolfold.SceneMain) || usage.Totals.CallsTotal != 6 {
		t.Fatalf("settings report = %+v, want Main's seven days with its budget and only its calls", usage)
	}
	item := func(name string) assistantwire.CapabilityUsageEntry {
		t.Helper()
		i := slices.IndexFunc(usage.Items, func(item assistantwire.CapabilityUsageEntry) bool {
			return item.Kind == assistantwire.CapabilityTool && item.Name == name
		})
		if i < 0 {
			t.Fatalf("%s is missing from the settings report: %+v", name, usage.Items)
		}
		return usage.Items[i]
	}
	if move := item("inbox_move"); move.CallsTotal != 6 || move.EffectiveState != assistantwire.CapabilityStateFolded ||
		move.Recommendation != assistantwire.CapabilityRecommendPin {
		t.Fatalf("frequently folded tool = %+v, want Main's folded state and a pin recommendation", move)
	}
	if unused := item("ask_user"); unused.CallsTotal != 0 || unused.EffectiveState != assistantwire.CapabilityStateEager ||
		unused.Recommendation != assistantwire.CapabilityRecommendFold {
		t.Fatalf("unused eager tool = %+v, want a fold recommendation", unused)
	}
	for _, row := range usage.Items {
		if row.EffectiveState == assistantwire.CapabilityStateAggregate || row.DefaultState == assistantwire.CapabilityStateAggregate {
			t.Fatalf("settings report carries an aggregate row: %+v", row)
		}
	}
}
