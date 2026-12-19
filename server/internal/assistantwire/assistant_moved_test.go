package assistantwire_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestA2AExplicitEmptyScopeSurvivesJSON(t *testing.T) {
	cfg := assistantwire.A2AConfig{Machines: []string{}}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var decoded assistantwire.A2AConfig
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.Machines == nil || len(decoded.Machines) != 0 {
		t.Fatalf("empty scope reverted to defaults: %s %v", raw, err)
	}
}
