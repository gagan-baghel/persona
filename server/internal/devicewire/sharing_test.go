package devicewire_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
)

// The public share page is a published contract: typing PublicShareMessage.ID
// and .Role must keep the exact JSON field names and values they had as plain
// strings (#15397, #18363).
func TestPublicShareRoleClosedSet(t *testing.T) {
	if devicewire.PublicShareRoleUser != "user" || devicewire.PublicShareRoleAssistant != "assistant" {
		t.Fatalf("wire values changed: user=%q assistant=%q", devicewire.PublicShareRoleUser, devicewire.PublicShareRoleAssistant)
	}
	for _, role := range []devicewire.PublicShareRole{devicewire.PublicShareRoleUser, devicewire.PublicShareRoleAssistant} {
		if !role.Valid() {
			t.Errorf("Valid(%q) = false, want true", role)
		}
	}
	for _, role := range []devicewire.PublicShareRole{"", "tool", "system", "User", "USER", " user", "assistant ", "unknown"} {
		if role.Valid() {
			t.Errorf("Valid(%q) = true, want false", role)
		}
	}
}

func TestPublicShareMessageIDValid(t *testing.T) {
	if devicewire.PublicShareMessageID("").Valid() {
		t.Error("the zero ID is not valid: it marks a message whose public ID is not assigned yet")
	}
	for _, id := range []devicewire.PublicShareMessageID{"selection-one", "0e1f2a3b4c5d6e7f8091a2b3c4d5e6f7", "random-token"} {
		if !id.Valid() {
			t.Errorf("Valid(%q) = false, want true", id)
		}
	}
}

func TestPublicShareMessageJSONKeepsLegacyBytes(t *testing.T) {
	got, err := json.Marshal(devicewire.PublicShareMessage{ID: "m-1", Role: devicewire.PublicShareRoleUser, Text: "hello"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"message_id":"m-1","role":"user","text":"hello"}`
	if string(got) != want {
		t.Errorf("marshal = %s, want the legacy bytes %s", got, want)
	}
	full := devicewire.PublicShareMessage{
		ID:   "m-2",
		Role: devicewire.PublicShareRoleAssistant,
		Text: "answer",
		Execution: []devicewire.ShareExecution{{
			Kind: "tool", ToolID: "t-1", Name: "command", Arguments: "ls",
			Results: []devicewire.ShareResult{{Text: "ok"}},
		}},
	}
	raw, err := json.Marshal(full)
	if err != nil {
		t.Fatalf("marshal with execution: %v", err)
	}
	var back devicewire.PublicShareMessage
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal round trip: %v", err)
	}
	if !reflect.DeepEqual(back, full) {
		t.Errorf("round trip = %+v, want %+v", back, full)
	}
}

// TestShareExecutionToolAlwaysEncodesResultsArray pins the public wire contract:
// a tool execution always carries a "results" array, even when the call has no
// result yet (shared while running, interrupted, or a result that never
// arrived). The strict public viewer of the time rejected a tool without a
// results array and replaced the whole page with its error state, so an omitted
// empty list used to blank an entire share; current viewers tolerate the
// omission. Text/agent steps keep omitting the field.
func TestShareExecutionToolAlwaysEncodesResultsArray(t *testing.T) {
	for _, results := range [][]devicewire.ShareResult{nil, {}} {
		raw, err := json.Marshal(devicewire.ShareExecution{
			Kind:      devicewire.ShareExecutionKindTool,
			ToolID:    "t-pending",
			Name:      "Bash",
			Arguments: `{"command":"npm test"}`,
			Results:   results,
		})
		if err != nil {
			t.Fatalf("marshal tool with results=%v: %v", results, err)
		}
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("marshal output not JSON: %v (%s)", err, raw)
		}
		list, ok := got["results"].([]any)
		if !ok {
			t.Fatalf("tool wire bytes %s must carry a results array, got %#v", raw, got["results"])
		}
		if len(list) != 0 {
			t.Fatalf("pending tool results = %v, want empty array", list)
		}
	}

	textRaw, err := json.Marshal(devicewire.ShareExecution{
		Kind: devicewire.ShareExecutionKindText,
		Text: "Intermediate narration",
	})
	if err != nil {
		t.Fatalf("marshal text execution: %v", err)
	}
	if strings.Contains(string(textRaw), "results") {
		t.Fatalf("text execution must keep omitting results, got %s", textRaw)
	}

	// A tool with results keeps its entries and round-trips.
	doneRaw, err := json.Marshal(devicewire.ShareExecution{
		Kind:      devicewire.ShareExecutionKindTool,
		ToolID:    "t-done",
		Name:      "Read",
		Arguments: `{"file_path":"README.md"}`,
		Results:   []devicewire.ShareResult{{Text: "ok"}},
	})
	if err != nil {
		t.Fatalf("marshal done tool: %v", err)
	}
	var back devicewire.ShareExecution
	if err := json.Unmarshal(doneRaw, &back); err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if len(back.Results) != 1 || back.Results[0].Text != "ok" {
		t.Fatalf("round trip lost results: %+v", back.Results)
	}
}

func TestPublicShareMessageDecodesLegacyJSON(t *testing.T) {
	legacy := `{"message_id":"m-9","role":"assistant","text":"reply","execution":[{"kind":"tool","tool_id":"t","name":"command","arguments":"a","results":[{"text":"r"}]}]}`
	var m devicewire.PublicShareMessage
	if err := json.Unmarshal([]byte(legacy), &m); err != nil {
		t.Fatalf("legacy payload must still decode: %v", err)
	}
	if m.ID != "m-9" || m.Role != devicewire.PublicShareRoleAssistant || !m.ID.Valid() || !m.Role.Valid() {
		t.Errorf("legacy payload decoded to %+v, want ID m-9 and a valid assistant role", m)
	}
	// A role outside the closed set still decodes for wire compatibility; only
	// Valid reports it as undefined, and re-encoding keeps the original string.
	var odd devicewire.PublicShareMessage
	if err := json.Unmarshal([]byte(`{"message_id":"m-10","role":"system","text":"old"}`), &odd); err != nil {
		t.Fatalf("unknown role must still decode: %v", err)
	}
	if odd.Role.Valid() {
		t.Error("Valid(system) = true, want false")
	}
	raw, err := json.Marshal(odd)
	if err != nil {
		t.Fatalf("re-marshal: %v", err)
	}
	if string(raw) != `{"message_id":"m-10","role":"system","text":"old"}` {
		t.Errorf("unknown role re-encoded as %s, want the original string preserved", raw)
	}
}
