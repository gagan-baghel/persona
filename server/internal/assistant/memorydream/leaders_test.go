package memorydream

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/supervisors/supervisionstore"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestLeaderProgressKeyIsScopedPerSession(t *testing.T) {
	if got := LeaderProgressKey("leader-a"); got != ProgressKey+".leader.leader-a" {
		t.Fatalf("leader key = %q", got)
	}
	if LeaderProgressKey("a") == LeaderProgressKey("b") || LeaderProgressKey("a") == ProgressKey {
		t.Fatal("leader watermark keys must be distinct from each other and from the main key")
	}
}

func TestPreferencesUsesPerScopeProgressKey(t *testing.T) {
	store := make(preferencesTestStore)
	mainBefore := Progress{Machine: "server", Session: "main", Seq: 1, CheckedAt: time.Now().Add(-48 * time.Hour)}
	leaderBefore := Progress{Machine: "server", Session: "leader-1", Seq: 2, CheckedAt: time.Now().Add(-48 * time.Hour)}
	if err := store.PutSetting(t.Context(), ProgressKey, mainBefore); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSetting(t.Context(), LeaderProgressKey("leader-1"), leaderBefore); err != nil {
		t.Fatal(err)
	}
	h := &preferencesTestHost{page: Page{Items: []proto.Item{
		{Seq: 3, Role: "user", Kind: proto.KindText, Text: "Leader correction"},
	}}}
	p := PreferencesOn(store, h).WithProgressKey(LeaderProgressKey("leader-1"))
	p.Run(t.Context(), "server", "leader-1", "/home/example", "default")

	var mainGot Progress
	if ok, err := store.Setting(t.Context(), ProgressKey, &mainGot); err != nil || !ok {
		t.Fatalf("read main progress: ok=%v err=%v", ok, err)
	}
	if mainGot.Seq != 1 || mainGot.Session != "main" {
		t.Fatalf("main checkpoint must be untouched by a leader pass: %+v", mainGot)
	}
	var leaderGot Progress
	if ok, err := store.Setting(t.Context(), LeaderProgressKey("leader-1"), &leaderGot); err != nil || !ok {
		t.Fatalf("read leader progress: ok=%v err=%v", ok, err)
	}
	if leaderGot.Seq != 3 || leaderGot.Session != "leader-1" {
		t.Fatalf("leader checkpoint = %+v, want seq 3 session leader-1", leaderGot)
	}
	if h.generated != 1 {
		t.Fatalf("leader pass should call the model once, got %d", h.generated)
	}
}

func TestSelectDreamLeadersFiltersAndCaps(t *testing.T) {
	same := func(a, b string) bool { return a == b }
	busy := map[string]bool{"busy": true}
	isBusy := func(s string) bool { return busy[s] }
	in := []dreamLeaderTarget{
		{machine: "mac", session: "online-a", online: true},
		{machine: "mac", session: "online-b", online: true},
		{machine: "mac", session: "online-c", online: true}, // capped
		{machine: "mac", session: "main", online: true},     // excluded: main
		{machine: "mac", session: "offline", online: false}, // excluded
		{machine: "other", session: "remote", online: true}, // excluded: different machine
		{machine: "mac", session: "busy", online: true},     // excluded: busy
		{machine: "", session: "no-machine", online: true},  // excluded
	}
	got := selectDreamLeaders(in, "main", "mac", same, isBusy)
	if len(got) != maxLeaderDreamPasses {
		t.Fatalf("selected %d leaders, want cap %d: %+v", len(got), maxLeaderDreamPasses, got)
	}
	if got[0].session != "online-a" || got[1].session != "online-b" {
		t.Fatalf("unexpected selection order: %+v", got)
	}
}

func TestCheckpointKeyForRunScopesLeaderRecovery(t *testing.T) {
	main := "main-chat"
	mainRun := Run{Change: &Change{Progress: &Progress{Session: main}}}
	if got := checkpointKeyForRun(mainRun, main); got != ProgressKey {
		t.Fatalf("main run key = %q, want %q", got, ProgressKey)
	}
	leaderRun := Run{Change: &Change{Progress: &Progress{Session: "leader-9"}}}
	if got := checkpointKeyForRun(leaderRun, main); got != LeaderProgressKey("leader-9") {
		t.Fatalf("leader run key = %q", got)
	}
	noProgress := Run{}
	if got := checkpointKeyForRun(noProgress, main); got != ProgressKey {
		t.Fatalf("run without progress key = %q, want %q", got, ProgressKey)
	}
}

func TestLeadersSwitchDefaultsOff(t *testing.T) {
	ctx := context.Background()
	if leadersEnabled(ctx, nil) {
		t.Fatal("nil store must default the leader switch off")
	}
	store := make(preferencesTestStore)
	if leadersEnabled(ctx, store) {
		t.Fatal("missing key must default off")
	}
	if err := store.PutSetting(ctx, LeadersSwitchKey, true); err != nil {
		t.Fatal(err)
	}
	if !leadersEnabled(ctx, store) {
		t.Fatal("explicit true must enable the switch")
	}
}

// legacyRootSeatMapping is the exact pre-sink root mapping (memorydream_wire.go at the commit before the logic moved
// into this package), reduced to the seat→machine decision. It is the parity oracle: leaderTargetsFromSeats must
// enumerate the same ids and machines for the same directory records.
func legacyRootSeatMapping(seats []supervisionstore.Record, main, assistantMachine string, directionMachine func(context.Context, string) string) []dreamLeaderTarget {
	out := make([]dreamLeaderTarget, 0, len(seats))
	for _, seat := range seats {
		if seat.ID == "" || seat.ID == main || !seat.IsDirection() || len(seat.Outside) > 0 {
			continue
		}
		machine := seat.MachineID
		if machine == "" {
			machine = directionMachine(context.Background(), seat.ID)
		}
		if machine == "" {
			machine = assistantMachine
		}
		out = append(out, dreamLeaderTarget{machine: machine, session: seat.ID})
	}
	return out
}

// TestLeaderTargetsFromSeatsMatchesRootFiltering is the parity/negative-case check the task requires: the component
// mapping must admit exactly the direction seats the root used to admit and reject every seat that the shared
// supervised directory / scope rules exclude (main chat, space supervisor, outside direction, empty id). The safety
// filtering itself stays inside supervisionstore (the root constructs one Directory with its restricted closure);
// here we assert the scope and machine mapping on the records that directory returns, against the literal old root
// mapping as an oracle.
func TestLeaderTargetsFromSeatsMatchesRootFiltering(t *testing.T) {
	resolve := func(_ context.Context, id string) string {
		switch id {
		case "dir-resolved":
			return "resolved-host"
		case "dir-c", "dir-empty":
			return ""
		default:
			t.Fatalf("unexpected authoritative lookup for %q", id)
			return ""
		}
	}
	seats := []supervisionstore.Record{
		{ID: "dir-a", Scope: "direction", MachineID: "mac"},
		{ID: "dir-b", Scope: "direction", MachineID: "mac"},
		{ID: "main", Scope: "direction", MachineID: "mac"},                                      // excluded: main chat
		{ID: "space-1", Scope: "space", MachineID: "mac"},                                       // excluded: space supervisor
		{ID: "outside-1", Scope: "direction", MachineID: "mac", Outside: json.RawMessage(`{}`)}, // excluded: outside
		{ID: "", Scope: "direction", MachineID: "mac"},                                          // excluded: empty id
		{ID: "dir-c", Scope: "direction"},                                                       // empty projection: resolver returns "" → assistant machine
		{ID: "dir-resolved", Scope: "direction"},                                                // empty projection: authoritative lookup wins
		{ID: "dir-empty", Scope: "direction"},                                                   // empty projection + empty lookup → assistant machine
	}
	b := Binding{main: "main", machine: "mac", leaderMachine: resolve}
	got := leaderTargetsFromSeats(context.Background(), seats, b)
	want := legacyRootSeatMapping(seats, "main", "mac", resolve)
	if len(got) != len(want) {
		t.Fatalf("component mapped %d targets %+v, oracle %d %+v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parity mismatch at %d: component %+v, legacy root %+v", i, got[i], want[i])
		}
	}
	wantMachines := map[string]string{
		"dir-a": "mac", "dir-b": "mac", "dir-c": "mac",
		"dir-resolved": "resolved-host", "dir-empty": "mac",
	}
	if len(got) != len(wantMachines) {
		t.Fatalf("targets = %+v, want exactly %v", got, wantMachines)
	}
	for _, target := range got {
		if wantMachines[target.session] != target.machine {
			t.Fatalf("target %+v has unexpected machine", target)
		}
	}
}
