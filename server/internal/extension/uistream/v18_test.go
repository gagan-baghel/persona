package uistream

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestV18DiffAndLocalCopy(t *testing.T) {
	const form = `{"model":{"show":true,"url":"label"},"sections":[{"key":"form","columns":2,"collapsible":true,"collapsed":false,"items":[
		{"type":"field","key":"toggle","kind":"toggle","name":"enabled","label":"Enabled","bind":"show"},
		{"type":"row","key":"row","title":"Details","span":"full","visible":{"$expr":["get","show"]},"action":{"id":"copy","copy":{"text":"Example"}}},
		{"type":"button","key":"open","title":"Open","action":{"id":"open","push":{"presentation":"sheet"}}}
	]}]}`
	before := snapshot(t, form, 1)
	after := snapshot(t, strings.NewReplacer(`"collapsed":false`, `"collapsed":true`, `"full"`, `"auto"`, `"Example"`, `"Updated"`, `"sheet"`, `"page"`).Replace(form), 2)
	changes, _, err := Diff(before, after)
	if err != nil || changes == nil {
		t.Fatalf("expected a delta: %v", err)
	}
	got, err := Apply(before, changes)
	if err != nil {
		t.Fatal(err)
	}
	assertSame(t, got, after)
	event := wire.UIStreamEvent{Protocol: 1, Session: got.Session(), Epoch: got.Epoch(), Version: got.Version(), EventID: "press", Key: "row", Action: "copy", Event: "press", Value: json.RawMessage(`null`)}
	if _, err := got.EventAction(event); err == nil {
		t.Fatal("local copy accepted as a callback")
	}
	event.Key, event.Action = "open", "open"
	if _, err := got.EventAction(event); err != nil {
		t.Fatal(err)
	}
}
