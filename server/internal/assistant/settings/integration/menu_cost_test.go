package integration_test

import (
	"flag"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"testing"
)

// The normal suite observes storage and hub effects. For private Manager calls,
// run TestHTTPMenuOnly with -covermode=atomic -coverpkg=./internal/assistant,./internal/assistant/settings,./internal/assistant/models
// and -args -menu-counters. A fresh test process isolates each set of entry counts.
var menuCounters = flag.Bool("menu-counters", false, "check Manager propagation with atomic Go coverage")

func menuCalls(t *testing.T, run string) map[string]int {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run="+run, "-test.gocoverdir="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", run, err, out)
	}
	dump, err := exec.CommandContext(t.Context(), "go", "tool", "covdata", "debugdump", "-i="+dir).Output()
	if err != nil {
		t.Fatal(err)
	}
	first := regexp.MustCompile(`(?m)^Func: (.+)\nSrcfile: .+\nLiteral: false\n0: .* = ([0-9]+)$`)
	calls := make(map[string]int)
	for _, match := range first.FindAllSubmatch(dump, -1) {
		count, err := strconv.Atoi(string(match[2]))
		if err != nil {
			t.Fatal(err)
		}
		calls[string(match[1])] += count
	}
	return calls
}

func checkMenuPropagation(t *testing.T) {
	t.Helper()
	for _, tc := range []struct {
		run           string
		edits, events int
	}{
		{"^TestHTTPMenuOnly$/^enable$", 1, 1},
		{"^TestHTTPMenuOnly$/^explicit_off$", 1, 1},
		{"^TestHTTPMenuOnly$/^reset$", 1, 1},
		{"^TestHTTPMenuOnly$/^repeat$", 1, 0},
		{"^TestMCPMenuApproval$/^single$", 1, 1},
		{"^TestMCPMenuAutomaticAndUndo$", 2, 2},
	} {
		calls := menuCalls(t, tc.run)
		for name, want := range map[string]int{
			"*Service.updateProfile": tc.edits, "broadcastSettingsChanged": tc.events,
			"*Service.settingsChanged": 0, "*Service.ProfileChanged": 0,
			"Expire": 0, "Invalidate": 0, "expireLocked": 0, "*Service.publishSnapshot": 0,
			"*Component.InvalidateLauncherListCache": 0, "*Service.syncAgyIdleCompactionToNodes": 0,
			"*Service.transcriptionSettingsChanged": 0, "*Service.revalidateFailedStartDeferrals": 0,
			"*Service.resumeSetupRelays": 0, "*Service.releaseOwnerAgentCards": 0,
			"*Service.syncAutoSupervision": 0, "*Service.rescheduleSupervision": 0,
			"*Service.todosChanged": 0, "*Service.refreshTodoSupervision": 0, "*Service.syncCodexGoalsForTask": 0,
		} {
			if got, found := calls[name]; !found || got != want {
				t.Errorf("%s %s: observed=%t calls=%d, want %d", tc.run, name, found, got, want)
			}
		}
		t.Logf("%s: profile edits=%d events=%d", tc.run, calls["*Service.updateProfile"], calls["broadcastSettingsChanged"])
	}
}
