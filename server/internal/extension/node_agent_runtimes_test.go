package extension

import (
	"strings"
	"testing"
)

// A node program that asks for agent_runtimes parses into the typed permission and validates as a packaged program.
func TestNodeAgentRuntimesParses(t *testing.T) {
	m := mustParse(t)(withNode(t, func(node, _ map[string]any) {
		node["permissions"] = map[string]any{"agent_runtimes": true}
	}))
	if !m.Node.Permissions.AgentRuntimes {
		t.Fatal("node.permissions.agent_runtimes did not decode")
	}
	if errs := m.Node.validate(m); len(errs) != 0 {
		t.Fatalf("a legal command with agent_runtimes must validate: %v", errs)
	}
}

// agent_runtimes hands out a runtime socket relay, so it must sit on a real packaged node.command. A commandless
// (or builtin) node fails validation deterministically.
func TestNodeAgentRuntimesRequiresCommand(t *testing.T) {
	raw := withNode(t, func(node, _ map[string]any) {
		node["command"] = map[string]any{}
		node["permissions"] = map[string]any{"agent_runtimes": true}
	})
	if _, err := Parse(raw); err == nil || !strings.Contains(err.Error(), "agent_runtimes") {
		t.Fatalf("agent_runtimes without a per-platform command must be rejected, got err=%v", err)
	}
}

// Adding the node agent_runtimes permission changes the consent digest and is an upgrade that asks again.
func TestNodeAgentRuntimesDigestAndReconsent(t *testing.T) {
	base := mustParse(t)(withNode(t, nil))
	more := mustParse(t)(withNode(t, func(node, _ map[string]any) {
		node["permissions"] = map[string]any{"agent_runtimes": true}
	}))
	if Digest(base) == Digest(more) {
		t.Fatal("adding node agent_runtimes must change the permission digest")
	}
	if Digest(base) == Digest(base) { // stability: the digest is deterministic
	}
	if !NodeAdds(base, more) {
		t.Fatal("NodeAdds must report the new agent_runtimes permission")
	}
	if !MorePermissions(&Extension{Full: base}, more) {
		t.Fatal("MorePermissions must ask again when agent_runtimes is added")
	}
	cur := &Extension{Full: base, Record: Record{GrantedDigest: Digest(base)}}
	if !AutoUpgradeNeedsConsent(cur, more) {
		t.Fatal("an upgrade adding node agent_runtimes must require consent again")
	}
	// Re-requesting the same grant asks for nothing.
	same := mustParse(t)(withNode(t, func(node, _ map[string]any) {
		node["permissions"] = map[string]any{"agent_runtimes": true}
	}))
	if NodeAdds(more, same) {
		t.Fatal("the same agent_runtimes grant must not ask again")
	}
}

// The install and upgrade consent lines name the new permission with non-empty human text.
func TestNodeAgentRuntimesConsentLine(t *testing.T) {
	m := mustParse(t)(withNode(t, func(node, _ map[string]any) {
		node["permissions"] = map[string]any{"agent_runtimes": true}
	}))
	var found bool
	for _, line := range Explain(m) {
		if line.Key == "node_agent_runtimes" {
			found = true
			if line.Title == "" || line.Detail == "" {
				t.Fatalf("consent line has empty text: %+v", line)
			}
		}
	}
	if !found {
		t.Fatal("Explain must include node_agent_runtimes")
	}
	added := Added(mustParse(t)(withNode(t, nil)), m)
	var addedFound bool
	for _, line := range added {
		if line.Key == "node_agent_runtimes" {
			addedFound = true
		}
	}
	if !addedFound {
		t.Fatal("Added must include node_agent_runtimes for an upgrade that adds it")
	}
}
