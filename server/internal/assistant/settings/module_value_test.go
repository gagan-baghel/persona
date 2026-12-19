package settings

import (
	"encoding/json"
	"testing"
)

func TestModuleValueNullIsNeverSet(t *testing.T) {
	var v struct {
		Module ModuleValue `json:"module,omitempty"`
	}
	for _, stored := range []string{`{"stalled_minutes":25}`, "false"} {
		raw := `{"module":` + stored + `}`
		if err := json.Unmarshal([]byte(raw), &v); err != nil || string(v.Module) != stored {
			t.Fatalf("value read as %q (%v)", v.Module, err)
		}
		if got, err := json.Marshal(v); err != nil || string(got) != raw {
			t.Fatalf("value written as %s (%v)", got, err)
		}
	}
	if err := json.Unmarshal([]byte(`{"module":null}`), &v); err != nil || v.Module != nil {
		t.Fatalf("null read as %q (%v)", v.Module, err)
	}
	if got, err := json.Marshal(v); err != nil || string(got) != `{}` {
		t.Fatalf("a never-set value was written: %s (%v)", got, err)
	}
}
