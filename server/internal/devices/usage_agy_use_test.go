package devices

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func agyUseAccount(id string, launchers map[string][]string, windows ...proto.UsageWindow) proto.UsageAccount {
	return proto.UsageAccount{
		ID: id, Provider: "antigravity", Name: "Google AI Ultra", Local: true, Windows: windows,
		MachineLaunchers: launchers,
	}
}

func TestAgyAccountsInUseTellsActiveStandbyAndCooling(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	soon, later, past := now.Add(40*time.Minute), now.Add(3*time.Hour), now.Add(-time.Minute)
	window := func(model string, minutes int, used float64, reset *time.Time) proto.UsageWindow {
		return proto.UsageWindow{Label: proto.WindowLabel(minutes), WindowMinutes: minutes, UsedPercent: used, ResetsAt: reset, Model: model}
	}
	accounts := []proto.UsageAccount{
		// Working on the desk, read on the laptop too.
		agyUseAccount("work", map[string][]string{"desk": {"agy@work"}, "laptop": {"agy"}},
			window("Gemini Models", 300, 40, &later)),
		// Signed in, quota left, nobody on it.
		agyUseAccount("home", map[string][]string{"desk": {"agy@home"}},
			window("Gemini Models", 300, 10, &later), window("Claude and GPT models", 10080, 99, &later)),
		// Every quota used up: back when the first one resets (Claude and GPT's 7d at `soon`, Gemini's latest at `later`).
		agyUseAccount("spare", map[string][]string{"desk": {"agy@spare"}},
			window("Gemini Models", 300, 100, &soon), window("Gemini Models", 10080, 100, &later),
			window("Claude and GPT models", 10080, 100, &soon)),
		// Only Gemini used up: still usable for Claude and GPT, so waiting rather than cooling.
		agyUseAccount("half", map[string][]string{"desk": {"agy@half"}},
			window("Gemini Models", 300, 100, &later), window("Claude and GPT models", 300, 20, &later)),
		// A window already past its reset does not keep it cooling.
		agyUseAccount("reset", map[string][]string{"desk": {"agy@reset"}}, window("Gemini Models", 300, 100, &past)),
		// Read only through a wrapper script: not an account the computer signs in to itself.
		agyUseAccount("wrapped", map[string][]string{"desk": {"agy-acct"}}, window("Gemini Models", 300, 100, &later)),
		{ID: "codex", Provider: "codex", Local: true, MachineLaunchers: map[string][]string{"desk": {"codex"}}},
	}
	before := slices.Clone(accounts)
	active := func(machineID string, launchers []string) (string, bool) {
		names := map[string]string{"desk": "Desk", "laptop": "Laptop"}
		return names[machineID], machineID == "desk" && slices.Contains(launchers, "agy@work")
	}
	got := agyAccountsInUse(accounts, active, now)

	want := map[string]*proto.UsageAccountUse{
		"work":  {State: proto.UsageAccountActive, ActiveOn: []string{"Desk"}},
		"home":  {State: proto.UsageAccountStandby},
		"spare": {State: proto.UsageAccountCooling, CoolingUntil: &soon},
		"half":  {State: proto.UsageAccountStandby},
		"reset": {State: proto.UsageAccountStandby},
	}
	for _, a := range got {
		w := want[a.ID]
		if w == nil {
			if a.Use != nil {
				t.Errorf("%s: use %+v, want none", a.ID, a.Use)
			}
			continue
		}
		if a.Use == nil || a.Use.State != w.State || !slices.Equal(a.Use.ActiveOn, w.ActiveOn) ||
			(a.Use.CoolingUntil == nil) != (w.CoolingUntil == nil) ||
			a.Use.CoolingUntil != nil && !a.Use.CoolingUntil.Equal(*w.CoolingUntil) {
			t.Errorf("%s: use %+v, want %+v", a.ID, a.Use, w)
		}
	}
	for i := range before {
		if accounts[i].Use != nil || before[i].Use != nil {
			t.Fatal("the usage manager's own list was changed")
		}
	}
}

func TestAgyAccountsInUseActiveAccountStillSaysWhenItCools(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	reset := now.Add(time.Hour)
	accounts := []proto.UsageAccount{agyUseAccount("work", map[string][]string{"desk": {"agy@work"}, "box": {"agy@work"}},
		proto.UsageWindow{Label: "5h", WindowMinutes: 300, UsedPercent: 100, ResetsAt: &reset})}
	got := agyAccountsInUse(accounts, func(machineID string, _ []string) (string, bool) {
		return strings.ToUpper(machineID), true
	}, now)
	use := got[0].Use
	if use == nil || use.State != proto.UsageAccountActive || !slices.Equal(use.ActiveOn, []string{"BOX", "DESK"}) ||
		use.CoolingUntil == nil || !use.CoolingUntil.Equal(reset) {
		t.Fatalf("use %+v", use)
	}
}

// The answer marks accounts after same-account rows fold and their launchers are known, with the sessions the hub
// holds for each computer, and says nothing of an account's identity it did not say before.
func TestUsageAnswerMarksAgyAccountsFromHubSessions(t *testing.T) {
	d := newTestDevices(t)
	m := newMachine(d, MachineConfig{ID: "box1", Name: "Desk", Kind: "ssh"})
	d.addEntry(m)
	m.mu.Lock()
	m.sessions = []proto.Session{
		{SessionID: "s1", Launcher: "agy@work", Status: proto.StatusWorking},
		{SessionID: "s2", Launcher: "agy@home", Status: proto.StatusIdle},
		{SessionID: "s3", Launcher: "claude", Status: proto.StatusWorking},
	}
	m.mu.Unlock()
	now := time.Now().UTC()
	reset := now.Add(2 * time.Hour)
	read := func(id, source, launcher string, used float64) proto.UsageAccount {
		return proto.UsageAccount{
			ID: id, Provider: "antigravity", Name: "Google AI Ultra", Local: true, Machines: []string{"Desk"}, SampledAt: now,
			Windows: []proto.UsageWindow{{Label: "5h", WindowMinutes: 300, UsedPercent: used, ResetsAt: &reset, Model: "Gemini Models"}},
			LocalReadings: []proto.UsageAccount{{Origin: "box1/source/" + source,
				MachineLaunchers: map[string][]string{"box1": {launcher}}}},
		}
	}
	answer := d.usageAnswer([]proto.UsageAccount{
		read("a", "agy-profile:work", "agy@work", 30),
		read("b", "agy-profile:home", "agy@home", 5),
		read("c", "agy-profile:spare", "agy@spare", 100),
	}, nil, now)
	raw, err := json.Marshal(answer["accounts"])
	if err != nil {
		t.Fatal(err)
	}
	var got []struct {
		ID  string `json:"id"`
		Use *struct {
			State        string     `json:"state"`
			ActiveOn     []string   `json:"active_on"`
			CoolingUntil *time.Time `json:"cooling_until"`
		} `json:"use"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	states := map[string]string{}
	for _, a := range got {
		if a.Use == nil {
			t.Fatalf("%s has no use: %s", a.ID, raw)
		}
		states[a.ID] = a.Use.State
		if a.ID == "a" && !slices.Equal(a.Use.ActiveOn, []string{"Desk"}) {
			t.Fatalf("active on %v", a.Use.ActiveOn)
		}
		if a.ID == "c" && (a.Use.CoolingUntil == nil || !a.Use.CoolingUntil.Equal(reset)) {
			t.Fatalf("cooling until %v, want %v", a.Use.CoolingUntil, reset)
		}
	}
	if states["a"] != "active" || states["b"] != "standby" || states["c"] != "cooling" {
		t.Fatalf("states %v", states)
	}
	if strings.Contains(string(raw), "agy-profile:") {
		t.Fatalf("the answer leaked a node source key: %s", raw)
	}
}
