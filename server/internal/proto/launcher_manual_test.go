package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestProviderModelManualWireRoundTrip guards the provenance marker the provider wizard persists for
// rows typed by hand (#22753): it must cross the launcher save body into the stored model list and
// come back in the launcher view so web reconciliation keeps the row across save/reopen.
func TestProviderModelManualWireRoundTrip(t *testing.T) {
	var m ProviderModel
	if err := json.Unmarshal([]byte(`{"id":"hand-typed","manual":true}`), &m); err != nil {
		t.Fatalf("unmarshal manual marker: %v", err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal model with manual marker: %v", err)
	}
	if !strings.Contains(string(b), `"manual":true`) {
		t.Fatalf("manual provenance did not survive the ProviderModel wire round-trip: %s", b)
	}

	// Discovered rows and records written before the field existed omit the marker.
	plain, err := json.Marshal(ProviderModel{ID: "discovered"})
	if err != nil {
		t.Fatalf("marshal plain model: %v", err)
	}
	if strings.Contains(string(plain), "manual") {
		t.Fatalf("zero manual marker must be omitted with omitempty: %s", plain)
	}
}
