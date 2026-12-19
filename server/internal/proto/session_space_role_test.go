package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// A session's space role is the pane listing's string on the wire (#24420): "home" on a session in the computer's home
// space, left out on any other; a role this side does not know reads as an ordinary space.
func TestSessionSpaceRoleWire(t *testing.T) {
	home := Session{SessionID: "s1", SpaceID: "w3", SpaceName: "Persona ~/", SpaceRole: SessionSpaceHome}
	b, err := json.Marshal(home)
	if err != nil || !strings.Contains(string(b), `"space_role":"home"`) {
		t.Fatalf("home: %s %v", b, err)
	}
	if b, _ := json.Marshal(Session{SessionID: "s2", SpaceID: "w1"}); strings.Contains(string(b), "space_role") {
		t.Fatalf("an ordinary space has a role: %s", b)
	}
	for raw, want := range map[string]SessionSpaceRole{
		`{"session_id":"s1","space_role":"home"}`:        SessionSpaceHome,
		`{"session_id":"s1","space_role":"future-role"}`: SessionSpaceOrdinary,
		`{"session_id":"s1","space_role":""}`:            SessionSpaceOrdinary,
		`{"session_id":"s1"}`:                            SessionSpaceOrdinary,
	} {
		var s Session
		if err := json.Unmarshal([]byte(raw), &s); err != nil || s.SpaceRole != want {
			t.Errorf("%s: %v %v, want %v", raw, s.SpaceRole, err, want)
		}
	}
	if SessionSpaceRoleOf(PaneSpaceRoleHome).PaneSpaceRole() != PaneSpaceRoleHome || SessionSpaceRoleOf("future-role") != SessionSpaceOrdinary {
		t.Error("the role does not follow the listing's")
	}
}
