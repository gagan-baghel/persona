package memorycontrols

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The legacy names predate the saved memory settings document.
const (
	EnvMemoryLab                = "PERSONA_MEMORYLAB"
	EnvQualityReport            = "PERSONA_MEMORYLAB_EVAL"
	EnvTaskOutcomeEvidence      = "PERSONA_MEMORYLAB_TASK_LOOP"
	envPreferenceSourceEvidence = "PERSONA_MEMORYLAB_PREFERENCE_EVIDENCE"
	EnvWeightedLexicalRanking   = "PERSONA_MEMORYLAB_SCORE_V2"
	EnvUniqueProjectAlias       = "PERSONA_MEMORYLAB_PROJECT_ALIAS"
	EnvRepeatMemoryCooldown     = "PERSONA_MEMORYLAB_TURN_FATIGUE"
	envStyleRegressionGate      = "PERSONA_MEMORYLAB_REGRESSION_GATE"
	envBudgetFairness           = "PERSONA_MEMORYLAB_BUDGET_V2"
	envCacheGuard               = "PERSONA_MEMORYLAB_CACHE_GUARD"
	envRegressionPromptVersion  = "PERSONA_MEMORYLAB_REGRESSION_PROMPT_VERSION"
	envRegressionModelVersion   = "PERSONA_MEMORYLAB_REGRESSION_MODEL_VERSION"
)

// LegacyEnv interprets the original memory switches without consulting saved settings.
// Its zero value disables every switch.
type LegacyEnv struct {
	master string
	getenv func(string) string
}

// ParseLegacyEnv reads the master once. Each strategy reads only its own switch,
// and a settings GET uses the same rules for the entire snapshot.
func ParseLegacyEnv(getenv func(string) string) LegacyEnv {
	if getenv == nil {
		return LegacyEnv{}
	}
	return LegacyEnv{master: getenv(EnvMemoryLab), getenv: getenv}
}

func (e LegacyEnv) exact(key string) bool {
	return e.master == "1" && e.getenv(key) == "1"
}

func (e LegacyEnv) QualityReport() bool            { return e.exact(EnvQualityReport) }
func (e LegacyEnv) TaskOutcomeEvidence() bool      { return e.exact(EnvTaskOutcomeEvidence) }
func (e LegacyEnv) PreferenceSourceEvidence() bool { return e.exact(envPreferenceSourceEvidence) }
func (e LegacyEnv) UniqueProjectAlias() bool       { return e.exact(EnvUniqueProjectAlias) }
func (e LegacyEnv) StyleRegressionGate() bool      { return e.exact(envStyleRegressionGate) }
func (e LegacyEnv) BudgetFairness() bool           { return e.exact(envBudgetFairness) }

// RepeatMemoryCooldown accepts whitespace around either "1".
func (e LegacyEnv) RepeatMemoryCooldown() bool {
	return strings.TrimSpace(e.master) == "1" && strings.TrimSpace(e.getenv(EnvRepeatMemoryCooldown)) == "1"
}

// WeightedLexicalRanking accepts the recall spellings on both switches.
func (e LegacyEnv) WeightedLexicalRanking() bool {
	return RecallSwitchOn(e.master) && RecallSwitchOn(e.getenv(EnvWeightedLexicalRanking))
}

// RecallSwitchOn interprets the loose boolean values shared by the recall selectors.
func RecallSwitchOn(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

// Settings returns the legacy values to echo until the owner saves a document.
func (e LegacyEnv) Settings() assistantwire.MemoryQualitySettings {
	return assistantwire.MemoryQualitySettings{
		QualityReport:            e.QualityReport(),
		TaskOutcomeEvidence:      e.TaskOutcomeEvidence(),
		PreferenceSourceEvidence: e.PreferenceSourceEvidence(),
		WeightedLexicalRanking:   e.WeightedLexicalRanking(),
		UniqueProjectAlias:       e.UniqueProjectAlias(),
		RepeatMemoryCooldown:     e.RepeatMemoryCooldown(),
		StyleRegressionGate:      e.StyleRegressionGate(),
		BudgetFairness:           e.BudgetFairness(),
	}
}

// CacheGuard is environment-only and has no saved switch.
func (e LegacyEnv) CacheGuard() bool { return e.exact(envCacheGuard) }

// RegressionVersions identifies the replay environment independently of the gate.
func (e LegacyEnv) RegressionVersions() (assistantwire.MemoryDreamRegressionPromptVersion, assistantwire.MemoryDreamRegressionModelVersion) {
	if e.getenv == nil {
		return "", ""
	}
	return assistantwire.MemoryDreamRegressionPromptVersion(strings.TrimSpace(e.getenv(envRegressionPromptVersion))),
		assistantwire.MemoryDreamRegressionModelVersion(strings.TrimSpace(e.getenv(envRegressionModelVersion)))
}
