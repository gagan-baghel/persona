package assistantwire

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestTaskContractSamplesRoundTrip(t *testing.T) {
	raw, err := os.ReadFile("../../../spec/fixtures/task-contracts/wire.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name     string `json:"name"`
			Schema   string `json:"schema"`
			Expected struct {
				Definition string          `json:"definition"`
				Value      json.RawMessage `json:"value"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	definitions := map[string]map[string]func() any{
		"task-core": taskCoreDefs, "task-wait": taskWaitDefs, "task-external-run": taskExternalRunDefs, "todo-view": todoViewDefs,
	}
	for _, sample := range fixture.Cases {
		t.Run(sample.Name, func(t *testing.T) {
			makeValue := definitions[sample.Schema][sample.Expected.Definition]
			if makeValue == nil {
				t.Fatalf("unknown definition %s in %s", sample.Expected.Definition, sample.Schema)
			}
			wire := makeValue()
			decoder := json.NewDecoder(bytes.NewReader(sample.Expected.Value))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(wire); err != nil {
				t.Fatal(err)
			}
			out, err := json.Marshal(wire)
			if err != nil {
				t.Fatal(err)
			}
			var want, got any
			if err := json.Unmarshal(sample.Expected.Value, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("round trip changed the value\ngot  %s\nwant %s", out, sample.Expected.Value)
			}
		})
	}
}

func TestTaskContractEnumsPreserveUnknownValues(t *testing.T) {
	const future = `"new_value"`
	for _, value := range []interface{ Valid() bool }{new(CoreTaskPhase), new(TaskWaitKind), new(TaskExternalRunStatus)} {
		if err := json.Unmarshal([]byte(future), value); err != nil {
			t.Fatalf("decode %T: %v", value, err)
		}
		if value.Valid() {
			t.Fatalf("%T recognized a value from a newer peer", value)
		}
		if out, err := json.Marshal(value); err != nil || string(out) != future {
			t.Fatalf("encode %T: got %s, %v", value, out, err)
		}
	}
}
