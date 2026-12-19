package ownconfig_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/ownconfig"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// kb.history in manager.json: off unless enabled, sources in the order written, profiles and overrides read.
func TestHistoryConfigFromManagerJSON(t *testing.T) {
	var c ownconfig.Config
	raw := `{"kb":{"history":{"enabled":true,"sources":{"zeta":{"profile":"standard","needs_search_index":false,"interval_seconds":[4,9]},"alpha":{"page_limit":5,"quiet_hours":2}}}}}`
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	h := c.Over(assistantwire.Hello{}).KB.History
	if !h.On() || len(h.Sources) != 2 || h.Sources[0].Name != "zeta" || h.Sources[1].Name != "alpha" {
		t.Fatalf("history %+v", h)
	}
	// The paces the profiles and overrides give are the knowledge-history module's (kbhistory.TestPaceFromManagerJSON).
	if h.Sources[0].SearchIndexNeeded() || !h.Sources[1].SearchIndexNeeded() {
		t.Fatalf("needs_search_index %+v", h.Sources)
	}
	back, err := json.Marshal(h)
	if err != nil || !strings.HasPrefix(string(back), `{"enabled":true,"sources":{"zeta":`) {
		t.Fatalf("written back %s %v", back, err)
	}
	for _, off := range []string{`{"kb":{}}`, `{"kb":{"history":{"sources":{"x":{}}}}}`} {
		var c ownconfig.Config
		if err := json.Unmarshal([]byte(off), &c); err != nil {
			t.Fatal(err)
		}
		if c.Over(assistantwire.Hello{}).KB.History.On() {
			t.Fatalf("%s is on", off)
		}
	}
	for _, bad := range []string{`{"batch_calls":[9,3]}`, `{"interval_seconds":-5}`, `{"rest_minutes":[-1,3]}`, `{"slow_factor":-2}`} {
		if err := json.Unmarshal([]byte(`{"kb":{"history":{"sources":{"x":`+bad+`}}}}`), &c); err == nil {
			t.Fatalf("%s was taken", bad)
		}
	}
}
