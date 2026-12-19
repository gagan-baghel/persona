package parkwatch

import (
	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// ClassifyCommand delegates to the shared command-risk classifier.
func ClassifyCommand(command string) (string, string) {
	return autonomy.ClassifyParkWatchCommand(command)
}

// Words returns the shell words and any parse problem.
func Words(s string) ([][]string, string) { return autonomy.ParkWatchWords(s) }

// Match reports whether value matches the watch's accepted literal pattern.
func Match(pattern, value string) bool { return autonomy.ParkWatchMatch(pattern, value) }

// ConfiguredRisk applies the operator's exact command policy from manager configuration.
func ConfiguredRisk(command string, raw []byte) (string, string) {
	return autonomy.ParkWatchConfiguredRisk(command, raw)
}

// FileRisk reclassifies a command and applies only exact read-only entries from the operator's manager config.
// Missing, unreadable or invalid policy grants nothing, including when a stored watch still says low risk.
func FileRisk(command, path string) (string, string) {
	risk, reason := ClassifyCommand(command)
	if risk != "high" || path == "" {
		return risk, reason
	}
	raw, err := managerconf.ReadFile(path)
	if err != nil {
		return risk, reason
	}
	return ConfiguredRisk(command, raw)
}
