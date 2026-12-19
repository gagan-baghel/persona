package rulebooks

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// What the component's tests use of the root package's test helpers, copied (named after them) so they run without
// it. The root's testkit_tools_prompts_test.go has them, for its own rulebook tests.

func exampleRulebook() assistantwire.RulebookConfig {
	return assistantwire.RulebookConfig{Slug: "example-book", Title: "Example rules", Groups: []string{"style", "safety"},
		HeaderNotice: "Read-only view.", Writers: assistantwire.RulebookWriters{Roles: []string{"main", "leader:example-project"}, AppUI: true}}
}

func exampleRule(id, group, key string, priority int, text string) proto.AssistantEntry {
	return proto.AssistantEntry{ID: proto.AssistantEntryID(id), Type: "rule", Text: text, Status: "active",
		Rule: &proto.AssistantEntryRule{Rulebook: "example-book", Key: key, Group: group, Priority: priority}}
}
