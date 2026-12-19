package models

import (
	"encoding/json"
	"testing"
)

// The shared parser keeps the exact accepted shapes and error wording the root settings binding had.
func TestParseModelGroupValue(t *testing.T) {
	const label = "Information processing"
	parse := func(raw string) (ModelPatch, error) {
		return ParseModelGroupValue(json.RawMessage(raw), label)
	}
	patch, err := parse(`"launcher.x"`)
	if err != nil || string(patch.Provider) != `"launcher.x"` {
		t.Fatalf("provider string: patch=%+v err=%v", patch, err)
	}
	patch, err = parse(`null`)
	if err != nil || string(patch.Provider) != "null" || string(patch.Model) != "null" || string(patch.Effort) != "null" {
		t.Fatalf("null reset: patch=%+v err=%v", patch, err)
	}
	patch, err = parse(`{"model":"m","effort":"high"}`)
	if err != nil || string(patch.Model) != `"m"` || string(patch.Effort) != `"high"` {
		t.Fatalf("object: patch=%+v err=%v", patch, err)
	}
	for _, bad := range []string{
		``,
		`42`,
		`{"revision":1}`,
		`{"permission_mode":"x"}`,
		`{"provider":"a"} trailing`,
		`{"unknown":1}`,
		`nope`,
	} {
		if _, err := parse(bad); err == nil {
			t.Fatalf("ParseModelGroupValue(%q) accepted invalid value", bad)
		}
	}
	// A provider-only object is valid and must parse without error.
	if _, err := parse(`{"provider":"a"}`); err != nil {
		t.Fatalf("provider-only object rejected: %v", err)
	}
}
