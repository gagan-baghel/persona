package assistantwire

import (
	"encoding/json"
	"testing"
)

// The organize window is a closed set: 6, 12 and 24 hours decode to themselves, any other number to the unknown window
// the route refuses, and what is not a whole number does not decode (#33538).
func TestConversationOrganizeWindowIsClosed(t *testing.T) {
	for raw, want := range map[string]ConversationOrganizeWindow{
		`6`: ConversationOrganizeWindow6h, `12`: ConversationOrganizeWindow12h, `24`: ConversationOrganizeWindow24h,
		`0`: ConversationOrganizeWindowUnknown, `7`: ConversationOrganizeWindowUnknown, `48`: ConversationOrganizeWindowUnknown,
		`-6`: ConversationOrganizeWindowUnknown,
	} {
		var in ConversationOrganizeRequest
		if err := json.Unmarshal([]byte(`{"hours":`+raw+`}`), &in); err != nil || in.Hours != want {
			t.Errorf("hours %s: got %v %v, want %v", raw, in.Hours, err, want)
		}
	}
	for _, raw := range []string{`"6"`, `6.5`, `true`} {
		var in ConversationOrganizeRequest
		if err := json.Unmarshal([]byte(`{"hours":`+raw+`}`), &in); err == nil {
			t.Errorf("hours %s decoded to %v", raw, in.Hours)
		}
	}
	if ConversationOrganizeWindow12h.Duration().Hours() != 12 || ConversationOrganizeWindowUnknown.Duration() != 0 {
		t.Error("durations")
	}
	if out, _ := json.Marshal(ConversationOrganizeProposal{Hours: ConversationOrganizeWindow24h}); string(out) != `{"hours":24,"considered":0,"groups":null}` {
		t.Errorf("the proposal's window is still a number of hours: %s", out)
	}
}
