package assistantwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMCPCatalogCompatibility(t *testing.T) {
	raw, err := json.Marshal(MCPToolsQuery{Assistant: true})
	if err != nil || strings.Contains(string(raw), "catalog_only") {
		t.Fatalf("ordinary discovery changed: %s", raw)
	}
	var reply MCPToolsReply
	if err := json.Unmarshal([]byte(`{"tools":[],"revision":"legacy"}`), &reply); err != nil || reply.CatalogDigest != "" || reply.Revision != "legacy" {
		t.Fatalf("legacy reply: %+v (%v)", reply, err)
	}
	if err := json.Unmarshal([]byte(`{"catalog_digest":"current"}`), &reply); err != nil || reply.CatalogDigest != "current" {
		t.Fatal("digest missing")
	}
}
