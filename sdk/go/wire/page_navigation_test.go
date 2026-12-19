package wire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAgentPageStoredNavigation(t *testing.T) {
	const legacy = `{"fallback":"Notes","sections":[{"items":[{"type":"button","title":"Notes","action":{"id":"notes","open":"persona://kb/notes"}}]}]}`
	stored, err := ParseStoredAgentPage(json.RawMessage(legacy))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAgentPage(json.RawMessage(legacy)); err == nil || CheckAgentPage(stored) == nil {
		t.Fatal("legacy link accepted for authoring")
	}
	for _, invalid := range []string{
		strings.Replace(legacy, "persona://kb/notes", "javascript:run()", 1),
		strings.Replace(legacy, `"id":"notes"`, `"id":"persona.remove"`, 1),
	} {
		if _, err := ParseStoredAgentPage(json.RawMessage(invalid)); err == nil {
			t.Fatalf("accepted invalid snapshot %s", invalid)
		}
	}
}

func TestAgentPageOpen(t *testing.T) {
	for _, target := range []string{"https://example.com/docs", "persona://session/m1/s1", "persona://task/t1"} {
		if err := CheckAgentPageOpen(target); err != nil {
			t.Errorf("%s: %v", target, err)
		}
	}
	for _, target := range []string{"javascript:run()", "file:///notes", "persona://file/m/%2Fnotes", "persona://kb/a", "persona://command/run", "persona://task/a?run=b", "persona://task/%252f", "persona://session/m/%2e%2e", "persona://task/a%2fb", "https://user@example.com", "persona://task/a#b"} {
		if CheckAgentPageOpen(target) == nil {
			t.Errorf("accepted %s", target)
		}
	}
}
