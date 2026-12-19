package proto

import (
	"encoding/json"
	"testing"
)

// A relayed span's ids, kind and status each have one shape; a manager drops a span whose fields do not.
func TestRelaySpanFieldsValid(t *testing.T) {
	for id, want := range map[RelayTraceID]bool{
		"4bf92f3577b34da6a3ce929d0e0e4736": true, "00000000000000000000000000000000": false,
		"4BF92F3577B34DA6A3CE929D0E0E4736": false, "4bf92f3577b34da6": false, "4bf92f3577b34da6a3ce929d0e0e473g": false,
	} {
		if id.Valid() != want {
			t.Errorf("RelayTraceID(%q).Valid() = %t", id, !want)
		}
	}
	for id, want := range map[RelaySpanID]bool{"00f067aa0ba902b7": true, "0000000000000000": false, "00f067aa0ba902b": false} {
		if id.Valid() != want {
			t.Errorf("RelaySpanID(%q).Valid() = %t", id, !want)
		}
	}
	if !RelaySpanServer.Valid() || RelaySpanKind("SERVER").Valid() || !RelayStatusUnset.Valid() || RelaySpanStatus("failed").Valid() {
		t.Error("closed sets")
	}
}

// The answer's JSON is the contract's: three attribute maps by value type, each left out when empty.
func TestRelaySpansJSON(t *testing.T) {
	b, err := json.Marshal(RelaySpans{Spans: []RelaySpan{{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "1111111111111111",
		ParentID: "00f067aa0ba902b7", Name: "message.node", Kind: RelaySpanServer, Start: 1, End: 2, Status: RelayStatusOK,
		Ints: map[string]int64{"persona.node.t.input_written": 9}}}, Dropped: 3})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"spans":[{"trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","span_id":"1111111111111111","parent_id":"00f067aa0ba902b7",` +
		`"name":"message.node","kind":"server","start":1,"end":2,"status":"ok","ints":{"persona.node.t.input_written":9}}],"dropped":3}`
	if string(b) != want {
		t.Errorf("JSON =\n%s, want\n%s", b, want)
	}
}
