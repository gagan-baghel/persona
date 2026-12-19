package prompts

import (
	"strings"
	"testing"
)

// The silent-finish contract must survive every prompt surface that can instruct a
// supervision turn: the tool description (full and compact SOTA), the direct pointer,
// the guided pointer, the full/autonomous policies, the routed-card wake and the
// external-info wake. Each has to require one non-empty closing sentence after the
// silent finish so Gemini/Antigravity never ends on an empty final reply.
func TestSilentSupervisionCloseContract(t *testing.T) {
	tool := Tool("supervision_finish")
	for _, want := range []string{`visibility="silent"`, "closing sentence", "empty"} {
		if !strings.Contains(tool.Description, want) {
			t.Errorf("full supervision_finish description misses %q:\n%s", want, tool.Description)
		}
	}
	sota := SOTATool("supervision_finish", "")
	if !strings.Contains(sota.Description, "closing sentence") || !strings.Contains(sota.Description, "empty") {
		t.Errorf("SOTA supervision_finish description misses the close rule:\n%s", sota.Description)
	}

	pointer := RenderSupervisionPointer(SupervisionParts{Main: true})
	if !strings.Contains(pointer, "closing sentence") || !strings.Contains(pointer, "empty") {
		t.Errorf("supervision pointer misses the close rule:\n%s", pointer)
	}
	inlinePointer := RenderSupervisionPointerInline(SupervisionParts{Main: true, Autonomous: true})
	if !strings.Contains(inlinePointer, "closing sentence") || !strings.Contains(inlinePointer, "empty") {
		t.Errorf("inline supervision pointer misses the close rule:\n%s", inlinePointer)
	}
	guided := RenderGuidedSupervisionPointer()
	if !strings.Contains(guided, "closing sentence") || !strings.Contains(guided, "never empty") {
		t.Errorf("guided pointer misses the close rule:\n%s", guided)
	}
	policy := RenderSupervisionInstructions()
	if !strings.Contains(policy, "short closing line") || !strings.Contains(policy, "never empty") {
		t.Errorf("full supervision policy misses the close rule")
	}
	autonomous := RenderSupervisionInstructionsFor(SupervisionParts{Main: true, Autonomous: true})
	if !strings.Contains(autonomous, "closing line") || !strings.Contains(autonomous, "empty reply") {
		t.Errorf("autonomous policy misses the close rule")
	}
}

func TestSilentSupervisionCloseContractLocalizedWakes(t *testing.T) {
	for _, lang := range []string{"English", "zh-Hans", "日本語"} {
		card := RenderRoutedCard(RoutedCard{Language: lang, Answer: true, InteractionID: "ix1", Machine: "m", SessionID: "s"})
		if !strings.Contains(card, "supervision_finish") || !strings.Contains(card, "Gemini/Antigravity") {
			t.Errorf("routed card %s misses the empty-reply warning:\n%s", lang, card)
		}
		info := RenderNeedsUserExternalInfo(NeedsUserExternalInfo{Language: lang, Summary: "new fact", PendingQuestion: "q"})
		if !strings.Contains(info, "supervision_finish") || !strings.Contains(info, "Gemini/Antigravity") {
			t.Errorf("external-info wake %s misses the empty-reply warning:\n%s", lang, info)
		}
	}
}
