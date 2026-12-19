package memorylab

import "github.com/nwverse/persona/server/internal/assistant/memorycontrols"

const (
	// EnvMemoryLab is the master switch for all memorylab experiments.
	EnvMemoryLab = memorycontrols.EnvMemoryLab
	// EnvMemoryLabEval is the switch for the memory quality replay report.
	EnvMemoryLabEval = memorycontrols.EnvQualityReport
)

// Config holds the legacy replay opt-in. Its zero value leaves the experiment off.
type Config struct {
	eval bool
}

// ConfigFromEnv captures the legacy gates without consulting saved settings.
func ConfigFromEnv(getenv func(string) string) Config {
	return Config{eval: memorycontrols.ParseLegacyEnv(getenv).QualityReport()}
}

// EvalEnabled resolves the saved owner control, or both legacy gates when no control document is saved.
func (c Config) EvalEnabled() bool {
	return memorycontrols.QualityReportEnabled(c.eval)
}
