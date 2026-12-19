package updatelayers

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func mgr(id string, online bool, s *assistantwire.SwitchStatus) ManagerInput {
	return NewManagerInput(id, "name-"+id, online, s)
}

// hubIn is the hub's own update in state, with no versions or degradations.
func hubIn(state string, busy ...assistantwire.SwitchRef) HubInput {
	return NewHubInput(state, assistantwire.SwitchVersion{}, assistantwire.SwitchVersion{}, busy, nil)
}

func find(t *testing.T, l assistantwire.UpdateLayers, id string) assistantwire.UpdateLayer {
	t.Helper()
	it, ok := Find(l, id)
	if !ok {
		t.Fatalf("no item %q in %+v", id, l.Items)
	}
	return it
}

func TestBuildMergesThreeLayersInOrder(t *testing.T) {
	sw := &assistantwire.SwitchStatus{State: assistantwire.SwitchWaiting, Since: t0,
		Target:   assistantwire.SwitchVersion{Version: "2.0", Build: 20},
		Blockers: []assistantwire.SwitchBlock{{Code: "voice_call", Count: 1}}, Degraded: []string{"voice_deferred"}}
	l := Build(t0, "ep", 1, assistantwire.SwitchVersion{Version: "2.0", Build: 20},
		hubIn("idle"),
		[]ManagerInput{mgr("b", true, sw), mgr("a", true, nil)},
		[]NodeInput{NewNodeInput("n2", "", "transferring", 0), NewNodeInput("n1", "", "", 2)})
	var order []string
	for _, it := range l.Items {
		order = append(order, it.Layer+"/"+string(it.ID))
	}
	want := "hub/hub manager/a manager/b node/n1 node/n2"
	if strings.Join(order, " ") != want {
		t.Fatalf("order = %v, want %s", order, want)
	}
	if got := find(t, l, "b"); got.State != StateWaiting || got.To.Build != 20 || len(got.Degraded) != 1 {
		t.Fatalf("manager b = %+v", got)
	}
	if got := find(t, l, "n1"); got.State != StateNotNeeded || len(got.Blockers) != 1 || got.Blockers[0].Code != "legacy_runners" {
		t.Fatalf("node n1 = %+v", got)
	}
	if got := find(t, l, "n2"); got.State != StatePreparing {
		t.Fatalf("node n2 = %+v", got)
	}
	if l.Overall != StateWaiting {
		t.Fatalf("overall = %s, want waiting (the most severe item)", l.Overall)
	}
}

func TestMissingSwitchDegradesToNotNeededWithCode(t *testing.T) {
	l := Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("idle"), []ManagerInput{mgr("old", true, nil)}, nil)
	it := find(t, l, "old")
	if it.State != StateNotNeeded || it.Error == nil || it.Error.Code != "no_switch_report" {
		t.Fatalf("online manager without a switch object = %+v", it)
	}
}

func TestOfflineManagerIsBlocked(t *testing.T) {
	l := Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("idle"), []ManagerInput{mgr("gone", false, nil)}, nil)
	it := find(t, l, "gone")
	if it.State != StateBlocked || it.Error == nil || it.Error.Code != "offline" || it.Blockers[0].Code != "other" {
		t.Fatalf("offline manager = %+v", it)
	}
	if l.Overall != StateBlocked {
		t.Fatalf("overall = %s", l.Overall)
	}
}

func TestUnknownStatesAreBlockedNotGuessed(t *testing.T) {
	sw := &assistantwire.SwitchStatus{State: "warp_drive"}
	l := Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("mystery"),
		[]ManagerInput{mgr("m", true, sw)}, []NodeInput{NewNodeInput("n", "", "levitating", 0)})
	for _, id := range []string{HubID, "m", "n"} {
		if it := find(t, l, id); it.State != StateBlocked || it.Blockers[0].Code != "other" {
			t.Fatalf("%s = %+v, want blocked with an other blocker", id, it)
		}
	}
}

func TestUnknownCodesAndDegradationsAreDropped(t *testing.T) {
	sw := &assistantwire.SwitchStatus{State: assistantwire.SwitchPending,
		Blockers: []assistantwire.SwitchBlock{{Code: "new_future_code", Count: 3}},
		Degraded: []string{"voice_cut", "not_a_code", "voice_cut"}}
	it := find(t, Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("idle"), []ManagerInput{mgr("m", true, sw)}, nil), "m")
	if it.Blockers[0].Code != "other" || it.Blockers[0].Count != 3 {
		t.Fatalf("blocker = %+v", it.Blockers)
	}
	if len(it.Degraded) != 1 || it.Degraded[0] != "voice_cut" {
		t.Fatalf("degraded = %v", it.Degraded)
	}
}

func TestRedactedHasNoTitlesOrRefs(t *testing.T) {
	sw := &assistantwire.SwitchStatus{State: assistantwire.SwitchWaiting,
		Blockers: []assistantwire.SwitchBlock{{Code: "conversation_turn", Count: 2, Refs: []assistantwire.SwitchRef{
			{Kind: "conversation", ID: "conv-1", Title: "SECRET-TITLE"}}}}}
	l := Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("idle", assistantwire.SwitchRef{Kind: "conversation", ID: "hubconv", Title: "HUB-SECRET"}),
		[]ManagerInput{mgr("m", true, sw)}, nil)
	b, err := json.Marshal(Redact(l))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"SECRET-TITLE", "HUB-SECRET", "conv-1", "hubconv", `"refs"`, `"title"`} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("redacted projection leaks %q: %s", secret, b)
		}
	}
	if !strings.Contains(string(b), `"count":2`) {
		t.Fatalf("counts missing: %s", b)
	}
	full, _ := json.Marshal(l)
	if !strings.Contains(string(full), "SECRET-TITLE") || !strings.Contains(string(full), "HUB-SECRET") {
		t.Fatalf("the detail lost its titles: %s", full)
	}
}

func TestRefsAreCappedAtFive(t *testing.T) {
	var refs []assistantwire.SwitchRef
	for i := 0; i < 9; i++ {
		refs = append(refs, assistantwire.SwitchRef{Kind: "conversation", ID: "c"})
	}
	sw := &assistantwire.SwitchStatus{State: assistantwire.SwitchWaiting,
		Blockers: []assistantwire.SwitchBlock{{Code: "conversation_turn", Count: 9, Refs: refs}}}
	it := find(t, Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("idle"), []ManagerInput{mgr("m", true, sw)}, nil), "m")
	if len(it.Blockers[0].Refs) != 5 || it.Blockers[0].Count != 9 {
		t.Fatalf("refs = %d, count = %d", len(it.Blockers[0].Refs), it.Blockers[0].Count)
	}
}

func TestRedactSwitchKeepsCodesAndCounts(t *testing.T) {
	r := RedactSwitch(assistantwire.SwitchStatus{State: assistantwire.SwitchDraining,
		Blockers: []assistantwire.SwitchBlock{{Code: "hub_request", Count: 4, Refs: []assistantwire.SwitchRef{{ID: "x", Title: "T"}}}}})
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "\"T\"") || strings.Contains(string(b), `"x"`) || !strings.Contains(string(b), `"count":4`) {
		t.Fatalf("RedactSwitch = %s", b)
	}
}

func TestEqualIgnoresGeneratedAtAndRevision(t *testing.T) {
	a := Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("idle"), nil, nil)
	b := Build(t0.Add(time.Minute), "ep", 7, assistantwire.SwitchVersion{}, hubIn("idle"), nil, nil)
	if !Equal(a, b) {
		t.Fatal("same status at another time is not equal")
	}
	c := Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("failed"), nil, nil)
	if Equal(a, c) {
		t.Fatal("a changed hub state is equal")
	}
}

func TestStampKeepsSinceUntilStateChanges(t *testing.T) {
	var s Since
	items := []assistantwire.UpdateLayer{{Layer: LayerHub, ID: HubID, State: StatePreparing}}
	s.Stamp(items, t0)
	if !items[0].Since.Equal(t0) {
		t.Fatalf("first since = %v", items[0].Since)
	}
	items = []assistantwire.UpdateLayer{{Layer: LayerHub, ID: HubID, State: StatePreparing}}
	s.Stamp(items, t0.Add(time.Minute))
	if !items[0].Since.Equal(t0) {
		t.Fatalf("since moved without a state change: %v", items[0].Since)
	}
	items = []assistantwire.UpdateLayer{{Layer: LayerHub, ID: HubID, State: StateSwitching}}
	s.Stamp(items, t0.Add(2*time.Minute))
	if !items[0].Since.Equal(t0.Add(2 * time.Minute)) {
		t.Fatalf("since after a state change = %v", items[0].Since)
	}
}

func TestSummaryListsEachItem(t *testing.T) {
	l := Build(t0, "ep", 1, assistantwire.SwitchVersion{}, hubIn("updated"), []ManagerInput{mgr("m", false, nil)}, nil)
	s := Summarize(l)
	if len(s) != 2 || s[0].State != StateSwitched || s[1].State != StateBlocked {
		t.Fatalf("summary = %+v", s)
	}
}
