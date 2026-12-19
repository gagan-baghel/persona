package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// pointDefaultAt is the root's pointDefaultAt (launcher_health_test, kept there for the root's own tests): name made
// the launcher Model settings › Agents runs with no pick, and the machine made to list it: every other launcher is
// then one the pickers may hide.
func pointDefaultAt(t *testing.T, s *Component, f *serviceHost, name string) {
	t.Helper()
	f.mu.Lock()
	if !slices.ContainsFunc(f.launcherList, func(l proto.Launcher) bool { return l.Name == name }) {
		f.launcherList = append(f.launcherList, proto.Launcher{Name: name})
	}
	f.mu.Unlock()
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher." + name})
}

// unavailableAt is the root's unavailableAt (launcher_health_test, kept there for the root's own tests): what GET path
// lists off (`unavailable`), by name, asked in lang, as the root's ServeHTTP hands the request to the routes.
func unavailableAt(t *testing.T, s *Component, path, lang string) map[string]UnavailableLauncher {
	t.Helper()
	var body struct {
		Unavailable []UnavailableLauncher `json:"unavailable"`
	}
	r := httptest.NewRequest("GET", path, nil)
	r.Header.Set("Accept-Language", lang)
	w := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	out := map[string]UnavailableLauncher{}
	for _, u := range body.Unavailable {
		out[u.Name] = u
	}
	return out
}

// A launcher that is not the configured default is hidden while its latest check fails, and comes back when one passes.
func TestPickerHidesAFailedLauncherThatIsNotTheDefault(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	pointDefaultAt(t, s, f, "other")
	f.mu.Lock()
	f.checks["l4/work"] = proto.LauncherCheck{Error: `API Error: 401 invalid api key`}
	f.mu.Unlock()
	s.HealthRound(context.Background(), true)
	if names := launcherNamesAt(t, s, "/api/v1/machines/l4/launchers"); slices.Contains(names, "work") {
		t.Fatalf("picker offers a launcher that failed its check: %v", names)
	}
	delete(f.checks, "l4/work")
	postJSON(t, s, "/api/v1/launchers/health/check?machine=l4&launcher=work")
	if names := launcherNamesAt(t, s, "/api/v1/machines/l4/launchers"); !slices.Contains(names, "work") {
		t.Fatalf("picker still hides the launcher that works again: %v", names)
	}
}

// New Agent lists a launcher whose latest check failed as unavailable, with why, instead of leaving it out (#14535): the
// failure's class on that computer and the record's line, in the request's language, under code launcher_unhealthy; it
// stays out of the launchers (and so of the presets). It goes back to the launchers when a check passes. The configured
// default stays listed with its record, never in both; the main chat also lists failed launchers as unavailable.
func TestNewAgentListsAFailedLauncherAsUnavailable(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	pointDefaultAt(t, s, f, "other")
	f.mu.Lock()
	f.launcherList = append(f.launcherList, proto.Launcher{Name: "agy", Source: "antigravity", Agent: "agy", DisplayName: "Antigravity"})
	f.checks["l4/work"] = proto.LauncherCheck{Error: "API Error: 401 invalid api key"}
	f.mu.Unlock()
	ctx := context.Background()
	s.HealthRound(ctx, true)
	s.RecordHealth(ctx, "l4", "agy", HealthResult{Err: "Method not found: session/set_mode", Source: HealthSourceStart})

	for _, tc := range []struct{ lang, work, agy string }{
		{"en", "Its key or sign-in was rejected in its last check on l4: API Error: 401 invalid api key",
			"Its CLI on l4 is too old. Update it, then test it again: Method not found: session/set_mode"},
		{"zh-Hans", "在 l4 上的上次检查里，Key 或登录被拒绝了：API Error: 401 invalid api key",
			"l4 上的命令行工具版本太旧，更新后再测一次：Method not found: session/set_mode"},
		{"ja", "l4 での前回のチェックで、キーまたはサインインが拒否されました：API Error: 401 invalid api key",
			"l4 の CLI のバージョンが古すぎます。更新してからもう一度テストしてください：Method not found: session/set_mode"},
	} {
		got := unavailableAt(t, s, "/api/v1/machines/l4/launchers", tc.lang)
		work, agy := got["work"], got["agy"]
		if work.Code != UnavailableUnhealthy || work.Kind != "launcher" || work.Reason != tc.work {
			t.Errorf("%s: work: %+v", tc.lang, work)
		}
		if agy.Code != UnavailableUnhealthy || agy.Agent != "agy" || agy.DisplayName != "Antigravity" || agy.Reason != tc.agy {
			t.Errorf("%s: agy: %+v", tc.lang, agy)
		}
	}
	if names := launcherNamesAt(t, s, "/api/v1/machines/l4/launchers?purpose=agent.new"); slices.Contains(names, "work") || slices.Contains(names, "agy") {
		t.Fatalf("New Agent offers a launcher that failed its check: %v", names)
	}
	if got := unavailableAt(t, s, "/api/v1/machines/l4/launchers?purpose=agent.new", "en"); got["work"].Code != UnavailableUnhealthy {
		t.Fatalf("purpose=agent.new does not list work as unavailable: %+v", got)
	}
	if got := unavailableAt(t, s, "/api/v1/machines/l4/launchers?purpose=assistant", "en"); got["work"].Code != UnavailableUnhealthy {
		t.Fatalf("the main chat omitted the failed compatible launcher: %+v", got)
	}
	if got := unavailableAt(t, s, "/api/v1/machines/server/launchers", "en"); len(got) != 0 {
		t.Fatalf("a computer whose launchers all work lists some as unavailable: %+v", got)
	}

	f.mu.Lock()
	delete(f.checks, "l4/work")
	f.mu.Unlock()
	postJSON(t, s, "/api/v1/launchers/health/check?machine=l4&launcher=work")
	if names := launcherNamesAt(t, s, "/api/v1/machines/l4/launchers"); !slices.Contains(names, "work") {
		t.Fatalf("a launcher that works again is not offered: %v", names)
	}
	if got := unavailableAt(t, s, "/api/v1/machines/l4/launchers", "en"); got["work"].Name != "" {
		t.Fatalf("a launcher that works again is still unavailable: %+v", got["work"])
	}

	// the configured default keeps its row and record, and is not listed off as well
	pointDefaultAt(t, s, f, "agy")
	if names := launcherNamesAt(t, s, "/api/v1/machines/l4/launchers"); !slices.Contains(names, "agy") {
		t.Fatalf("the configured default is not listed: %v", names)
	}
	if got := unavailableAt(t, s, "/api/v1/machines/l4/launchers", "en"); got["agy"].Name != "" {
		t.Fatalf("the configured default is listed off as well: %+v", got["agy"])
	}
}

// The failure classes each have their words; a class the picker has none for says the check failed, and a long record
// line is clipped to one short line.
func TestUnhealthyUnavailableWordsEachClass(t *testing.T) {
	long := strings.Repeat("x", 400) + "\nsecond line"
	got := UnhealthyUnavailable(i18n.En, "box", []UnhealthyLauncher{
		{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "a"}, AgentType: "codex"}, Record: LauncherHealth{Kind: ErrKindUsageLimit}},
		{ConfiguredLauncher: assistantwire.ConfiguredLauncher{Launcher: proto.Launcher{Name: "b"}}, Record: LauncherHealth{Kind: "something_new", Error: long}},
	})
	if len(got) != 2 || got[0].Reason != "Reached its subscription usage limit on box" || got[0].Agent != "codex" {
		t.Fatalf("usage limit: %+v", got)
	}
	if !strings.HasPrefix(got[1].Reason, "Failed its last check on box: xxx") || strings.Contains(got[1].Reason, "\n") || len([]rune(got[1].Reason)) > 200 {
		t.Fatalf("unknown class with a long line: %q", got[1].Reason)
	}
	for _, kind := range []string{ErrKindAuth, ErrKindModelRoute, ErrKindCLIOutdated, ErrKindTimeout, ErrKindUsageLimit, ErrKindUpstream, ErrKindOnboarding, ErrKindOther} {
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			if text := i18n.T(lang, UnhealthyReasonKey(kind), i18n.Args{"machine": "box"}); !strings.Contains(text, "box") || strings.Contains(text, "unhealthy_") {
				t.Errorf("%s %s: %q", kind, lang, text)
			}
		}
	}
}

// A launcher never checked is offered as before (#4437): no result is not a failure, and the checks are off unless the
// manager turns them on.
func TestLauncherPickerKeepsWhatWasNeverChecked(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	f.mu.Lock()
	f.launcherList = append(f.launcherList, proto.Launcher{Name: "fresh"})
	f.mu.Unlock()
	// No round yet: nothing has a record, and none is hidden.
	if names := launcherNamesAt(t, s, "/api/v1/machines/server/launchers"); !slices.Contains(names, "fresh") {
		t.Fatalf("picker hides a launcher never checked: %v", names)
	}
	if r, ok := s.LauncherHealth(context.Background(), "server", "fresh"); ok {
		t.Fatalf("never checked, yet a record: %+v", r)
	}
}

// A health store that cannot be read hides nothing: the records are read lazily, so a hub that just restarted (or a
// database that is briefly away) must not empty the pickers (#4437).
func TestLauncherPickerHidesNothingWhenTheRecordsCannotBeRead(t *testing.T) {
	st := &platformtest.MemStore{}
	s, f := launcherHealthHubOnL2(t, func(t *testing.T, f *serviceHost) *Component { return newServiceOn(t, f, st) })
	pointDefaultAt(t, s, f, "other")
	f.checks["l4/work"] = proto.LauncherCheck{Error: `API Error: 400 Bare Claude model name cannot be routed`}
	s.HealthRound(context.Background(), true)
	if names := launcherNamesAt(t, s, "/api/v1/machines/l4/launchers"); slices.Contains(names, "work") {
		t.Fatalf("picker offers a launcher recorded as blocked: %v", names)
	}

	st.FailKey(LaunchersHealthKey, errors.New("database is restarting"))
	restarted, rf := launcherHealthHubOnL2(t, func(t *testing.T, f *serviceHost) *Component { return newServiceOn(t, f, st) })
	pointDefaultAt(t, restarted, rf, "other") // the fixture's own creation pointed it back at work
	if names := launcherNamesAt(t, restarted, "/api/v1/machines/l4/launchers"); !slices.Contains(names, "work") {
		t.Fatalf("an unreadable store hid the launcher: %v", names)
	}
}

// The launcher the configuration runs with no pick stays listed even when its latest check failed, with its record:
// the next start will use it, and the form must be able to say why it may fail instead of going silent (#4437).
func TestPickerKeepsTheConfiguredDefaultWithItsReason(t *testing.T) {
	s, _ := launcherHealthHubL2(t)
	s.HealthRound(context.Background(), true)
	var body struct {
		Launchers []LauncherWithHealth `json:"launchers"`
		Default   map[string]string    `json:"default"`
	}
	raw := getJSON(t, s, "/api/v1/machines/l4/launchers")
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body.Default["provider"] != "work" {
		t.Fatalf("the fixture's default is not work: %s", raw)
	}
	var kept *LauncherWithHealth
	for i, l := range body.Launchers {
		if l.Name == "work" {
			kept = &body.Launchers[i]
		}
	}
	if kept == nil || kept.Health == nil || kept.Health.State != HealthBlocked || kept.Health.Kind != ErrKindModelRoute {
		t.Fatalf("the configured default lost its reason: %s", raw)
	}
	// The same machine's main-chat list has no such default, so the failed launcher is hidden there.
	if names := launcherNamesAt(t, s, "/api/v1/machines/l4/launchers?purpose=assistant"); slices.Contains(names, "work") {
		t.Fatalf("the main chat's list offers the launcher that failed: %v", names)
	}
}

// The machines are checked spaces apart (healthStagger): every one runs the same probe prompt, and a model gateway
// that pins it to one upstream account serves a burst of them behind one another until each times out.
func TestLauncherHealthStaggersMachines(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	k := checkHooksOnL2(f)
	HealthStagger = 150 * time.Millisecond
	synctest.Test(t, func(t *testing.T) { s.HealthRound(context.Background(), true) }) // the gaps on the bubble's clock
	if len(k.checkedAt) != 3 {
		t.Fatalf("checked %v", f.checked)
	}
	for i := 1; i < len(k.checkedAt); i++ {
		if gap := k.checkedAt[i].Sub(k.checkedAt[i-1]); gap < 120*time.Millisecond { // a little under for waking from the timer
			t.Fatalf("checks %d and %d only %v apart; the machines are not staggered (%v)", i-1, i, gap, f.checked)
		}
	}
}

// A check that times out is asked once more at once: a gateway can leave one request silent while the account
// answers the next. Only a second timeout in a row is recorded; other errors are recorded without a second check.
func TestLauncherHealthRetriesATimeoutOnce(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	f.checks["server/work"] = proto.LauncherCheck{Error: "90 秒内没有回答；signal: killed"} // answers the next time
	f.checks["box/work"] = proto.LauncherCheck{Error: "90 秒内没有回答"}                   // silent twice
	k := checkHooksOnL2(f)
	k.onCheck = func(f *serviceHost) {
		if n := len(f.checked); n > 0 && f.checked[n-1] == "server/work" && slices.Contains(f.checked[:n-1], "server/work") {
			delete(f.checks, "server/work")
		}
	}
	s.HealthRound(context.Background(), true)
	count := func(key string) int {
		n := 0
		for _, c := range f.checked {
			if c == key {
				n++
			}
		}
		return n
	}
	if r := healthState(s, "server", "work"); r.State != HealthOK || r.Fails != 0 || count("server/work") != 2 {
		t.Fatalf("server: %+v after %d checks (%v)", r, count("server/work"), f.checked)
	}
	if r := healthState(s, "box", "work"); r.State != HealthFailing || r.Kind != ErrKindTimeout || r.Fails != 1 || count("box/work") != 2 {
		t.Fatalf("box: %+v after %d checks (%v)", r, count("box/work"), f.checked)
	}
	if r := healthState(s, "l4", "work"); r.Kind != ErrKindModelRoute || count("l4/work") != 1 {
		t.Fatalf("l4: %+v after %d checks (%v)", r, count("l4/work"), f.checked)
	}
}

// A CLI too old is the node's to update; the launcher checks again and works.
func TestLauncherHealthUpgradesTheCLI(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	f.checks["l4/work"] = proto.LauncherCheck{Agent: "claude", Error: "error: unknown option '--plugin-dir'"}
	k := checkHooksOnL2(f)
	k.repairRes = &proto.LauncherRepair{OK: true, Output: "Successfully updated"}
	k.onRepair = func(f *serviceHost) { delete(f.checks, "l4/work") }
	s.HealthRound(context.Background(), true)
	r := healthState(s, "l4", "work")
	if r.State != HealthOK || r.Repair == nil || r.Repair.Action != LauncherRepairUpgrade || !r.Repair.OK || len(k.repairs) != 1 || k.repairs[0]["action"] != "upgrade_cli" {
		t.Fatalf("%+v (repairs %v)", r, k.repairs)
	}
}

// A fresh usage limit waits for the recheck throttle (TestUsageLimitRuleUnknownResetIsRechecked: after it); a
// launcher missing from the terminal's shell cannot be rechecked in the probe's login shell, where it runs fine.
func TestLauncherHealthRecheckSkipsSpecialRecords(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	ctx := context.Background()
	s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "usage limit reached", Source: "check"})
	if r := healthState(s, "l4", "work"); r.Kind != ErrKindUsageLimit {
		t.Fatalf("seed usage_limit: %+v", r)
	}
	n := len(f.checked)
	if _, note, moved := s.HealthDetour(ctx, f.devices[1], "work"); !moved || !strings.Contains(note, "usage limit") {
		t.Fatalf("usage limit detour: moved=%v note=%q", moved, note)
	}
	if len(f.checked) != n {
		t.Fatalf("a usage limit was probed: %v", f.checked[n:])
	}

	editHealth(s, "l4", "work", func(r *LauncherHealth) {
		r.State, r.Kind, r.BlockedReason = HealthBlocked, ErrKindNotInTerminal, "the new tab's shell (bash) has no command work"
	})
	n = len(f.checked)
	if _, note, moved := s.HealthDetour(ctx, f.devices[1], "work"); !moved || !strings.Contains(note, ErrKindNotInTerminal) {
		t.Fatalf("terminal detour: moved=%v note=%q", moved, note)
	}
	if len(f.checked) != n {
		t.Fatalf("a terminal-shell record was probed: %v", f.checked[n:])
	}
}

// Two starts for the same failing launcher at once run one on-demand probe; the second waits for its answer.
func TestLauncherHealthRecheckSingleFlight(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	ctx := context.Background()
	s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "broken", Source: "check"})
	delete(f.checks, "l4/work") // the probe now succeeds; the stale record is what is wrong
	release, entered := make(chan struct{}), make(chan struct{})
	k := checkHooksOnL2(f)
	k.onCheck = func(*serviceHost) {
		close(entered)
		<-release
	}
	type answer struct {
		res     HealthResult
		got     bool
		checked bool
	}
	answers := make(chan answer, 2)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		r, g, c := s.RecheckLauncherNow(context.Background(), "l4", "work")
		answers <- answer{r, g, c}
	}()
	<-entered
	waitForT5(t, "the in-flight probe", func() bool {
		s.health.Mu.Lock()
		n := len(s.health.Recheck)
		s.health.Mu.Unlock()
		return n == 1
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		r, g, c := s.RecheckLauncherNow(context.Background(), "l4", "work")
		answers <- answer{r, g, c}
	}()
	// Both callers must be parked in recheckLauncherNow before the probe is allowed to finish, or the second one
	// could arrive after the cleanup and take the throttle branch instead of joining the probe.
	waitForT5(t, "the second caller to join the probe", func() bool {
		s.health.Mu.Lock()
		rc := s.health.Recheck[HealthKey("l4", "work")]
		joined := rc != nil && rc.Waiters >= 1
		s.health.Mu.Unlock()
		return joined
	})
	close(release)
	wg.Wait()
	for i := 0; i < 2; i++ {
		a := <-answers
		if !a.checked || !a.got || !a.res.Ok {
			t.Fatalf("caller %d got %+v", i, a)
		}
	}
	s.health.Mu.Lock()
	left := len(s.health.Recheck)
	s.health.Mu.Unlock()
	if left != 0 {
		t.Fatalf("in-flight entries left: %d", left)
	}
	f.mu.Lock()
	probes := 0
	for _, c := range f.checked {
		if c == "l4/work" {
			probes++
		}
	}
	f.mu.Unlock()
	if probes != 1 {
		t.Fatalf("probes ran: %d", probes)
	}
}

func TestLauncherHealthAfterStartError(t *testing.T) {
	for _, tc := range []struct {
		name, sessionID, code, message string
		state                          string
		checks                         int
	}{
		{"Paseo missing directory", "", "bad_request", "没有这个目录：~/missing", HealthOK, 0},
		{"invalid start parameters", "", "bad_request", "invalid start parameters", HealthOK, 0},
		{"Go node missing directory", "", "", "directory /home/me/missing does not exist", HealthOK, 0},
		{"native archive restore failed", "s1", "native_archive_failed", "Codex cannot restore its archived session", HealthOK, 0},
		{"native archive busy", "s1", "native_archive_busy", "the agent is working", HealthOK, 0},
		{"native archive live", "s1", "native_archive_live", "Codex still has this session open", HealthOK, 0},
		{"codex takeover refusal", "s1", "codex_takeover_writer_busy", "writer busy", HealthOK, 0},
		{"single-session uncoded resume failure", "s1", "", "Error: Failed to resume session from /tmp/rollout.jsonl: thread/resume failed: list_turns is not supported yet (code -32601)", HealthOK, 0},
		{"Paseo provider failed", "", "start_failed", "Provider unavailable", HealthFailing, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f := launcherHealthHubOnL2(t, newStorelessService)
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				before := s.RecordHealth(ctx, "l4", "work", HealthResult{Ok: true, Source: HealthSourceCheck})
				s.StartEnded(ctx, assistantwire.StartEnded{MachineID: "l4", SessionID: tc.sessionID, Launcher: "work", Code: tc.code, Error: tc.message})
				synctest.Wait()
				after := healthState(s, "l4", "work")
				if after.State != tc.state || tc.state == HealthOK && after.Rev != before.Rev {
					t.Fatalf("health after %q: %+v, want state %q (before: %+v)", tc.message, after, tc.state, before)
				}
				if got := checkedNow(f); len(got) != tc.checks {
					t.Fatalf("checks = %v, want %d", got, tc.checks)
				}
			})
		})
	}
}

// The main chat's menu follows the same rule as New Agent's (#4437): a launcher whose latest check failed is not
// offered there either, and comes back with a passing one.
func TestMainChatPickerHidesWhatFailed(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	pointDefaultAt(t, s, f, "other")
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.other"})
	s.HealthRound(context.Background(), true)
	const main = "/api/v1/machines/l4/launchers?purpose=assistant"
	if names := launcherNamesAt(t, s, main); slices.Contains(names, "work") {
		t.Fatalf("the main chat's menu offers the launcher that failed: %v", names)
	}
	delete(f.checks, "l4/work")
	postJSON(t, s, "/api/v1/launchers/health/check?machine=l4&launcher=work")
	if names := launcherNamesAt(t, s, main); !slices.Contains(names, "work") {
		t.Fatalf("the main chat's menu still hides the fixed launcher: %v", names)
	}
}

func TestAssistantPickerListsExhaustedLauncherWithReset(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	pointDefaultAt(t, s, f, "other")
	f.mu.Lock()
	f.launcherList = append(f.launcherList, proto.Launcher{Name: "work", Source: "claude", Agent: "claude", DisplayName: "Work", Assistant: true})
	f.mu.Unlock()
	ctx := context.Background()
	reset := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
	s.RecordHealth(ctx, "l4", "work", HealthResult{Err: "subscription usage limit", Kind: ErrKindUsageLimit, ResetsAt: &reset, Source: HealthSourceSession})
	for _, configured := range []string{"other", "work"} {
		setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher." + configured})
		path := "/api/v1/machines/l4/launchers?purpose=assistant"
		got := unavailableAt(t, s, path, "en")["work"]
		if got.Code != UnavailableUnhealthy || got.Agent != "claude" || got.ResetsAt == nil || !got.ResetsAt.Equal(reset) {
			t.Fatalf("default %s: missing exhausted launcher/reset: %+v", configured, got)
		}
		if slices.Contains(launcherNamesAt(t, s, path), "work") {
			t.Fatalf("default %s: exhausted launcher is selectable", configured)
		}
	}
}

func TestNativeNotLoggedInVsManagedAuthFailure(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["worker"] = nil
	f.devices = []assistantwire.Device{
		{ID: "worker", Name: "Worker", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.50"},
	}
	f.zshrc = map[string][]proto.Launcher{
		"worker": {
			{Name: "claude", Source: "builtin", Agent: "claude"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
			{Name: "agy", Source: "antigravity", Agent: "agy", BuiltinCompanion: true},
		},
	}
	f.checks = map[string]proto.LauncherCheck{
		"worker/claude": {Agent: "claude", Error: "Not logged in · Please run /login"},
		"worker/codex":  {Agent: "codex", NotLoggedIn: true, Error: "not logged in"},
		"worker/agy":    {Agent: "agy", Error: "⚠ UNAUTHENTICATED (code 401): Please sign in."},
		"worker/gw":     {Agent: "claude", Error: `API Error: 401 {"error":"invalid or missing API key"}`},
	}
	f.mu.Unlock()
	if err := s.PutSetting(ctx, LaunchersManagedKey, []StoredLauncher{{
		ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "claude-opus-5-5"},
		Share:           "all",
	}}); err != nil {
		t.Fatal(err)
	}

	s.HealthRound(ctx, true)
	// Also record a native agy failure directly (agy is a runtime launcher, so periodic round skips until asked/failed).
	s.RecordHealth(ctx, "worker", "agy", HealthResult{Agent: "agy", Err: "⚠ UNAUTHENTICATED (code 401): Please sign in.", Source: HealthSourceCheck})

	for _, tc := range []struct {
		launcher string
		channel  string
	}{
		{"claude", "native:claude"},
		{"codex", "native:codex"},
		{"agy", "native:agy"},
	} {
		r, ok := s.LauncherHealth(ctx, "worker", tc.launcher)
		if !ok {
			t.Fatalf("%s: missing record", tc.launcher)
		}
		if r.Channel != tc.channel || r.ChannelKind != proto.ChannelNative {
			t.Fatalf("%s: channel=%q kind=%q, want %q native", tc.launcher, r.Channel, r.ChannelKind, tc.channel)
		}
		if r.State != HealthNotLoggedIn || r.Kind != ErrKindNotLoggedIn || r.Fails != 0 || r.Repairs != 0 || r.BlockedReason != "" {
			t.Fatalf("%s: want neutral not_logged_in with zero fails/repairs, got %+v", tc.launcher, r)
		}
		if r.Failing() {
			t.Fatalf("%s: not_logged_in must never be failing()", tc.launcher)
		}
		if r.UnusableForDispatch() != (tc.launcher == "codex") { // only codex's came from a sign-in check (#24277)
			t.Fatalf("%s: unusableForDispatch() = %v", tc.launcher, r.UnusableForDispatch())
		}
		if r.RepairNow() {
			t.Fatalf("%s: not_logged_in must never trigger repairNow()", tc.launcher)
		}
	}

	// Managed channel encountering 401 MUST stay failing/blocked red alert.
	gw, ok := s.LauncherHealth(ctx, "worker", "gw")
	if !ok {
		t.Fatal("gw: missing record")
	}
	if gw.Channel != "gw" || gw.ChannelKind != proto.ChannelManaged {
		t.Fatalf("gw: channel=%q kind=%q, want gw managed", gw.Channel, gw.ChannelKind)
	}
	if !gw.Failing() || gw.Kind != ErrKindAuth || gw.Fails < 1 {
		t.Fatalf("gw: managed 401 must remain failing(auth), got %+v", gw)
	}
	if gw.State != HealthBlocked { // no repair skill configured -> repairMachine blocks managed failing(auth)
		t.Fatalf("gw: want blocked after unconfigured repair, got %+v", gw)
	}

	// GET /api/v1/launchers/health?state=failing and GET /api/v1/execution/health?state=failing NEVER include not_logged_in.
	for _, endpoint := range []string{"/api/v1/launchers/health?state=failing", "/api/v1/execution/health?state=failing"} {
		body := string(getJSON(t, s, endpoint))
		if strings.Contains(body, `"not_logged_in"`) || strings.Contains(body, `"native:claude"`) {
			t.Fatalf("%s leaked not_logged_in: %s", endpoint, body)
		}
	}

	// GET /api/v1/execution/health supports ?machine=, ?channel=, ?state=.
	var resp struct {
		Records []LauncherHealth `json:"records"`
	}
	if err := json.Unmarshal(getJSON(t, s, "/api/v1/execution/health?machine=worker&state=not_logged_in"), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Records) != 3 {
		t.Fatalf("want 3 not_logged_in records, got %+v", resp.Records)
	}
	if err := json.Unmarshal(getJSON(t, s, "/api/v1/execution/health?channel=native:codex"), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Records) != 1 || resp.Records[0].Channel != "native:codex" {
		t.Fatalf("channel filter mismatch: %+v", resp.Records)
	}

	// healthLines (agents_list) must exclude not_logged_in, while still showing managed gw fault.
	lines := s.HealthLines(ctx, "worker")
	if strings.Contains(lines, "claude") || strings.Contains(lines, "codex") || strings.Contains(lines, "agy") {
		t.Fatalf("healthLines leaked not_logged_in: %s", lines)
	}
	if !strings.Contains(lines, "launcher=gw") {
		t.Fatalf("healthLines dropped managed failure: %s", lines)
	}

	// Native Codex coded start error (CodeCodexNotLoggedIn) normalizes to not_logged_in, not red alert.
	s.RecordStartFailure(ctx, "worker", "codex", fmt.Errorf("session.start: %w", &rpc.Error{
		Code:    proto.CodeCodexNotLoggedIn,
		Message: "Codex stopped on sign-in screen",
	}))
	if r := healthState(s, "worker", "codex"); r.State != HealthNotLoggedIn || r.Kind != ErrKindNotLoggedIn || r.Fails != 0 {
		t.Fatalf("native codex coded sign-in error did not normalize: %+v", r)
	}
}

func TestHealthLoadLockedMigratesLegacyNativeAuthIdempotently(t *testing.T) {
	st := &platformtest.MemStore{}
	f := newFakeHub().withMachine()
	ctx := context.Background()
	now := time.Now().UTC()

	// Seed pre-PR-2 persisted records: native claude/codex blocked with auth, plus managed gw blocked with auth.
	seed := HealthStore{
		Records: []LauncherHealth{
			{Machine: "worker", Launcher: "claude", Agent: "claude", State: HealthBlocked, Kind: ErrKindAuth, Error: "Not logged in · Please run /login", CheckedAt: now, Source: HealthSourceCheck, Fails: 4, Repairs: 2, BlockedReason: "no repair agent"},
			{Machine: "worker", Launcher: "codex", Agent: "codex", State: HealthFailing, Kind: ErrKindAuth, Error: "401 Unauthorized", CheckedAt: now, Source: HealthSourceCheck, Fails: 2},
			{Machine: "worker", Launcher: "gw", Agent: "claude", Channel: "gw", ChannelKind: proto.ChannelManaged, State: HealthBlocked, Kind: ErrKindAuth, Error: "401 invalid API key", CheckedAt: now, Source: HealthSourceCheck, Fails: 3, BlockedReason: "no repair agent"},
		},
	}
	if err := st.PutSetting(ctx, LaunchersHealthKey, seed); err != nil {
		t.Fatal(err)
	}

	s1 := newServiceOn(t, f, st)
	for _, launcher := range []string{"claude", "codex"} {
		r, ok := s1.LauncherHealth(ctx, "worker", launcher)
		if !ok || r.State != HealthNotLoggedIn || r.Kind != ErrKindNotLoggedIn || r.Fails != 0 || r.Repairs != 0 || r.BlockedReason != "" {
			t.Fatalf("first load %s: got %+v (ok=%v)", launcher, r, ok)
		}
		if r.Channel != proto.NativeChannel(launcher) || r.ChannelKind != proto.ChannelNative {
			t.Fatalf("first load %s: channel=%q kind=%q", launcher, r.Channel, r.ChannelKind)
		}
	}
	if gw, ok := s1.LauncherHealth(ctx, "worker", "gw"); !ok || gw.State != HealthBlocked || gw.Kind != ErrKindAuth || gw.Fails != 3 {
		t.Fatalf("first load managed gw must stay blocked(auth): %+v (ok=%v)", gw, ok)
	}

	// Second reload from persisted store must be completely idempotent.
	s2 := newServiceOn(t, f, st)
	for _, launcher := range []string{"claude", "codex"} {
		r, ok := s2.LauncherHealth(ctx, "worker", launcher)
		if !ok || r.State != HealthNotLoggedIn || r.Kind != ErrKindNotLoggedIn || r.Fails != 0 {
			t.Fatalf("second load %s: got %+v (ok=%v)", launcher, r, ok)
		}
	}
}

func TestMultiProtocolChannelEndpointsAndInstalledRuntimeFiltering(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["worker"] = nil
	f.devices = []assistantwire.Device{
		{ID: "worker", Name: "Worker", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.50"},
	}
	// worker has claude and codex installed, NOT agy.
	f.zshrc = map[string][]proto.Launcher{
		"worker": {
			{Name: "claude", Source: "builtin", Agent: "claude"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
		},
	}
	f.checks = map[string]proto.LauncherCheck{
		"worker/claude":      {Agent: "claude", NotLoggedIn: true, Error: "not logged in"},
		"worker/codex":       {Agent: "codex", NotLoggedIn: true, Error: "not logged in"},
		"worker/relay":       {OK: true, Agent: "claude", Model: "claude-opus-5-5", Millis: 120},
		"worker/relay-codex": {OK: false, Agent: "codex", Error: `API Error: 401 {"error":"invalid API key"}`},
	}
	f.mu.Unlock()

	if err := s.SaveChannel(ctx, proto.ChannelConfig{
		Name:    "relay",
		BaseURL: "https://gw.example",
		APIKey:  "test-key",
		Share:   "all",
		Endpoints: []proto.ChannelEndpoint{
			{Protocol: proto.ProtocolAnthropicMessages},
			{Protocol: proto.ProtocolOpenAIResponses, BaseURL: "https://gw.example/v1"},
			{Protocol: proto.ProtocolGeminiNative},
		},
		Aliases: []proto.LauncherAlias{},
	}, nil); err != nil {
		t.Fatal(err)
	}
	// Configure explicit alias names for the three runtimes.
	catalog, _ := s.ReadChannelCatalog(ctx)
	catalog[0].AliasNames = []ChannelAliasName{
		{Runtime: "claude", Name: "relay"},
		{Runtime: "codex", Name: "relay-codex"},
		{Runtime: "agy", Name: "agy-relay"},
	}
	if err := s.PutSetting(ctx, ExecChannelsKey, catalog); err != nil {
		t.Fatal(err)
	}
	s.execChannels.Set(catalog)

	// Trigger POST /api/v1/execution/health/check for channel=relay on worker.
	raw := postJSON(t, s, "/api/v1/execution/health/check?machine=worker&channel=relay")
	var resp struct {
		Records []LauncherHealth `json:"records"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode response: %v (%s)", err, raw)
	}
	if len(resp.Records) != 1 || resp.Records[0].Channel != "relay" {
		t.Fatalf("want 1 deduplicated channel record for relay, got %+v", resp.Records)
	}
	// agy is NOT installed on worker, so agy-relay must NOT have been probed!
	if slices.Contains(f.checked, "worker/agy-relay") {
		t.Fatalf("probed uninstalled runtime protocol agy-relay: %v", f.checked)
	}
	if !slices.Contains(f.checked, "worker/relay") || !slices.Contains(f.checked, "worker/relay-codex") {
		t.Fatalf("missing expected protocol probes: %v", f.checked)
	}
	rec := resp.Records[0]
	if rec.State != HealthFailing || rec.Kind != ErrKindAuth {
		t.Fatalf("aggregate channel state = %q (%q), want failing(auth): %+v", rec.State, rec.Kind, rec)
	}
	if len(rec.Endpoints) != 2 {
		t.Fatalf("want 2 protocol endpoints, got %+v", rec.Endpoints)
	}
	// Protocol endpoints do not overwrite each other: anthropic_messages stays ok while openai_responses is failing(auth).
	claudeView, ok := s.LauncherHealth(ctx, "worker", "relay")
	if !ok || claudeView.State != HealthOK || claudeView.Model != "claude-opus-5-5" {
		t.Fatalf("anthropic_messages endpoint projection = %+v (ok=%v), want ok", claudeView, ok)
	}
	codexView, ok := s.LauncherHealth(ctx, "worker", "relay-codex")
	if !ok || codexView.State != HealthFailing || codexView.Kind != ErrKindAuth {
		t.Fatalf("openai_responses endpoint projection = %+v (ok=%v), want failing(auth)", codexView, ok)
	}
	if _, exists := s.LauncherHealth(ctx, "worker", "agy-relay"); exists {
		t.Fatal("unprobed gemini_native endpoint should not exist")
	}
}

func TestNotLoggedInKeepsRuntimesAndAllowsManagedChannelInJudgeMachine(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["worker"] = nil
	f.devices = []assistantwire.Device{
		{ID: "worker", Name: "Worker", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.50"},
	}
	f.zshrc = map[string][]proto.Launcher{
		"worker": {
			{Name: "claude", Source: "builtin", Agent: "claude"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
		},
	}
	f.mu.Unlock()
	// Save seen launchers snapshot so execDeclOf sees worker as Known with claude and codex installed.
	if err := s.PutSetting(ctx, LaunchersZshrcKey, map[string][]proto.Launcher{
		"worker": {
			{Name: "claude", Source: "builtin", Agent: "claude"},
			{Name: "codex", Source: "zshrc", Agent: "codex"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveChannel(ctx, proto.ChannelConfig{
		Name:    "relay",
		BaseURL: "https://gw.example",
		APIKey:  "test-key",
		Share:   "all",
		Endpoints: []proto.ChannelEndpoint{
			{Protocol: proto.ProtocolAnthropicMessages},
			{Protocol: proto.ProtocolOpenAIResponses, BaseURL: "https://gw.example/v1"},
		},
	}, nil); err != nil {
		t.Fatal(err)
	}

	// Mark native:claude and native:codex as not_logged_in on worker.
	s.RecordHealth(ctx, "worker", "claude", HealthResult{Agent: "claude", NotLoggedIn: true, Err: "not logged in", Source: HealthSourceCheck})
	s.RecordHealth(ctx, "worker", "codex", HealthResult{Agent: "codex", NotLoggedIn: true, Err: "not logged in", Source: HealthSourceCheck})

	d := s.ExecDecl(ctx)
	mr := d.Machines["worker"]
	// mr.Runtimes MUST NOT hide claude or codex!
	if !slices.Contains(mr.Runtimes, "claude") || !slices.Contains(mr.Runtimes, "codex") {
		t.Fatalf("mr.Runtimes hid installed runtimes: %+v", mr.Runtimes)
	}

	// Native channels are blocked with ReasonChannelNotLoggedIn.
	vNativeClaude := d.Judge(proto.ExecutionSpec{Runtime: "claude", Channel: "native:claude"}, "worker")
	if !vNativeClaude.Blocked() {
		t.Fatalf("native:claude should be blocked when not_logged_in: %+v", vNativeClaude)
	}
	if !slices.ContainsFunc(vNativeClaude.Reasons, func(r ExecReason) bool { return r.Code == proto.ReasonChannelNotLoggedIn }) {
		t.Fatalf("native:claude missing ReasonChannelNotLoggedIn: %+v", vNativeClaude.Reasons)
	}
	// Verify i18n wording for ReasonChannelNotLoggedIn in all 3 locales.
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		wire := vNativeClaude.ProtoVerdict(lang)
		if len(wire.Reasons) == 0 || strings.Contains(wire.Reasons[0].Text, "reason_channel_not_logged_in") {
			t.Fatalf("missing i18n text for %s: %+v", lang, wire.Reasons)
		}
	}

	// Managed channel on the SAME machine is 100% allowed for both claude and codex!
	for _, rt := range []string{"claude", "codex"} {
		vManaged := d.Judge(proto.ExecutionSpec{Runtime: rt, Channel: "relay"}, "worker")
		if vManaged.Blocked() {
			t.Fatalf("%s + relay on worker was wrongly blocked: %+v", rt, vManaged.Reasons)
		}
	}

	// Resolve with empty channel automatically picks managed relay instead of blocked native:claude.
	vAuto := d.Resolve(proto.ExecutionSpec{Runtime: "claude"}, "worker")
	if vAuto.Blocked() || vAuto.Spec.Channel != "relay" {
		t.Fatalf("resolve(claude, worker) = %+v, want allowed on relay", vAuto)
	}

	// Validate HTTP endpoint returns ReasonChannelNotLoggedIn cleanly.
	req := httptest.NewRequest("POST", "/api/v1/execution/validate", strings.NewReader(`{"machine":"worker","spec":{"runtime":"claude","channel":"native:claude"}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), string(proto.ReasonChannelNotLoggedIn)) {
		t.Fatalf("POST /execution/validate: %d %s", w.Code, w.Body.String())
	}
}

func TestRecordHealthPreservesAGYPerModelQuotaForChannelAndManagedLaunchers(t *testing.T) {
	s, f := launcherHealthHubL2(t)
	ctx := context.Background()
	f.mu.Lock()
	f.sessions["worker"] = nil
	f.devices = []assistantwire.Device{
		{ID: "worker", Name: "Worker", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.50"},
	}
	f.zshrc = map[string][]proto.Launcher{
		"worker": {
			{Name: "claude", Source: "builtin", Agent: "claude"},
			{Name: "agy", Source: "builtin", Agent: "agy"},
		},
	}
	f.mu.Unlock()

	if err := s.SaveChannel(ctx, proto.ChannelConfig{
		Name:    "relay",
		BaseURL: "https://gw.example",
		APIKey:  "test-key",
		Share:   "all",
		Endpoints: []proto.ChannelEndpoint{
			{Protocol: proto.ProtocolAnthropicMessages},
			{Protocol: proto.ProtocolGeminiNative},
		},
		Aliases: []proto.LauncherAlias{},
	}, nil); err != nil {
		t.Fatal(err)
	}
	catalog, _ := s.ReadChannelCatalog(ctx)
	catalog[0].AliasNames = []ChannelAliasName{
		{Runtime: "claude", Name: "relay"},
		{Runtime: "agy", Name: "agy-relay"},
	}
	if err := s.PutSetting(ctx, ExecChannelsKey, catalog); err != nil {
		t.Fatal(err)
	}
	s.execChannels.Set(catalog)

	reset1 := time.Now().UTC().Add(2 * time.Hour).Truncate(time.Second)
	reset2 := reset1.Add(time.Hour)
	t.Run("channel-backed agy launcher keeps per-model quota and updates reset", func(t *testing.T) {
		s.RecordHealth(ctx, "worker", "agy-relay", HealthResult{
			Agent:    "agy",
			Model:    "gemini-4-neon-high",
			Kind:     ErrKindUsageLimit,
			Err:      "Individual quota reached. Resets in 2h.",
			ResetsAt: &reset1,
			Source:   HealthSourceSession,
		})
		h, ok := s.LauncherHealth(ctx, "worker", "agy-relay")
		if !ok || !h.AgyQuota() {
			t.Fatalf("LauncherHealth(agy-relay) = (%+v, %v), want AgyQuota=true", h, ok)
		}
		gotReset, blocked := h.AgyModelQuota("gemini-4-neon-high")
		if !blocked || gotReset == nil || !gotReset.Equal(reset1) {
			t.Fatalf("AgyModelQuota(gemini-4-neon-high) = (%v, %v), want (%v, true)", gotReset, blocked, reset1)
		}
		if _, otherBlocked := h.AgyModelQuota("gemini-4-hydrogen-high"); otherBlocked {
			t.Fatal("unrelated model gemini-4-hydrogen-high must not be blocked")
		}
		if _, unavailable := s.ModelQuotaUnavailable(ctx, "worker", "agy-relay", "gemini-4-neon-high"); !unavailable {
			t.Fatal("ModelQuotaUnavailable(agy-relay, gemini-4-neon-high) = false, want true")
		}
		if _, unavailable := s.ModelQuotaUnavailable(ctx, "worker", "agy-relay", "gemini-4-hydrogen-high"); unavailable {
			t.Fatal("ModelQuotaUnavailable(agy-relay, gemini-4-hydrogen-high) = true, want false")
		}
		if probe, _ := h.AgyQuotaProbe(time.Now().UTC()); probe != "gemini-4-neon-high" {
			t.Fatalf("AgyQuotaProbe = %q, want gemini-4-neon-high", probe)
		}

		// Newer limit evidence on the same model updates the per-model reset time.
		s.RecordHealth(ctx, "worker", "agy-relay", HealthResult{
			Agent:    "agy",
			Model:    "gemini-4-neon-high",
			Kind:     ErrKindUsageLimit,
			Err:      "Individual quota reached. Resets in 3h.",
			ResetsAt: &reset2,
			Source:   HealthSourceSession,
		})
		h2, _ := s.LauncherHealth(ctx, "worker", "agy-relay")
		gotReset2, blocked2 := h2.AgyModelQuota("gemini-4-neon-high")
		if !blocked2 || gotReset2 == nil || !gotReset2.Equal(reset2) {
			t.Fatalf("updated AgyModelQuota(gemini-4-neon-high) = (%v, %v), want (%v, true)", gotReset2, blocked2, reset2)
		}

		// A passing turn on another model keeps gemini-4-neon-high blocked; passing on gemini-4-neon-high clears it.
		s.RecordHealth(ctx, "worker", "agy-relay", HealthResult{
			Ok:     true,
			Agent:  "agy",
			Model:  "gemini-4-hydrogen-high",
			Source: HealthSourceSession,
		})
		h3, _ := s.LauncherHealth(ctx, "worker", "agy-relay")
		if _, stillBlocked := h3.AgyModelQuota("gemini-4-neon-high"); !stillBlocked {
			t.Fatal("unrelated model success cleared gemini-4-neon-high quota block")
		}
		s.RecordHealth(ctx, "worker", "agy-relay", HealthResult{
			Ok:     true,
			Agent:  "agy",
			Model:  "gemini-4-neon-high",
			Source: HealthSourceSession,
		})
		h4, _ := s.LauncherHealth(ctx, "worker", "agy-relay")
		if h4.State != HealthOK {
			t.Fatalf("after gemini-4-neon-high success, state = %q, want ok (%+v)", h4.State, h4)
		}
	})

	t.Run("single-endpoint managed agy launcher records model quota even when r.Agent is empty", func(t *testing.T) {
		putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "agy-managed", Agent: "agy", BaseURL: "https://gw.example",
		}})
		s.RecordHealth(ctx, "worker", "agy-managed", HealthResult{
			Model:    "gemini-4-neon-high",
			Kind:     ErrKindUsageLimit,
			Err:      "You have exhausted your capacity on this model. Resets in 2h.",
			ResetsAt: &reset1,
			Source:   HealthSourceSession,
		})
		h, ok := s.LauncherHealth(ctx, "worker", "agy-managed")
		if !ok || !h.AgyQuota() {
			t.Fatalf("LauncherHealth(agy-managed) = (%+v, %v), want AgyQuota=true", h, ok)
		}
		gotReset, blocked := h.AgyModelQuota("gemini-4-neon-high")
		if !blocked || gotReset == nil || !gotReset.Equal(reset1) {
			t.Fatalf("AgyModelQuota(gemini-4-neon-high) = (%v, %v), want (%v, true)", gotReset, blocked, reset1)
		}
	})
}
