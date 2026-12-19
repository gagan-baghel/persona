package assistantwire

import (
	"encoding/json"
	"testing"
)

func TestAutoFreshSegmentPatchEnabledJSON(t *testing.T) {
	for _, tt := range []struct {
		name, input, output string
		enabled             AutoFreshSegmentEnabled
	}{
		{"omitted", `{}`, `{}`, AutoFreshSegmentEnabledUnset},
		{"null", `{"enabled":null}`, `{}`, AutoFreshSegmentEnabledUnset},
		{"off", `{"enabled":false}`, `{"enabled":false}`, AutoFreshSegmentEnabledOff},
		{"on", `{"enabled":true}`, `{"enabled":true}`, AutoFreshSegmentEnabledOn},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var patch AutoFreshSegmentPatch
			if err := strictDecode(t, []byte(tt.input), &patch); err != nil || patch.Enabled != tt.enabled {
				t.Fatalf("decode %s: enabled %v, error %v, want %v", tt.input, patch.Enabled, err, tt.enabled)
			}
			if b, err := json.Marshal(patch); err != nil || string(b) != tt.output {
				t.Fatalf("encode %s: got %s, error %v, want %s", tt.input, b, err, tt.output)
			}
		})
	}
	for _, invalid := range []string{`"true"`, `0`, `{}`, `[]`} {
		if err := strictDecode(t, []byte(`{"enabled":`+invalid+`}`), &AutoFreshSegmentPatch{}); err == nil {
			t.Errorf("accepted invalid enabled value %s", invalid)
		}
	}
	if _, err := json.Marshal(AutoFreshSegmentPatch{Enabled: AutoFreshSegmentEnabled(3)}); err == nil {
		t.Error("encoded an unknown enabled state")
	}
}
