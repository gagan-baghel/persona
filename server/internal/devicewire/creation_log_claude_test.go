package devicewire

import (
	"fmt"
	"strings"
	"testing"
)

// The Claude signed-out start code is a static allowlisted creation reason: it survives classification and is
// emitted in the bounded diagnostic log, while an unlisted code still falls back to runtime_error.
func TestClassifyCreationFailureCodeAllowsClaudeNotLoggedIn(t *testing.T) {
	if got := ClassifyCreationFailureCode("claude_not_logged_in", false, false, false); got != "claude_not_logged_in" {
		t.Fatalf("claude_not_logged_in classified as %q, want allowlisted passthrough", got)
	}
	if got := ClassifyCreationFailureCode("some_future_raw_code", false, false, false); got != "runtime_error" {
		t.Fatalf("unlisted code classified as %q, want runtime_error", got)
	}

	var lines []string
	logf := func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	ShareCreationLogWithReason(logf, "10000000-0000-4000-8000-000000000001", "node_notify", "send_error", "claude_not_logged_in")
	if len(lines) != 1 || !strings.Contains(lines[0], `"reason":"claude_not_logged_in"`) {
		t.Fatalf("allowlisted reason not emitted exactly once: %v", lines)
	}
}
