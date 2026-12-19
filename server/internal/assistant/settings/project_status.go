package settings

import "strings"

// IsActiveProjectStatus reports whether a KB project's status keeps it in play, so its bound directories still count
// (merged, ignored, done and paused projects do not).
func IsActiveProjectStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "merged", "ignored", "done", "paused":
		return false
	default:
		return true
	}
}
