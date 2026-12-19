package prompts

import (
	"strings"
	"testing"
)

// The messages say what the hub saw: how long, how many calls, how many were waits, and what it kept doing.
func TestNoProgressRendered(t *testing.T) {
	e := SuperviseEntry{ID: "todo_1", Title: "等发版", Kind: "no_progress", Minutes: 45, Calls: 24, Waits: 23, Detail: "在等 CI; 在等待"}
	if got := RenderSupervise(Supervise{Entries: []SuperviseEntry{e}}); !strings.Contains(got, "45 分钟没有真实进展") ||
		!strings.Contains(got, "24 次工具调用里有 23 次") || !strings.Contains(got, "（在等 CI; 在等待）") {
		t.Fatalf("supervise:\n%s", got)
	}
	if got := RenderWorkerSupervise([]SuperviseEntry{e}); !strings.Contains(got, "no real progress for 45 minutes") ||
		!strings.Contains(got, "23 of the 24 tool calls") {
		t.Fatalf("worker supervise:\n%s", got)
	}
}
