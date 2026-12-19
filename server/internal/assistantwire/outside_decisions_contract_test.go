package assistantwire_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Compile-time locks for the contract fields changed here and the nearby
// fields whose string and tri-state representations must remain unchanged.
var (
	_ assistantwire.OutsideDecisionID         = assistantwire.OutsideDecision{}.ID
	_ wireids.TodoID                          = assistantwire.OutsideDecision{}.TodoID
	_ wireids.TodoID                          = assistantwire.OutsideDecision{}.AskTodoID
	_ assistantwire.OutsideDecisionState      = assistantwire.OutsideDecision{}.State
	_ assistantwire.OutsideDecisionSourceKind = assistantwire.OutsideDecisionSource{}.Kind
	_ wireids.TodoID                          = assistantwire.OutsideDecisionRequest{}.TodoID
	_ time.Time                               = assistantwire.OutsideDecision{}.Deadline
	_ time.Time                               = assistantwire.OutsideDecision{}.WithdrawnAt
	_ string                                  = assistantwire.OutsideDecisionReply{}.Error
	_ *bool                                   = assistantwire.OutsideDecisionRequest{}.Reversible
	_ *bool                                   = assistantwire.OutsideDecisionRequest{}.AllowDefault
)

func TestOutsideDecisionRequestRequiresObject(t *testing.T) {
	for _, raw := range []string{"null", " \nnull\t", "false", "1", `"string"`, "[]"} {
		request := assistantwire.OutsideDecisionRequest{Ref: "original"}
		if json.Unmarshal([]byte(raw), &request) == nil || request.Ref != "original" {
			t.Errorf("accepted or mutated request for %q", raw)
		}
	}
}

func TestOutsideDecisionJSONFieldTags(t *testing.T) {
	decision := reflect.TypeOf(assistantwire.OutsideDecision{})
	request := reflect.TypeOf(assistantwire.OutsideDecisionRequest{})
	source := reflect.TypeOf(assistantwire.OutsideDecisionSource{})
	reply := reflect.TypeOf(assistantwire.OutsideDecisionReply{})
	for _, tc := range []struct {
		typeOf reflect.Type
		field  string
		tag    string
	}{
		{decision, "ID", `json:"id"`},
		{decision, "TodoID", `json:"todo_id,omitempty"`},
		{decision, "AskTodoID", `json:"ask_todo_id"`},
		{decision, "State", `json:"state"`},
		{source, "Kind", `json:"kind"`},
		{request, "TodoID", `json:"todo_id,omitempty"`},
		{decision, "Deadline", `json:"deadline,omitzero"`},
		{decision, "WithdrawnAt", `json:"withdrawn_at,omitzero"`},
		{reply, "Error", `json:"error,omitempty"`},
		{request, "Reversible", `json:"reversible"`},
		{request, "AllowDefault", `json:"allow_default,omitempty"`},
	} {
		field, ok := tc.typeOf.FieldByName(tc.field)
		if !ok || string(field.Tag) != tc.tag {
			t.Errorf("%s.%s tag = %q, present %v; want %q", tc.typeOf.Name(), tc.field, field.Tag, ok, tc.tag)
		}
	}
}

func TestOutsideDecisionStateJSONAndValid(t *testing.T) {
	for _, tc := range []struct {
		state assistantwire.OutsideDecisionState
		valid bool
	}{
		{assistantwire.OutsideDecisionPending, true},
		{assistantwire.OutsideDecisionAnswered, true},
		{assistantwire.OutsideDecisionWithdrawn, true},
		{"future_state", false},
		{"", false},
	} {
		if got := tc.state.Valid(); got != tc.valid {
			t.Errorf("state %q Valid = %v, want %v", tc.state, got, tc.valid)
		}
		raw, err := json.Marshal(tc.state)
		if err != nil {
			t.Fatal(err)
		}
		var decoded assistantwire.OutsideDecisionState
		if err := json.Unmarshal(raw, &decoded); err != nil || decoded != tc.state {
			t.Fatalf("state %q round-trip = %q, %v", tc.state, decoded, err)
		}
		if want := `"` + string(tc.state) + `"`; string(raw) != want {
			t.Errorf("state %q JSON = %s, want %s", tc.state, raw, want)
		}
	}
}

func TestOutsideDecisionSourceKindJSONAndValid(t *testing.T) {
	for _, tc := range []struct {
		kind  assistantwire.OutsideDecisionSourceKind
		valid bool
	}{
		{assistantwire.OutsideDecisionSourceKindApp, true},
		{assistantwire.OutsideDecisionSourceKindExtension, true},
		{assistantwire.OutsideDecisionSourceKindScript, true},
		{"future_kind", false},
		{"", false},
	} {
		if got := tc.kind.Valid(); got != tc.valid {
			t.Errorf("source kind %q Valid = %v, want %v", tc.kind, got, tc.valid)
		}
		raw, err := json.Marshal(tc.kind)
		if err != nil {
			t.Fatal(err)
		}
		var decoded assistantwire.OutsideDecisionSourceKind
		if err := json.Unmarshal(raw, &decoded); err != nil || decoded != tc.kind {
			t.Fatalf("source kind %q round-trip = %q, %v", tc.kind, decoded, err)
		}
		if want := `"` + string(tc.kind) + `"`; string(raw) != want {
			t.Errorf("source kind %q JSON = %s, want %s", tc.kind, raw, want)
		}
	}
}

func TestOutsideDecisionExactJSONBytesWithUnknownValues(t *testing.T) {
	const input = `{"id":"decision_example","todo_id":"todo_example","ask_todo_id":"ask_example","state":"future_state","source":{"kind":"future_kind","name":"nightly"},"title":"Publish?","background":"Checks passed","why_owner":"Priority","options":[{"id":"hold","label":"Hold","leads_to":"Wait"}],"recommend":"Hold","cost_of_waiting":"Build waits","reversible":true,"default":"none","deadline":"2026-11-28T01:02:03.123456789Z","created_at":"2026-11-27T00:00:00Z","withdrawn_at":"2026-11-28T02:03:04.987654321+08:00"}`
	var decision assistantwire.OutsideDecision
	if err := json.Unmarshal([]byte(input), &decision); err != nil {
		t.Fatal(err)
	}
	if decision.ID != "decision_example" || decision.TodoID != "todo_example" || decision.AskTodoID != "ask_example" ||
		decision.State != "future_state" || decision.Source.Kind != "future_kind" || decision.State.Valid() || decision.Source.Kind.Valid() {
		t.Fatalf("typed values did not survive decoding: %+v", decision)
	}
	raw, err := json.Marshal(decision)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != input {
		t.Fatalf("JSON bytes changed:\n got: %s\nwant: %s", raw, input)
	}
}

func TestOutsideDecisionTimesOmitZeroAndAcceptNull(t *testing.T) {
	for _, input := range []string{`{}`, `{"deadline":null}`, `{"withdrawn_at":null}`, `{"deadline":null,"withdrawn_at":null}`} {
		var decision assistantwire.OutsideDecision
		if err := json.Unmarshal([]byte(input), &decision); err != nil {
			t.Fatalf("decode %s: %v", input, err)
		}
		if !decision.Deadline.IsZero() || !decision.WithdrawnAt.IsZero() {
			t.Fatalf("decode %s produced non-zero times: %+v", input, decision)
		}
		raw, err := json.Marshal(decision)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(`"deadline"`)) || bytes.Contains(raw, []byte(`"withdrawn_at"`)) {
			t.Fatalf("zero times were not omitted after decoding %s: %s", input, raw)
		}
	}

	at := time.Date(2026, time.November, 28, 1, 2, 3, 123456789, time.UTC)
	standard := at
	if err := json.Unmarshal([]byte(`null`), &standard); err != nil || !standard.Equal(at) {
		t.Fatalf("standard time.Time null decode = %v, %v; want the existing value retained", standard, err)
	}
	later := at.Add(24 * time.Hour)
	laterText := later.Format(time.RFC3339Nano)
	for _, tc := range []struct {
		name  string
		input string
		want  time.Time
	}{
		{"lowercase null", `{"deadline":null,"withdrawn_at":null}`, time.Time{}},
		{"case-insensitive null", `{"DEADLINE":null,"WITHDRAWN_AT":null}`, time.Time{}},
		{"last duplicate is null", `{"deadline":"` + laterText + `","DEADLINE":null,"withdrawn_at":"` + laterText + `","WITHDRAWN_AT":null}`, time.Time{}},
		{"last duplicate is a time", `{"DEADLINE":null,"deadline":"` + laterText + `","WITHDRAWN_AT":null,"withdrawn_at":"` + laterText + `"}`, later},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decision := assistantwire.OutsideDecision{Deadline: at, WithdrawnAt: at}
			if err := json.Unmarshal([]byte(tc.input), &decision); err != nil {
				t.Fatalf("decode null over existing times: %v", err)
			}
			if !decision.Deadline.Equal(tc.want) || !decision.WithdrawnAt.Equal(tc.want) {
				t.Fatalf("null semantics differ from the old pointer fields: got %+v, want %v", decision, tc.want)
			}
		})
	}
}
