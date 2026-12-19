package assistantwire_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestOwnerLinesWire(t *testing.T) {
	checkMethodWire[assistantwire.OwnerLinesRequest, assistantwire.OwnerLinesResponse](t, assistantwire.OwnerLinesMethod,
		"agents.owner_lines",
		`{"lines":[{"session_id":"11111111-2222-3333-4444-555555555555","item":"u1#0","at":"2026-12-04T08:00:00Z",`+
			`"runtime":"claude","workspace":"lanes","tab":"lane-a","cwd":"/code/example","title":"Fix the build",`+
			`"text":"please fix the build","typed_turn":true,"marks":["send_route","queued"],"client_msg_id":"c-1"},`+
			`{"session_id":"11111111-2222-3333-4444-555555555555","item":"u2#0","at":"2026-12-04T08:00:05Z","text":"lane a: done",`+
			`"typed_turn":true,"search":"complete","sender":{"key":"u2#0","session":"66666666-7777-8888-9999-000000000000",`+
			`"tool":"Bash","pane":"w1:p2","delay_ms":1200}}]}`,
		`{"taken":1}`)
	checkJSONRoundTrip[assistantwire.OwnerLine](t, `{"session_id":"s1","item":"line3#0","at":"2026-12-04T08:00:00Z","text":"hi"}`)
}

func TestOwnerLineMarksKnown(t *testing.T) {
	for _, m := range []assistantwire.OwnerLineMark{assistantwire.OwnerLineMarkPeer, assistantwire.OwnerLineMarkEnvelope,
		assistantwire.OwnerLineMarkInjected, assistantwire.OwnerLineMarkNotification, assistantwire.OwnerLineMarkWake,
		assistantwire.OwnerLineMarkSupervision, assistantwire.OwnerLineMarkBot, assistantwire.OwnerLineMarkSendRoute,
		assistantwire.OwnerLineMarkQueued, assistantwire.OwnerLineMarkProgram} {
		if !m.Known() {
			t.Errorf("%q is not known", m)
		}
	}
	if assistantwire.OwnerLineMark("from_a_newer_node").Known() {
		t.Error("a mark this build does not know reads as known")
	}
	if !assistantwire.OwnerLineSearchComplete.Known() || !assistantwire.OwnerLineSearchIncomplete.Known() ||
		assistantwire.OwnerLineSearch("partial").Known() {
		t.Error("the search outcomes read wrong")
	}
}
