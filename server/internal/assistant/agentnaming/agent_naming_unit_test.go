package agentnaming

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The naming tests that go into the agent naming component with its code (#7891): the receipt's card match and its
// ledger snapshot, and what a started session carries.

func TestAgentAutonameReceiptOriginalTwoFieldCardLayouts(t *testing.T) {
	for _, input := range []string{
		`{"machine":"mac","session_id":"target-agent"}`,
		`{ "session_id": "target-agent", "machine": "mac" }`,
		"{\n  \"session_id\":\"target-agent\",\n  \"machine\":\"mac\"\n}",
	} {
		if !autonameReceiptTargetInput(json.RawMessage(input), "mac", "target-agent") {
			t.Fatalf("a valid original two-field card did not match: %s", input)
		}
	}
	for _, input := range []string{
		`{"machine":"other","session_id":"target-agent"}`,
		`{"machine":"mac","session_id":"target-a"}`,
		`{"machine":"mac","session_id":"target-agent","since":"2026-11-14T08:35:48Z"}`,
		`{"machine":"mac","session_id":"target-agent","extra":true}`,
		`{"machine":"mac"}`,
		`{`,
		`[]`,
		`{"machine":"mac","session_id":"target-agent"} {}`,
	} {
		if autonameReceiptTargetInput(json.RawMessage(input), "mac", "target-agent") {
			t.Fatalf("an invalid or different target matched: %s", input)
		}
	}
}

func TestAgentAutonameReceiptLedgerReadFailureAndCorruption(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ledger string
		fail   bool
	}{
		{"read failure", "", true},
		{"corrupt ledger", "{", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := platformtest.NewBase(t)
			st := base.MemStore()
			if tc.fail {
				st.FailKey(LedgerKey, errors.New("ledger unavailable"))
			} else {
				st.SetRaw(LedgerKey, []byte(tc.ledger))
			}
			s := New(fakeHost{base})
			if _, err := s.autonameReceiptNaming(t.Context(), "mac", "target-agent"); err == nil {
				t.Fatal("a failed or corrupt ledger was presented as a usable naming snapshot")
			}
			if puts := st.Puts(); puts != 0 {
				t.Fatalf("a read wrote settings: %d", puts)
			}
		})
	}
}

// What the hub reports is at most what the manager reads of it.
func TestAStartedSessionCarriesWhatTheManagerReads(t *testing.T) {
	if assistantwire.StartedNameFromRunes < FirstRunes {
		t.Fatalf("started sessions carry %d runes, the manager reads %d", assistantwire.StartedNameFromRunes, FirstRunes)
	}
}
