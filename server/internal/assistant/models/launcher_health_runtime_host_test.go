package models

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// agyRouteError is the root's (launcher_health_runtime_test, kept there for the root's own tests).
const agyRouteError = `API Error: 400 no account match for model example-model`

// launcherHealthRuntimeHub is launcherHealthHub whose machines also list agy and dsh, and whose main chat runs on agy.
func launcherHealthRuntimeHub(t *testing.T) (*Component, *serviceHost) {
	t.Helper()
	s, f := launcherHealthHubL2(t)
	f.mu.Lock()
	f.launcherList = []proto.Launcher{{Name: "work"}, agyRuntimeLauncher, dshRuntimeLauncher}
	f.mu.Unlock()
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.agy"})
	return s, f
}

// The main chat's launcher is a runtime's (agy) and failed on the main chat's computer 45 minutes ago (#10369): the
// periodic round checks it again like any launcher, once per interval, through launchers.check; a failure says it still
// fails now, and a pass clears it. A runtime's launcher the main chat and Agents do not run on is still never checked,
// nor is agy where it never failed, and the record a pass leaves stays without being checked again.
func TestLauncherHealthRoundRechecksTheMainChatsRuntime(t *testing.T) {
	s, f := launcherHealthRuntimeHub(t)
	ctx := context.Background()
	long := time.Now().Add(-45 * time.Minute)
	s.RecordHealth(ctx, "server", "agy", HealthResult{Err: agyRouteError, Source: HealthSourceStart, At: long})
	s.RecordHealth(ctx, "server", "dsh", HealthResult{Err: agyRouteError, Source: HealthSourceStart, At: long})
	f.mu.Lock()
	f.checks["server/agy"] = proto.LauncherCheck{Agent: "agy", Error: agyRouteError}
	f.mu.Unlock()

	s.HealthRound(ctx, true)
	checked := checkedNow(f)
	if !slices.Contains(checked, "server/agy") || slices.Contains(checked, "server/dsh") ||
		slices.ContainsFunc(checked, func(c string) bool { return c == "l4/agy" || c == "box/agy" || c == "l4/dsh" || c == "box/dsh" }) {
		t.Fatalf("checked %v: want the failing main chat runtime launcher only, not other runtimes' nor agy where it never failed", checked)
	}
	r := healthState(s, "server", "agy")
	if !r.Unusable() || r.Kind != ErrKindModelRoute || r.Fails != 2 || r.Source != HealthSourceCheck || time.Since(r.CheckedAt) > time.Minute {
		t.Fatalf("a failing recheck should say it fails now: %+v", r)
	}

	n := len(checkedNow(f))
	s.HealthRound(ctx, true)
	if got := checkedNow(f)[n:]; slices.Contains(got, "server/agy") {
		t.Fatalf("rechecked within the interval: %v", got)
	}

	f.mu.Lock()
	delete(f.checks, "server/agy") // the account fixed
	f.mu.Unlock()
	editHealth(s, "server", "agy", func(r *LauncherHealth) {
		r.CheckedAt = time.Now().Add(-DefaultHealthInterval - time.Minute)
	})
	s.HealthRound(ctx, true)
	if r := healthState(s, "server", "agy"); r.State != HealthOK || r.Fails != 0 || r.Source != HealthSourceCheck {
		t.Fatalf("a passing recheck should clear the record: %+v", r)
	}

	editHealth(s, "server", "agy", func(r *LauncherHealth) {
		r.CheckedAt = time.Now().Add(-DefaultHealthInterval - time.Minute)
	})
	n = len(checkedNow(f))
	s.HealthRound(ctx, true)
	if got := checkedNow(f)[n:]; slices.Contains(got, "server/agy") {
		t.Fatalf("a runtime's launcher that works was checked again: %v", got)
	}
	if r, ok := s.LauncherHealth(ctx, "server", "agy"); !ok || r.State != HealthOK {
		t.Fatalf("the passing record should stay while the machine lists the launcher: %+v %v", r, ok)
	}
}

// A round keeps old runtime records for inspection. Only current failures of launchers the round covers can
// start repair or acquire a blocked reason, including when no repair agent is configured (#14600).
func TestLauncherHealthRoundRepairsOnlyCurrentEligibleFailures(t *testing.T) {
	s, f := launcherHealthRuntimeHub(t)
	ctx := context.Background()
	now := time.Now()
	records := []struct {
		machine, launcher string
		age               time.Duration
	}{
		{"server", "dsh", 7 * time.Hour}, // expired and outside periodic checks
		{"l4", "dsh", time.Minute},       // current, outside periodic checks
		{"box", "agy", 7 * time.Hour},    // eligible main chat runtime, expired
	}
	for _, tc := range records {
		s.RecordHealth(ctx, tc.machine, tc.launcher, HealthResult{Err: agyRouteError, Source: HealthSourceStart, At: now.Add(-tc.age)})
	}

	s.HealthRound(ctx, true)
	checked := checkedNow(f)
	for _, tc := range records {
		r := healthState(s, tc.machine, tc.launcher)
		if r.State != HealthFailing || !r.CheckedAt.Equal(now.Add(-tc.age)) || r.BlockedReason != "" || r.Repairs != 0 ||
			slices.Contains(checked, tc.machine+"/"+tc.launcher) {
			t.Errorf("%s/%s should keep its recorded failure: %+v, checked %v", tc.machine, tc.launcher, r, checked)
		}
	}
	if r := healthState(s, "l4", "work"); r.State != HealthBlocked || r.BlockedReason == "" {
		t.Errorf("current failure of a checked launcher should still enter repair: %+v", r)
	}
}

// Agents' default launcher is a runtime's too: its failure is rechecked the same way; the main chat's launcher, not
// failing anywhere, is not checked.
func TestLauncherHealthRoundRechecksAgentsDefaultRuntime(t *testing.T) {
	s, f := launcherHealthRuntimeHub(t)
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.dsh"})
	ctx := context.Background()
	s.RecordHealth(ctx, "box", "dsh", HealthResult{Err: agyRouteError, Source: HealthSourceStart, At: time.Now().Add(-time.Hour)})

	s.HealthRound(ctx, true)
	checked := checkedNow(f)
	if !slices.Contains(checked, "box/dsh") || slices.ContainsFunc(checked, func(c string) bool { return c == "server/dsh" || c == "l4/dsh" || strings.HasSuffix(c, "/agy") }) {
		t.Fatalf("checked %v: want only dsh where it failed", checked)
	}
	if r := healthState(s, "box", "dsh"); r.State != HealthOK {
		t.Fatalf("a passing recheck should clear Agents' default: %+v", r)
	}
}

// "Check now" of the main chat's runtime launcher (POST /api/v1/launchers/health/check?launcher=agy) checks it while it
// fails, with the periodic checks off as by default, and answers its new record. Asked for by name, a runtime's launcher
// the machine lists is checked whatever its record says (#14534): agy once it works, dsh that nobody runs on.
func TestLauncherHealthCheckNowRechecksTheMainChatsRuntime(t *testing.T) {
	s, f := launcherHealthRuntimeHub(t)
	f.mu.Lock()
	f.hello.Agents.LauncherHealth.Enabled = nil
	f.mu.Unlock()
	ctx := context.Background()
	s.RecordHealth(ctx, "server", "agy", HealthResult{Err: agyRouteError, Source: HealthSourceStart, At: time.Now().Add(-45 * time.Minute)})
	s.RecordHealth(ctx, "server", "dsh", HealthResult{Err: agyRouteError, Source: HealthSourceStart})

	var out struct {
		Records []LauncherHealth `json:"records"`
	}
	if err := json.Unmarshal(postJSON(t, s, "/api/v1/launchers/health/check?machine=server&launcher=agy"), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Records) != 1 || out.Records[0].Launcher != "agy" || out.Records[0].State != HealthOK {
		t.Fatalf("check now of agy: %+v", out.Records)
	}
	if r := healthState(s, "server", "agy"); r.State != HealthOK {
		t.Fatalf("record after check now: %+v", r)
	}

	n := len(checkedNow(f))
	for _, launcher := range []string{"agy", "dsh"} {
		if err := json.Unmarshal(postJSON(t, s, "/api/v1/launchers/health/check?machine=server&launcher="+launcher), &out); err != nil {
			t.Fatal(err)
		}
		if len(out.Records) != 1 || out.Records[0].Launcher != launcher || out.Records[0].State != HealthOK {
			t.Fatalf("check now of %s: %+v", launcher, out.Records)
		}
	}
	if got := checkedNow(f)[n:]; !slices.Equal(got, []string{"server/agy", "server/dsh"}) {
		t.Fatalf("checked %v: want the two launchers asked for, once each", got)
	}
	if r := healthState(s, "server", "dsh"); r.State != HealthOK {
		t.Fatalf("a passing check now should clear dsh's record: %+v", r)
	}
}

// The case #14534 met: agy is neither the main chat's nor the Agents' launcher, and a failed start left it failing.
// "Test again" checks it and answers its new record (still failing, then passing); a check of one launcher keeps the
// records of the others the machine lists, checked or not, and drops only those of a launcher it no longer lists.
func TestLauncherHealthCheckNowChecksAnyListedRuntimeLauncher(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	f.mu.Lock()
	f.launcherList = []proto.Launcher{{Name: "work"}, agyRuntimeLauncher, dshRuntimeLauncher}
	f.hello.Agents.LauncherHealth.Enabled = nil
	f.checks["server/agy"] = proto.LauncherCheck{Agent: "agy", Error: "Method not found: session/set_mode"}
	f.mu.Unlock()
	ctx := context.Background()
	s.RecordHealth(ctx, "server", "agy", HealthResult{Err: "Method not found: session/set_mode", Source: HealthSourceStart, At: time.Now().Add(-30 * time.Minute)})
	s.RecordHealth(ctx, "server", "dsh", HealthResult{Err: agyRouteError, Source: HealthSourceStart})
	s.RecordHealth(ctx, "server", "gone", HealthResult{Err: agyRouteError, Source: HealthSourceStart})

	check := func() []LauncherHealth {
		t.Helper()
		var out struct {
			Records []LauncherHealth `json:"records"`
		}
		if err := json.Unmarshal(postJSON(t, s, "/api/v1/launchers/health/check?machine=server&launcher=agy"), &out); err != nil {
			t.Fatal(err)
		}
		return out.Records
	}
	got := check()
	if len(got) != 1 || got[0].Launcher != "agy" || got[0].State == HealthOK || got[0].Kind != ErrKindCLIOutdated || got[0].Source != HealthSourceCheck {
		t.Fatalf("test again of a failing agy: %+v", got)
	}
	if r, ok := s.LauncherHealth(ctx, "server", "dsh"); !ok || !r.Unusable() {
		t.Fatalf("checking agy dropped dsh's record, which the machine still lists: %+v %v", r, ok)
	}
	if r, ok := s.LauncherHealth(ctx, "server", "gone"); ok {
		t.Fatalf("the record of a launcher the machine no longer lists stayed: %+v", r)
	}

	f.mu.Lock()
	delete(f.checks, "server/agy") // agy updated
	f.mu.Unlock()
	if got := check(); len(got) != 1 || got[0].State != HealthOK {
		t.Fatalf("test again of a fixed agy: %+v", got)
	}
	if r := healthState(s, "server", "agy"); r.State != HealthOK || r.Unusable() {
		t.Fatalf("a passing test again should clear agy's record: %+v", r)
	}
	if checked := checkedNow(f); slices.ContainsFunc(checked, func(c string) bool { return c != "server/agy" }) {
		t.Fatalf("checked %v: test again of agy checks agy alone", checked)
	}
}
