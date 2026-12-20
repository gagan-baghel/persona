package taskapp

import (
	"strings"
	"testing"
)

func TestSupersededClosedPRGuidance(t *testing.T) {
	msg := SupersededClosedPRGuidance("todo_x", "https://github.com/o/r/pull/2")
	for _, want := range []string{"todo_x", "pull/2", "todo_repository_links_add", "reference"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("guidance %q missing %q", msg, want)
		}
	}
}
