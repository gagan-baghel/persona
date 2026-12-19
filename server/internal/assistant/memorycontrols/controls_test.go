package memorycontrols

import (
	"context"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func useControls(t *testing.T, settings *assistantwire.MemoryQualitySettings) {
	t.Helper()
	store := platformtest.NewBase(t).MemStore()
	if settings != nil {
		if err := store.PutSetting(t.Context(), SettingsKey, *settings); err != nil {
			t.Fatal(err)
		}
	}
	if err := Load(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := Load(context.Background(), nil); err != nil {
			t.Errorf("reset controls: %v", err)
		}
	})
}

func TestEveryControlOverridesLegacyAndTurnsOffImmediately(t *testing.T) {
	tests := []struct {
		name    string
		resolve func(bool) bool
		set     func(*assistantwire.MemoryQualitySettings, bool)
	}{
		{"quality report", QualityReportEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.QualityReport = v }},
		{"task outcome evidence", TaskOutcomeEvidenceEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.TaskOutcomeEvidence = v }},
		{"preference source evidence", PreferenceSourceEvidenceEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.PreferenceSourceEvidence = v }},
		{"weighted lexical ranking", WeightedLexicalRankingEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.WeightedLexicalRanking = v }},
		{"unique project alias", UniqueProjectAliasEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.UniqueProjectAlias = v }},
		{"repeat memory cooldown", RepeatMemoryCooldownEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.RepeatMemoryCooldown = v }},
		{"style regression gate", StyleRegressionGateEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.StyleRegressionGate = v }},
		{"budget fairness", BudgetFairnessEnabled, func(s *assistantwire.MemoryQualitySettings, v bool) { s.BudgetFairness = v }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useControls(t, nil)
			if test.resolve(false) || !test.resolve(true) {
				t.Fatal("a missing settings document did not preserve legacy behavior")
			}
			settings := assistantwire.MemoryQualitySettings{}
			test.set(&settings, true)
			useControls(t, &settings)
			if !test.resolve(false) {
				t.Fatal("the saved switch did not enable the strategy without legacy gates")
			}
			settings = assistantwire.MemoryQualitySettings{}
			useControls(t, &settings)
			if test.resolve(true) {
				t.Fatal("an explicit false did not immediately disable a legacy-enabled strategy")
			}
		})
	}
}

func TestConcurrentControlReadsAndWrites(t *testing.T) {
	store := platformtest.NewBase(t).MemStore()
	useControls(t, &assistantwire.MemoryQualitySettings{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				_ = QualityReportEnabled(false)
				_ = TaskOutcomeEvidenceEnabled(false)
				_ = PreferenceSourceEvidenceEnabled(false)
				_ = WeightedLexicalRankingEnabled(false)
				_ = UniqueProjectAliasEnabled(false)
				_ = RepeatMemoryCooldownEnabled(false)
				_ = StyleRegressionGateEnabled(false)
				_ = BudgetFairnessEnabled(false)
			}
		}()
	}
	for i := range 200 {
		settings := assistantwire.MemoryQualitySettings{QualityReport: i%2 == 0, BudgetFairness: i%2 == 0}
		if err := save(t.Context(), store, settings); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}
