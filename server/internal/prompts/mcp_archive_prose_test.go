package prompts

import (
	"strings"
	"testing"
)

// D regression: the agent_archive tool description must state the custody-chain confirmation rule — an agent in the
// caller's custody chain closes without a phone card, and so does one outside it, except for the callers and agents the
// phone still asks about (unattended, restricted or outside-content turns, Space agents, unconfirmed computers). It
// must carry neither the stale unconditional "the user confirms on the phone first" nor the older "only outside the
// chain asks" wording.
func TestAgentArchiveDescriptionStatesCustodyConfirmation(t *testing.T) {
	tool := Tool("agent_archive")
	desc := tool.Description
	for _, want := range []string{"custody chain", "directly with no phone confirmation", "as does one outside it",
		"unattended, guest, Inbox, side-chat, meeting or Space turn", "one that read outside content",
		"in a Space or on an unconfirmed computer", "then the phone asks"} {
		if !strings.Contains(desc, want) {
			t.Errorf("agent_archive description missing %q:\n%s", want, desc)
		}
	}
	for _, stale := range []string{"the user confirms on the phone first", "only an agent outside the caller's custody chain asks"} {
		if strings.Contains(desc, stale) {
			t.Errorf("agent_archive description still carries the stale wording %q:\n%s", stale, desc)
		}
	}
	schema := string(tool.InputSchema)
	if !strings.Contains(schema, "custody chain") {
		t.Errorf("agent_archive close schema description missing the custody rule:\n%s", schema)
	}
}

// Prompt contracts: a2a_sessions documents the scope controls, the advertised dispatch cap and the
// health-filtered catalog; a2a_send names the real tools for the cap error and the healthy-combo fallback, and never
// points the A2A/Space surface at dispatch_read.
func TestA2ASessionsAndSendPromptContracts(t *testing.T) {
	sessions := Tool("a2a_sessions")
	sessionsBlob := sessions.Description + "\n" + string(sessions.InputSchema)
	for _, want := range []string{`"scope"`, `"session_limit"`, `"catalog_only"`, "dispatch_limit", "default 3", "health checks"} {
		if !strings.Contains(sessionsBlob, want) {
			t.Errorf("a2a_sessions prompt missing %q", want)
		}
	}

	send := Tool("a2a_send")
	if strings.Contains(send.Description, "dispatch_read") {
		t.Errorf("a2a_send description must not reference dispatch_read on the A2A/Space surface:\n%s", send.Description)
	}
	for _, want := range []string{"a2a_get", "agents_list", "healthy alternatives", "dispatch_limit", "pair_switched"} {
		// "pair_switched" is not literal prose; the switch notice is referenced as "a switch notice". Check the
		// user-facing concepts that must be present instead.
		if want == "pair_switched" {
			want = "switch notice"
		}
		if !strings.Contains(send.Description, want) {
			t.Errorf("a2a_send description missing %q", want)
		}
	}
}
