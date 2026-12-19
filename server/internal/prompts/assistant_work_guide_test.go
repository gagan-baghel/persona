package prompts

import (
	"strings"
	"testing"
)

func TestWorkGuideStaticInstructions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		md    string
		guide bool
		space bool
	}{
		{"guided", RenderAssistantClaudeMD(AssistantClaudeMD{WorkGuide: true}), true, false},
		{"model-led", RenderAssistantClaudeMD(AssistantClaudeMD{WorkGuide: true, ModelLed: true}), true, false},
		{"space", RenderAssistantSpaceClaudeMD(AssistantSpaceClaudeMD{WorkGuide: true}), true, true},
		{"full", RenderAssistantClaudeMD(AssistantClaudeMD{FullViewGuide: true}), false, false},
		{"space-without-guide", RenderAssistantSpaceClaudeMD(AssistantSpaceClaudeMD{}), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readGuidance := "use the snapshot or eager read tools directly"
			if tc.space {
				readGuidance = "call the read tools directly"
				if strings.Contains(tc.md, "use the snapshot") {
					t.Error("space instructions claim Agents or computers are in the snapshot")
				}
			}
			for _, want := range []string{
				"task and to-do lists or details", "Agent status or transcripts", "computer availability",
				readGuidance,
				"Never use `agent_send` for status", "Reuse the live Agent with `agent_send`",
				"Require owner confirmation before outward or production writes, deletion, or spending",
			} {
				if !strings.Contains(tc.md, want) {
					t.Errorf("static instructions lack %q", want)
				}
			}
			if !tc.guide {
				if strings.Contains(tc.md, "persona-work") {
					t.Error("full instructions mention the unavailable skill")
				}
				return
			}
			triggers := []string{"Skip `persona-work` for these reads", "issue/PR links"}
			if tc.space {
				triggers = append(triggers, "before delegation (`task_plan`), recording a review (`task_review`)",
					"repository bindings", "organizing conversations", "multi-step to-do edits", "granted scheduled round")
			} else {
				triggers = append(triggers, "Call exposed `task_plan` directly from its schema for routine single tasks",
					"Use `persona-work` as needed", "multi-step work, splits, continuations", "cross-repo work, containers",
					"repo bindings", "reviews or chat/Agent organization", "Granted rounds use inline plans")
				if strings.Contains(tc.md, "Read `persona-work` before delegation") {
					t.Error("routine delegation still requires a skill read")
				}
			}
			for _, want := range triggers {
				if !strings.Contains(tc.md, want) {
					t.Errorf("skill trigger lacks %q", want)
				}
			}
		})
	}
}
