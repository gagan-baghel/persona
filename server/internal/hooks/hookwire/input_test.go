package hookwire

import (
	"encoding/json"
	"testing"
)

func TestOpaqueHookFieldsPreserveJSON(t *testing.T) {
	const raw = `{"tool_input":{"counter":9007199254740993,"text":"old","text":"new"},"requested_schema":{"type":"object"}}`
	var input Input
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Input
	if err = json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if string(decoded.ToolInput) != `{"counter":9007199254740993,"text":"old","text":"new"}` || string(decoded.RequestedSchema) != `{"type":"object"}` {
		t.Fatalf("payload changed: %s", data)
	}
}
