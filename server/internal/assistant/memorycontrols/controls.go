package memorycontrols

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// SettingsKey is the assistant settings document holding the complete memory control snapshot.
const SettingsKey = "assistant.memory_quality"

// Store is the settings persistence the controls need.
type Store interface {
	Setting(context.Context, string, any) (bool, error)
	PutSetting(context.Context, string, any) error
}

var controls struct {
	sync.Mutex
	current atomic.Pointer[assistantwire.MemoryQualitySettings]
}

// Load replaces the process-local override with the saved document. A missing document restores legacy environment
// behavior. The atomic publication makes every strategy observe a complete settings snapshot.
func Load(ctx context.Context, store Store) error {
	controls.Lock()
	defer controls.Unlock()
	return loadLocked(ctx, store)
}

func loadLocked(ctx context.Context, store Store) error {
	if store == nil {
		controls.current.Store(nil)
		return nil
	}
	var settings assistantwire.MemoryQualitySettings
	found, err := store.Setting(ctx, SettingsKey, &settings)
	if err != nil {
		return err
	}
	if !found {
		controls.current.Store(nil)
		return nil
	}
	controls.current.Store(&settings)
	return nil
}

func save(ctx context.Context, store Store, settings assistantwire.MemoryQualitySettings) error {
	controls.Lock()
	defer controls.Unlock()
	if store == nil {
		return errUnavailable
	}
	if err := store.PutSetting(ctx, SettingsKey, settings); err != nil {
		return err
	}
	controls.current.Store(&settings)
	return nil
}

func enabled(legacy bool, choose func(assistantwire.MemoryQualitySettings) bool) bool {
	if settings := controls.current.Load(); settings != nil {
		return choose(*settings)
	}
	return legacy
}

// QualityReportEnabled resolves the replay-report switch.
func QualityReportEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.QualityReport })
}

// TaskOutcomeEvidenceEnabled resolves the task outcome and lesson evidence switch.
func TaskOutcomeEvidenceEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.TaskOutcomeEvidence })
}

// PreferenceSourceEvidenceEnabled resolves the original-message evidence switch.
func PreferenceSourceEvidenceEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.PreferenceSourceEvidence })
}

// WeightedLexicalRankingEnabled resolves the weighted lexical ranking switch.
func WeightedLexicalRankingEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.WeightedLexicalRanking })
}

// UniqueProjectAliasEnabled resolves the exact, unique project alias switch.
func UniqueProjectAliasEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.UniqueProjectAlias })
}

// RepeatMemoryCooldownEnabled resolves the cross-turn repeat cooldown switch.
func RepeatMemoryCooldownEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.RepeatMemoryCooldown })
}

// StyleRegressionGateEnabled resolves the style approval replay gate switch.
func StyleRegressionGateEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.StyleRegressionGate })
}

// BudgetFairnessEnabled resolves the rendered-budget accounting and fairness switch.
func BudgetFairnessEnabled(legacy bool) bool {
	return enabled(legacy, func(s assistantwire.MemoryQualitySettings) bool { return s.BudgetFairness })
}
