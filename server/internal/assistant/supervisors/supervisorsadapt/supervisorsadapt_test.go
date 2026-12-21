package supervisorsadapt_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisorsadapt"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
)

// fixtures are stored records as the store writes them; each replays through Restore and Store unchanged. Add the
// records a real store holds, written as json.Marshal writes them.
var fixtures = []string{
	`{"id":"lead-space-1","scope":"space","space_slug":"space-alpha"}`,
	`{"id":"conversation-1","scope":"direction"}`,
}

func TestFixturesReplayUnchanged(t *testing.T) {
	for _, fixture := range fixtures {
		var r supervisorsadapt.Record
		if err := json.Unmarshal([]byte(fixture), &r); err != nil {
			t.Fatal(err)
		}
		x := domaintest.Ok(t, supervisorsadapt.Restore(r))
		got, err := json.Marshal(supervisorsadapt.Store(x))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != fixture {
			t.Errorf("replayed\n%s\nas\n%s", fixture, got)
		}
	}
}

func TestRestoreRefusesWhatTheStoreCannotHold(t *testing.T) {
	r := supervisorsadapt.Record{ID: "conversation-1", Scope: "from a newer peer"}
	got := domaintest.Fails(t, supervisorsadapt.Restore(r))
	if want := "invalid supervisors.seat.no_scope scope"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSupervisorBindings(t *testing.T) {
	for _, r := range []supervisorsadapt.Record{
		{ID: "side-1", Scope: "space"},
		{ID: "side-1", Scope: "space", Space: "space-alpha", MachineID: "node-a"},
		{ID: "side-1", Scope: "space", Space: "space-alpha", Outside: json.RawMessage(`{}`)},
		{ID: "side-1", Scope: "direction", Space: "space-alpha"},
	} {
		if supervisorsadapt.Restore(r).IsOk() {
			t.Fatalf("accepted %+v", r)
		}
	}
}
