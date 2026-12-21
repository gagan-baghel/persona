package prompts

import (
	"encoding/json"
	"strings"
	"testing"
)

// kb_update declares refresh, and says it is the owner's to ask for: without it the assistant cannot ask for a
// project's summary to be rewritten past the knowledge base's rewrite cooldown (kb/pacing.go).
func TestKBUpdateDeclaresRefresh(t *testing.T) {
	tool := Tool("kb_update")
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Properties["refresh"].Type != "boolean" {
		t.Fatalf("kb_update has no boolean refresh: %s", tool.InputSchema)
	}
	if !strings.Contains(tool.Description, "User-only:") || !strings.Contains(tool.Description, "refresh (rewrite now)") {
		t.Fatalf("kb_update does not say refresh is the owner's: %s", tool.Description)
	}
}
