package wire

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestModelCompleteTemperaturePointerPreservesZero pins the x-go-pointer
// contract: a nil temperature is omitted from JSON, while an explicit 0 is
// serialized as "temperature":0 instead of being swallowed by omitempty and
// must decode back to a non-nil 0.0 so the hub can tell "deterministic" from
// "provider default".
func TestModelCompleteTemperaturePointerPreservesZero(t *testing.T) {
	messages := []ModelMessage{{Role: ModelRoleUser, Content: "hi"}}

	t.Run("nil omits the field", func(t *testing.T) {
		data, err := json.Marshal(ModelCompleteParams{Messages: messages})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if strings.Contains(string(data), `"temperature"`) {
			t.Fatalf("nil temperature must be omitted, got %s", data)
		}
		var decoded map[string]any
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if _, present := decoded["temperature"]; present {
			t.Fatalf("temperature present in decoded map: %s", data)
		}
	})

	t.Run("explicit zero serializes and round-trips", func(t *testing.T) {
		zero := 0.0
		data, err := json.Marshal(ModelCompleteParams{Messages: messages, Temperature: &zero})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !strings.Contains(string(data), `"temperature":0`) {
			t.Fatalf("explicit 0 must serialize as \"temperature\":0, got %s", data)
		}

		var decoded ModelCompleteParams
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if decoded.Temperature == nil {
			t.Fatalf("decoded Temperature is nil, want non-nil 0.0")
		}
		if *decoded.Temperature != 0.0 {
			t.Fatalf("decoded Temperature = %v, want 0.0", *decoded.Temperature)
		}
	})
}
