package parkwatch

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/textfmt"
)

// Evidence prose (including a newly timestamped queue reading) is not a product.
// Keep explicit artifact declarations and stable URL/path/commit references only.
func parkReportArtifact(s string) bool {
	if textfmt.ValidWebURL(s) != "" || strings.HasPrefix(s, "/") {
		return true
	}
	kind, ref, ok := strings.Cut(s, " ")
	if ok && strings.TrimSpace(ref) != "" && slices.Contains([]string{"pr", "commit", "branch", "doc", "build", "url", "file"}, strings.ToLower(kind)) {
		return true
	}
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}

// ReadProgress extracts stable products and an explicit blocker for the
// unchanged-wait comparison. No prose here decides report acceptance.
func ReadProgress(text string, evidence, artifacts []string) (string, []string) {
	var blocker string
	for _, e := range evidence {
		if e = strings.TrimSpace(e); parkReportArtifact(e) {
			artifacts = append(artifacts, e)
		}
	}
	// Prefer the Agent's explicit blocker over the supervisor's review wording.
	// Merely rewriting a review reason must not hide an unchanged queue result.
	for _, field := range []string{"Waiting", "Missing"} {
		found := false
		for _, line := range strings.Split(text, "\n") {
			key, value, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")), ":")
			if ok && strings.EqualFold(strings.TrimSpace(key), field) && strings.TrimSpace(value) != "" {
				blocker = NormalizeBlocker(value)
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- ")), ":")
		if ok && strings.EqualFold(strings.TrimSpace(key), "Artifact") && parkReportArtifact(strings.TrimSpace(value)) {
			artifacts = append(artifacts, strings.TrimSpace(value))
		}
	}

	return blocker, artifacts
}

// ProgressWarning distinguishes event reminders from repeated identical waits.
func ProgressWarning(count int, reminder bool) string {
	if reminder {
		return fmt.Sprintf("; No progress: %d consecutive identical results; change approach recommended. External event wait: reminder only, no hard re-park limit.", count)
	}
	return fmt.Sprintf("; No progress: %d consecutive identical results; change approach recommended. This task_review parked reason must differ from the previous reason. Agent turns do not reset this count.", count)
}
