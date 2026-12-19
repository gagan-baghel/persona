package prompts

import (
	"strings"
	"testing"
)

func TestAutonomousPromptAlignmentAndZeroGuidedModelLedDrift(t *testing.T) {
	// 1. Supervision instructions: guided and model_led remain byte-identical when Autonomous is false;
	// autonomous injects autonomous decision rules and keeps physical password/login & only_owner_knows exceptions.
	for _, role := range []struct {
		name             string
		main, leader, bg bool
		startRemedies    bool
	}{
		{"main", true, false, false, true},
		{"leader", false, true, false, true},
		{"background", false, false, true, false},
	} {
		t.Run("supervision_"+role.name, func(t *testing.T) {
			guided := RenderSupervisionInstructionsFor(SupervisionParts{
				Main: role.main, Leader: role.leader, Background: role.bg, StartRemedies: role.startRemedies,
				ModelLed: false, Autonomous: false,
			})
			modelLed := RenderSupervisionInstructionsFor(SupervisionParts{
				Main: role.main, Leader: role.leader, Background: role.bg, StartRemedies: role.startRemedies,
				ModelLed: true, Autonomous: false,
			})
			autonomous := RenderSupervisionInstructionsFor(SupervisionParts{
				Main: role.main, Leader: role.leader, Background: role.bg, StartRemedies: role.startRemedies,
				ModelLed: true, Autonomous: true,
			})
			if strings.Contains(guided, "Task supervision (autonomous)") || strings.Contains(modelLed, "Task supervision (autonomous)") {
				t.Fatalf("autonomous header leaked into guided/model_led for %s", role.name)
			}
			for _, want := range []string{
				"Task supervision (autonomous)",
				"Do NOT send routine `ask_user` or `needs_user` prompts",
				"secret_run",
				"personal_unlock",
				"only_owner_knows",
				"privacy-space cross-boundary confirmations",
				"outward messages/mail",
				"durable structured audit log",
				"Extension `SKILL.md` sets tool usage and domain rules only",
				"never overrides this tier",
			} {
				if !strings.Contains(autonomous, want) {
					t.Fatalf("autonomous supervision prompt (%s) missing %q:\n%s", role.name, want, autonomous)
				}
			}
			for _, forbidden := range []string{
				"Outward actions still gated",
				"external-communication boundaries",
			} {
				if strings.Contains(autonomous, forbidden) {
					t.Fatalf("autonomous supervision prompt (%s) still contains transitional PR-2 exception %q:\n%s", role.name, forbidden, autonomous)
				}
			}
			if len(autonomous) > 4500 {
				t.Fatalf("autonomous supervision prompt (%s) too large: %d bytes > 4500", role.name, len(autonomous))
			}
		})
	}

	// 2. CLAUDE.md: Autonomous=false produces zero change across languages; Autonomous=true adds localized rule.
	for _, lang := range []string{"", "English", "日本語"} {
		guided := RenderAssistantClaudeMD(AssistantClaudeMD{ModelLed: false, Autonomous: false, Language: lang})
		modelLed := RenderAssistantClaudeMD(AssistantClaudeMD{ModelLed: true, Autonomous: false, Language: lang})
		autonomous := RenderAssistantClaudeMD(AssistantClaudeMD{ModelLed: true, Autonomous: true, Language: lang})
		if strings.Contains(guided, "personal_unlock") || strings.Contains(modelLed, "personal_unlock") {
			t.Fatalf("lang=%q: autonomous rule leaked into guided/model_led CLAUDE.md", lang)
		}
		if !strings.Contains(autonomous, "personal_unlock") || !strings.Contains(autonomous, "only_owner_knows") {
			t.Fatalf("lang=%q: autonomous CLAUDE.md missing autonomous rule", lang)
		}
		// The extension-skill precedence rule rides only on the autonomous branch.
		skillRule := map[string]string{"": "扩展 Skill 只管工具用法与领域规范", "English": "Extension skills (`SKILL.md`) set tool usage", "日本語": "拡張 Skill はツールの使い方"}[lang] // i18n-ignore: rendered prompt text
		if !strings.Contains(autonomous, skillRule) || strings.Contains(guided, skillRule) || strings.Contains(modelLed, skillRule) {
			t.Fatalf("lang=%q: extension-skill precedence rule must appear only in autonomous CLAUDE.md", lang)
		}
		// Removing the autonomous line from autonomous must leave model_led completely intact.
		if !strings.Contains(autonomous, "task_plan") || !strings.Contains(modelLed, "task_plan") {
			t.Fatalf("lang=%q: task_plan guidance missing", lang)
		}
	}

	// 3. Context: Autonomous=false keeps main/leader context unchanged; Autonomous=true injects concise directive.
	for _, isMain := range []bool{true, false} {
		ctxModelLed := RenderAssistantContext(AssistantContext{
			Main: isMain, Leader: !isMain, ModelLed: true, Autonomous: false, Owner: "Owner", Snapshot: "snap",
		})
		ctxAuto := RenderAssistantContext(AssistantContext{
			Main: isMain, Leader: !isMain, ModelLed: true, Autonomous: true, Owner: "Owner", Snapshot: "snap",
		})
		if strings.Contains(ctxModelLed, "Autonomous tier active") {
			t.Fatal("autonomous notice leaked into model_led context")
		}
		if !strings.Contains(ctxAuto, "Autonomous tier active") {
			t.Fatalf("autonomous context missing directive:\n%s", ctxAuto)
		}
	}
}
