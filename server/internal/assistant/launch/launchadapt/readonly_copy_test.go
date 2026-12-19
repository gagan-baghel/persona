package launchadapt

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestReadonlyRefusalCopyIsEntrySpecificAndStable(t *testing.T) {
	d := assistantwire.LaunchFailureDetail{
		Runtime: "agy",
		Alternatives: []assistantwire.LaunchAlternative{
			{Runtime: "codex"}, {Runtime: "claude"}, {Runtime: "codex"},
		},
	}
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		ro := formatReadonlyFailure(d, assistantwire.LaunchFailureContext{
			Lang: lang, Asked: "agy", AgentLabel: "Antigravity", EntryPoint: "a2a_send",
		})
		if strings.Contains(ro.Message, "readonly=false") || strings.Contains(ro.Message, "readonly false") {
			t.Fatalf("%s dispatch refusal advises a nonexistent writable flag: %s", lang, ro.Message)
		}
		if !strings.Contains(ro.Message, "capability=workspace") {
			t.Fatalf("%s dispatch refusal lacks the real workspace alternative: %s", lang, ro.Message)
		}
		if ro.Launchers != "claude, codex" {
			t.Fatalf("%s alternatives = %q, want stable claude, codex", lang, ro.Launchers)
		}
	}

	task := formatReadonlyFailure(d, assistantwire.LaunchFailureContext{Lang: "en", Asked: "agy", EntryPoint: "task_plan"})
	if !strings.Contains(task.Message, "read-only task") {
		t.Fatalf("task_plan wording lost its task context: %s", task.Message)
	}
}

func TestReadonlyRefusalUsesVisibleControls(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		for _, entry := range []string{"task_plan", "agent_start"} {
			d := assistantwire.LaunchFailureDetail{Machine: "box", Runtime: "codex"}
			c := assistantwire.LaunchFailureContext{Lang: lang, EntryPoint: entry, AgentLabel: "Codex", Asked: "custom", ReadonlyAliasBlocked: true, ReadonlyLaunchers: []string{"safe-alias"}}
			alias := formatReadonlyFailure(d, c)
			if !strings.Contains(alias.Message, "custom") || !strings.Contains(alias.Message, "safe-alias") || strings.Contains(alias.Message, "no read-only mode") {
				t.Errorf("%s %s: wrong alias message %q", lang, entry, alias.Message)
			}
			c.CollaborationRoles = true
			for _, blocked := range []bool{true, false} {
				c.ReadonlyAliasBlocked = blocked
				if !blocked {
					d.Runtime, c.AgentLabel, c.Asked = "agy", "Antigravity", "agy"
				}
				role := formatReadonlyFailure(d, c)
				if role.Launchers != "" || strings.Contains(role.Message, "safe-alias") || !strings.Contains(role.Message, c.AgentLabel) || blocked && !strings.Contains(role.Message, "custom") {
					t.Errorf("%s %s: wrong role message %+v", lang, entry, role)
				}
			}
		}
	}
}
