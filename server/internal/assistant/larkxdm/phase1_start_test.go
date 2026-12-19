package larkxdm

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func basePhase1Turn() assistantwire.LarkxDMGuestTurn {
	return assistantwire.LarkxDMGuestTurn{
		RequestID: "om_p1", ChatID: "oc_p1", SenderID: "u_p1",
		Question: "首页数据到哪天？", Mode: "auto", Review: "rules",
		MaxAnswer: 1000, ExpiresAt: time.Now().Add(time.Hour),
	}
}

func TestStartVisitorRulesOverrideOwnerNote(t *testing.T) {
	s, h, _ := newTestService("auto")
	delete(s.book.records, "u_guest/oc_dm")
	turn := basePhase1Turn()
	turn.OwnerNote = "GLOBAL OWNER NOTE"
	turn.VisitorRules = "VISITOR SPECIFIC RULE"
	if err := s.Start(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if len(h.starts) != 1 {
		t.Fatalf("starts = %d", len(h.starts))
	}
	prompt := h.starts[0]
	if !strings.Contains(prompt, "VISITOR SPECIFIC RULE") {
		t.Fatalf("visitor rule missing from prompt:\n%s", prompt)
	}
	if strings.Contains(prompt, "GLOBAL OWNER NOTE") {
		t.Fatalf("global note must be replaced by the visitor rule:\n%s", prompt)
	}
}

func TestStartFallsBackToGlobalOwnerNote(t *testing.T) {
	s, h, _ := newTestService("auto")
	delete(s.book.records, "u_guest/oc_dm")
	turn := basePhase1Turn()
	turn.OwnerNote = "GLOBAL OWNER NOTE"
	if err := s.Start(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(h.starts[0], "GLOBAL OWNER NOTE") {
		t.Fatalf("global owner note missing when no visitor rule:\n%s", h.starts[0])
	}
}

func TestStartReadOnlyTierRequestsCuratedTools(t *testing.T) {
	s, h, _ := newTestService("auto")
	delete(s.book.records, "u_guest/oc_dm")
	turn := basePhase1Turn()
	turn.ReadOnlyTools = true
	if err := s.Start(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if len(h.researchTools) != 1 {
		t.Fatalf("research starts = %d, want 1", len(h.researchTools))
	}
	tools := h.researchTools[0]
	for _, want := range append([]string{ReplyTool}, ReadOnlyToolNames...) {
		if !contains(tools, want) {
			t.Fatalf("allowlist missing %s in %v", want, tools)
		}
	}
	for _, forbidden := range []string{"kb_update", "todo_create", "message_send", "Bash", "agent_send"} {
		if contains(tools, forbidden) {
			t.Fatalf("forbidden tool %s in allowlist %v", forbidden, tools)
		}
	}
	if !strings.Contains(h.starts[0], "Standard read-only tools and evidence discipline") {
		t.Fatalf("read-only prompt section missing:\n%s", h.starts[0])
	}
}

func contains(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}

// A configured guest protocol replaces the protocol body while the fixed routing floor and Request ID survive.
func TestStartGuestPromptCustomBodyKeepsRoutingFloor(t *testing.T) {
	s, h, _ := newTestService("auto")
	delete(s.book.records, "u_guest/oc_dm")
	turn := basePhase1Turn()
	turn.RequestID = "om_p1"
	turn.GuestPrompt = "CUSTOM-GUEST-PROTOCOL-91"
	if err := s.Start(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if len(h.starts) != 1 {
		t.Fatalf("starts = %d, want 1", len(h.starts))
	}
	prompt := h.starts[0]
	for _, want := range []string{"CUSTOM-GUEST-PROTOCOL-91", "larkx_guest_reply", "om_p1",
		`<persona-context kind="context" title="Guest reply protocol">`} {
		if !strings.Contains(prompt, want) {
			t.Errorf("custom guest prompt missing %q:\n%s", want, prompt)
		}
	}
}

// A later turn on an existing visitor session uses the short continuing reminder instead of the full first-turn rules.
func TestStartContinuingTurnUsesShortReminder(t *testing.T) {
	s, h, _ := newTestService("auto")
	// The pre-seeded record is keyed u_guest/oc_dm and already carries SessionID and MachineID, so Start treats
	// the matching key as a continuing turn. The request id matches too (Started is false, so no idempotent return).
	turn := basePhase1Turn()
	turn.ChatID = "oc_dm"
	turn.SenderID = "u_guest"
	turn.RequestID = "om_1"
	if err := s.Start(context.Background(), turn); err != nil {
		t.Fatal(err)
	}
	if len(h.starts) != 1 {
		t.Fatalf("starts = %d, want 1", len(h.starts))
	}
	prompt := h.starts[0]
	if !strings.Contains(prompt, "Continuing this visitor conversation") {
		t.Fatalf("continuing turn lacks the short reminder:\n%s", prompt)
	}
	if strings.Contains(prompt, "Rules: (1)") {
		t.Fatalf("continuing turn repeats the full first-turn rules:\n%s", prompt)
	}
	if !strings.Contains(prompt, "larkx_guest_reply") {
		t.Fatalf("continuing turn lost the routing floor:\n%s", prompt)
	}
}
