package assistantwire

import (
	"encoding/json"
	"testing"
)

func TestLabChoiceJSON(t *testing.T) {
	for raw, want := range map[string]LabChoice{"null": LabUnset, "false": LabOff, "true": LabOn} {
		var got LabChoice
		if err := json.Unmarshal([]byte(raw), &got); err != nil || got != want {
			t.Fatalf("decode %s: got %v, %v", raw, got, err)
		}
		b, err := json.Marshal(got)
		if err != nil || string(b) != raw {
			t.Fatalf("encode %v: got %s, %v", got, b, err)
		}
	}
	var choice LabChoice
	for _, raw := range []string{"1", `"true"`, "{}", "[]"} {
		if err := json.Unmarshal([]byte(raw), &choice); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := json.Marshal(LabChoice(99)); err == nil {
		t.Fatal("encoded an unknown choice")
	}
}
