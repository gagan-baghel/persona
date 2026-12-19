package extension

import (
	"encoding/json"
	"testing"
)

func TestInboxScopesPoint(t *testing.T) {
	point, ok := Points["inbox_scopes"]
	if !ok || point.Namespace != "inbox_scope" || !point.NeedsRPC || point.Version != 1 {
		t.Fatalf("point: %+v %v", point, ok)
	}
	if id, err := point.Item(json.RawMessage(`{"id":"agents","name":"Agents"}`)); err != nil || id != "agents" {
		t.Fatalf("an item that holds: %q %v", id, err)
	}
	for name, raw := range map[string]string{
		"no name":          `{"id":"agents"}`,
		"a long name":      `{"id":"agents","name":"12345678901234567890123456789012345678901"}`,
		"a multiline name": `{"id":"agents","name":"a\nb"}`,
		"a bad id":         `{"id":"Agents!","name":"Agents"}`,
		"an unknown field": `{"id":"agents","name":"Agents","channels":[]}`,
	} {
		if _, err := point.Item(json.RawMessage(raw)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	m := &Manifest{Contributes: map[string]json.RawMessage{"inbox_scopes": json.RawMessage(`[{"id":"agents","name":"Agents"}]`)}}
	if got := m.InboxScopes(); len(got) != 1 || got[0].ID != "agents" || got[0].Name != "Agents" {
		t.Fatalf("manifest scopes: %+v", got)
	}
}
