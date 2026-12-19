package prompts

import (
	"os"
	"strings"
	"testing"
)

func TestAgentWaitUnscheduledGolden(t *testing.T) {
	const source = "Wait for a suitable time"
	var out strings.Builder
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		text := RenderAgentWaitUnscheduled(AgentWaitUnscheduled{Lang: lang, Text: source})
		if !strings.HasPrefix(text, source+"\n") || !strings.Contains(text, "task_review parked") {
			t.Fatalf("%s lost the report or scheduling instruction: %s", lang, text)
		}
		out.WriteString("[" + lang + "]\n" + text + "\n")
	}
	const path = "testdata/agent_wait_unscheduled.golden"
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(out.String()), 0644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != string(want) {
		t.Fatal("unscheduled-wait golden differs; UPDATE_GOLDEN=1 and review the diff")
	}
}
