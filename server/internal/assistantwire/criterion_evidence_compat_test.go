package assistantwire

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/wireids"
)

func TestCriterionEvidenceTypedIDsPreserveWireBytes(t *testing.T) {
	const artifactJSON = `{"kind":"image","path":"/tmp/preview.png","machine_id":"node-a"}`
	var artifact CriterionArtifact
	if err := json.Unmarshal([]byte(artifactJSON), &artifact); err != nil {
		t.Fatal(err)
	}
	if artifact.MachineID != wireids.MachineID("node-a") {
		t.Fatalf("machine identity changed: %q", artifact.MachineID)
	}
	encoded, err := json.Marshal(artifact)
	if err != nil || string(encoded) != artifactJSON {
		t.Fatalf("legacy artifact changed: %s, %v", encoded, err)
	}
	for _, raw := range []string{
		`{"machine_id":"node-a","session_id":"session-b","text":"Report"}`,
		`{"machine_id":"","session_id":"","text":"Report"}`,
	} {
		var source TodoClosingProducts
		if err := json.Unmarshal([]byte(raw), &source); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(source)
		if err != nil || string(encoded) != raw {
			t.Fatalf("legacy source changed: %s, %v", encoded, err)
		}
	}
}

func TestCriterionObservedStatePreservesKnownAndFutureValues(t *testing.T) {
	for _, state := range append(append([]CriterionObservedState{}, CriterionObservedStates...), CriterionObservedState("future-provider-state")) {
		raw := `{"kind":"pr","observed_state":"` + string(state) + `"}`
		var artifact CriterionArtifact
		if err := json.Unmarshal([]byte(raw), &artifact); err != nil {
			t.Fatal(err)
		}
		if artifact.ObservedState != state || artifact.ObservedState.Valid() != (state != "future-provider-state") {
			t.Fatalf("observation changed: %+v", artifact)
		}
		encoded, err := json.Marshal(artifact)
		if err != nil || string(encoded) != raw {
			t.Fatalf("observation bytes changed: %s, %v", encoded, err)
		}
	}
	for _, raw := range []string{`{"kind":"pr"}`, `{"kind":"pr","observed_state":""}`} {
		var artifact CriterionArtifact
		if err := json.Unmarshal([]byte(raw), &artifact); err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(artifact)
		if err != nil || string(encoded) != `{"kind":"pr"}` {
			t.Fatalf("absent observation became a verdict: %s, %v", encoded, err)
		}
	}
}
