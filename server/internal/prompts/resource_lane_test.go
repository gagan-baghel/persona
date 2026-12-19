package prompts

import (
	"strings"
	"testing"
)

func TestResourceLaneNoticeGolden(t *testing.T) {
	var out strings.Builder
	for _, event := range []struct{ kind, reason string }{
		{"wake", ""}, {"timeout", "reservation_timeout"}, {"reclaim", "process_exited"}, {"preempt", ""},
	} {
		text := RenderResourceLaneNotice(event.kind, "staging:example", "lease-id", event.reason, "2026-01-01T00:01:30Z")
		out.WriteString(text + "\n")
	}
	checkDirectGolden(t, "resource_lane", out.String())
}
