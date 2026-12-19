package runtimeextras

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

func TestAgyMainPolicyAvoidsProtectedReferenceRead(t *testing.T) {
	main := assistantwire.SupervisionRoleMain
	guidedFull := prompts.RenderSupervisionInstructionsFor(prompts.SupervisionParts{Main: true, StartRemedies: true, TasksKernel: true})
	autoParts := prompts.SupervisionParts{Main: true, StartRemedies: true, ModelLed: true, Autonomous: true, TasksKernel: true}
	autoFull := prompts.RenderSupervisionReference(autoParts)
	autoPtr := prompts.RenderSupervisionPointer(autoParts)

	// Guided mode keeps full inline instructions on AGY instead of swapping in a .persona-supervision.md pointer.
	if got := AgyMainPolicy(guidedFull, main, guidedFull); got != guidedFull || strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY guided policy must stay inline without %s: %q", prompts.SupervisionReferenceFile, got)
	}
	// Direct/autonomous mode inlines the prepared full policy into AGY's AGENTS.md when available.
	if got := AgyMainPolicy(autoFull, main, autoPtr); got != autoFull || strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY direct policy with prepared reference should inline full policy, got %q", got)
	}
	// Without a prepared reference (e.g. cold restart before assistant.prepare), fall back to the inline-only pointer.
	if got := AgyMainPolicy("", main, autoPtr); got != prompts.RenderSupervisionPointerInline(autoParts) || strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY direct policy without prepared reference must omit %s, got %q", prompts.SupervisionReferenceFile, got)
	}
	// Defensive: a guided pointer also never leaks .persona-supervision.md to AGY.
	if got := AgyMainPolicy(guidedFull, main, prompts.RenderGuidedSupervisionPointer()); got != guidedFull {
		t.Fatalf("AGY guided pointer with prepared reference should inline full policy, got %q", got)
	}
	if got := AgyMainPolicy("", main, prompts.RenderGuidedSupervisionPointer()); strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY guided pointer without prepared reference must omit %s, got %q", prompts.SupervisionReferenceFile, got)
	}
	// Non-main roles and non-AGY runtimes pass through unchanged.
	if got := AgyMainPolicy(autoFull, assistantwire.SupervisionRoleLeader, autoPtr); got != autoPtr {
		t.Fatalf("non-main role changed: %q", got)
	}
	if got := RuntimeMainPolicy(false, autoFull, main, autoPtr); got != autoPtr {
		t.Fatalf("non-AGY runtime changed: %q", got)
	}
	if got := RuntimeMainPolicy(true, autoFull, main, autoPtr); got != autoFull {
		t.Fatalf("AGY runtime did not inline prepared policy: %q", got)
	}
}
