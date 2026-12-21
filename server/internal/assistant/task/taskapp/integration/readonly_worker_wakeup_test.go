package integration_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/capability/capabilityadapt"
	"github.com/nwverse/persona/server/internal/node/secgate"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/readonlycmd"
)

func TestReadonlyWorkerPromptAndCLIReportingConsistency(t *testing.T) {
	s, h := newReadonlyFollowupService(t)
	_, _ = startReadonlyAudit(t, s, h, "Audit readonly reporting", false)

	h.wsMu.Lock()
	prompt, _ := h.backendStarts[0]["prompt"].(string)
	h.wsMu.Unlock()
	wantConstraint := prompts.RenderReadonlyTaskConstraint("English")
	if !strings.Contains(prompt, wantConstraint) || !strings.Contains(prompt, "report_to_supervisor") {
		t.Fatalf("dispatched read-only prompt does not explicitly permit report_to_supervisor: %q", prompt)
	}

	// Safe CLI-form internal reporting must pass both node pre-execution guard and hub capability rule.
	cwd := t.TempDir()
	for _, cmd := range []string{
		`personad tool report_to_supervisor '{"kind":"done","text":"Audit finished"}'`,
		`echo '{"kind":"done","text":"Audit finished"}' | personad tool report_to_supervisor -`,
		`personad tool a2a_report '{"text":"Audit finished"}'`,
	} {
		raw, _ := json.Marshal(map[string]string{"command": cmd})
		if secgate.ShouldDeny("Bash", raw, cwd) {
			t.Fatalf("node readonlyguard denied safe CLI report %q", cmd)
		}
		safe := readonlycmd.Safe(raw, cwd)
		if !safe {
			t.Fatalf("readonlycmd.Safe(%q) = false, want true", cmd)
		}
		if rule := capabilityadapt.Rule("readonly", "permission", "Bash", false, safe); rule.Verdict != "allow" {
			t.Fatalf("capabilityadapt.Rule(%q) = %+v, want allow", cmd, rule)
		}
	}

	// Mutating or non-reporting CLI tools must still be denied on both paths.
	for _, cmd := range []string{
		`personad tool task_plan '{"tasks":[]}'`,
		`personad tool agent_start '{"prompt":"edit"}'`,
		`personad tool --cli telegram send hello`,
	} {
		raw, _ := json.Marshal(map[string]string{"command": cmd})
		if !secgate.ShouldDeny("Bash", raw, cwd) {
			t.Fatalf("node readonlyguard allowed non-readonly CLI tool %q", cmd)
		}
		safe := readonlycmd.Safe(raw, cwd)
		if safe {
			t.Fatalf("readonlycmd.Safe(%q) = true, want false", cmd)
		}
		if rule := capabilityadapt.Rule("readonly", "permission", "Bash", false, safe); rule.Verdict != "deny" {
			t.Fatalf("capabilityadapt.Rule(%q) = %+v, want deny", cmd, rule)
		}
	}
}
