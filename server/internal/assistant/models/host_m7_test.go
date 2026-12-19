package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/feedwindow"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The host's parts and the root's test helpers that the models' main chat picker, launcher recovery and fallback,
// launcher fit, launcher sync, provider scope, launcher purpose, desktop app, launcher health (stalled starts, manual
// checks, quota recovery, model cooldowns), Messages effort and candidate dispatch tests use (moved from the root
// package for #7891). What earlier moves added to the package is used as it is: pickerNamesL1, waitForT5, the device
// layer setDevsT5 gives with its fleetDevsT5 and saturatedT5, reloadHealthService, and from the launcher health move
// (host_l2_test.go) the root's answers withRootHostL2 gives (a start's wait for its machine's list), hostL2's gate,
// launcherHealthHubOnL2, checkHooksOnL2, launcherListTestClockL2, routingRigL2, putRcLaunchersL2, pickerServiceL2 and
// testResolveL2. Names that another move may add too carry the suffix M7. None is a method of serviceHost, and no Host
// method serviceHost leaves to the nil Host gets an answer here.

// hostM7 is the host with the root fake hub's launchers.list as one piece (fake_test.go), for the tests that reach a
// part of it serviceHost has no field for: each call's params in order (fakeHub.launcherListParams), the gate every
// answer waits for (launcherGate, as hostL2's), a machine whose list answers only when the call gives up
// (slowLaunchers) unless the node holds an answer for a cache_only read (heldLaunchers, given after heldDelay), an
// own-service answer that takes ownServiceDelay, a refresh that fails while ordinary reads answer
// (failLauncherRefresh), a machine's list for a start in its engine host (hostLaunchers, as hostL2's) and a machine's
// rc file, which names its shell (rcFiles).
// hostL2 has the gate and the engine host's list too; hostM7 carries them again because in the root's answer they come
// between the parts it adds. Its launchers.models runs onLauncherModels before it answers, and its plugins app answers
// the voice plugins (fakeHub.voice). The fields are read and set under the hub's lock, as the root's are. Without a
// test's field set each answer is the one serviceHost gives. A test makes it the component's host (useHostM7) before
// the calls it is for.
type hostM7 struct {
	*serviceHost
	launcherListParams  []map[string]any
	launcherGate        chan struct{}
	slowLaunchers       map[string]bool
	heldLaunchers       map[string][]proto.Launcher
	heldDelay           time.Duration
	ownServiceDelay     time.Duration
	failLauncherRefresh bool
	hostLaunchers       map[string][]proto.Launcher
	rcFiles             map[string]string
	onLauncherModels    func(context.Context, string)
	voice               []assistantwire.VoicePlugin
}

// useHostM7 has s ask the root fake hub's launchers.list: s's host from now on is a hostM7 on f.
func useHostM7(s *Component, f *serviceHost) *hostM7 {
	h := &hostM7{serviceHost: f}
	s.host = h
	return h
}

func (h *hostM7) Call(ctx context.Context, device, method string, params, out any) error {
	if method == DeviceLaunchersOwnService {
		h.serviceHost.mu.Lock()
		wait := h.ownServiceDelay
		h.serviceHost.mu.Unlock()
		if err := waitOrDone(ctx, wait); err != nil {
			return err
		}
	}
	if method != assistantwire.DeviceLaunchersList && method != assistantwire.DeviceLaunchersModels {
		return h.serviceHost.Call(ctx, device, method, params, out)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	p := assistantwire.DeviceCall{Device: device, Method: method, Params: raw}
	var res json.RawMessage
	if method == assistantwire.DeviceLaunchersList {
		res, err = h.launchersList(ctx, p)
	} else {
		res, err = h.launcherModels(ctx, p)
	}
	if err != nil || out == nil || len(res) == 0 {
		return err
	}
	return json.Unmarshal(res, out)
}

// launchersList is the root fake hub's launchers.list (fake_test.go): the call is noted and its machine looked up as
// every node call is, a test's own answer (answerNode) comes first, then the params are noted, the external launchers
// read, and the rest answered in the root's order with the hub unlocked while it waits.
func (h *hostM7) launchersList(ctx context.Context, p assistantwire.DeviceCall) (json.RawMessage, error) {
	f := h.serviceHost
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, p)
	if _, ok := f.sessions[p.Device]; !ok {
		return nil, fmt.Errorf("%w %q", assistantwire.ErrNoDevice, p.Device)
	}
	if answer := f.nodes[p.Method]; answer != nil {
		out, err := answer(p.Device, p.Params)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	}
	var a map[string]any
	_ = json.Unmarshal(p.Params, &a)
	h.launcherListParams = append(h.launcherListParams, a)
	if a["source"] == proto.ExternalLauncherSource {
		list, ok := f.zshrc[p.Device]
		if !ok {
			list = f.launcherList
		}
		external := []proto.Launcher{}
		for _, l := range list {
			if proto.IsExternalLauncher(l.Name) {
				external = append(external, l)
			}
		}
		return json.Marshal(LauncherListing{Source: proto.ExternalLauncherSource, Launchers: external})
	}
	if held, ok := h.heldLaunchers[p.Device]; ok && a["cache_only"] == true {
		wait := h.heldDelay
		f.mu.Unlock()
		err := waitOrDone(ctx, wait)
		f.mu.Lock()
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"launchers": held})
	}
	if h.launcherGate != nil {
		gate := h.launcherGate
		f.mu.Unlock()
		select {
		case <-gate:
		case <-ctx.Done():
			f.mu.Lock()
			return nil, ctx.Err()
		}
		f.mu.Lock()
	}
	if h.slowLaunchers[p.Device] {
		f.mu.Unlock()
		<-ctx.Done()
		f.mu.Lock()
		return nil, ctx.Err()
	}
	if a["refresh"] == true && h.failLauncherRefresh {
		return nil, errors.New("launcher refresh failed")
	}
	if host, _ := a["host"].(string); host != "" {
		if l, ok := h.hostLaunchers[p.Device]; ok {
			return json.Marshal(map[string]any{"launchers": l, "host": host, "host_runtime": true})
		}
	}
	if l, ok := f.zshrc[p.Device]; ok {
		if rc := h.rcFiles[p.Device]; rc != "" {
			shell := map[bool]string{true: "bash", false: "zsh"}[strings.HasSuffix(rc, "bashrc")]
			return json.Marshal(map[string]any{"launchers": l, "shell": shell, "rc_file": rc})
		}
		return json.Marshal(map[string]any{"launchers": l})
	}
	if f.launcherList == nil {
		return nil, errors.New("no launcher list here")
	}
	return json.Marshal(map[string]any{"launchers": f.launcherList})
}

// launcherModels is the root fake hub's launchers.models where the test set onLauncherModels: it runs, under the hub's
// lock, before the launcher's models are answered, and a call it cancelled fails. Without it the answer is
// serviceHost's.
func (h *hostM7) launcherModels(ctx context.Context, p assistantwire.DeviceCall) (json.RawMessage, error) {
	f := h.serviceHost
	f.mu.Lock()
	hook := h.onLauncherModels
	f.mu.Unlock()
	if hook == nil {
		return f.deviceCall(ctx, p)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, p)
	if _, ok := f.sessions[p.Device]; !ok {
		return nil, fmt.Errorf("%w %q", assistantwire.ErrNoDevice, p.Device)
	}
	if answer := f.nodes[p.Method]; answer != nil {
		out, err := answer(p.Device, p.Params)
		if err != nil {
			return nil, err
		}
		return json.Marshal(out)
	}
	var a map[string]any
	_ = json.Unmarshal(p.Params, &a)
	name, _ := a["name"].(string)
	hook(ctx, name)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	list := f.agentModels[name]
	if list == nil {
		list = []proto.AgentModel{}
	}
	return json.Marshal(proto.LauncherModels{Agent: launcherAgent(name), Models: list})
}

// AppCall answers the plugins app's voice plugins as the root's fake hub does (fakeHub.voice); the rest is
// serviceHost's.
func (h *hostM7) AppCall(ctx context.Context, app, method string, params any, out any) error {
	if app != assistantwire.AppPlugins || method != assistantwire.PluginsVoice {
		return h.serviceHost.AppCall(ctx, app, method, params, out)
	}
	f := h.serviceHost
	f.mu.Lock()
	raw, err := json.Marshal(map[string]any{"plugins": h.voice})
	f.mu.Unlock()
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// requestM7 is request (the root's serve) for a component whose host a test wrapped (useHostM7,
// failingLauncherRefreshHub): the routes are the hub's all the same.
func requestM7(s *Component, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(feedwindow.Header, feedwindow.Feature) // testkit_todo's asApp
	w := httptest.NewRecorder()
	s.host.(http.Handler).ServeHTTP(w, r)
	return w
}

// pickerNamesM7 is pickerNamesL1 (the root's pickerNames) for a component whose host a test wrapped (requestM7).
func pickerNamesM7(t *testing.T, s *Component, purpose string) []string {
	t.Helper()
	r := requestM7(s, "GET", "/api/v1/machines/server/launchers?purpose="+purpose, "")
	if r.Code != 200 {
		t.Fatalf("%s: %d %s", purpose, r.Code, r.Body.String())
	}
	var out struct {
		Launchers []assistantwire.ConfiguredLauncher `json:"launchers"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, l := range out.Launchers {
		names = append(names, l.Name)
	}
	return names
}

// launcherListCallsM7 is the root's launcherListCalls (launcher_recovery_test): the launchers.list calls' params so
// far, in order.
func launcherListCallsM7(h *hostM7) []map[string]any {
	h.serviceHost.mu.Lock()
	defer h.serviceHost.mu.Unlock()
	return append([]map[string]any(nil), h.launcherListParams...)
}

// rootWaitsM7 gives a test the waits the root's TestMain gives every test (main_test.go): a 250 ms second and poll for
// a missing launcher's rediscovery (launcherRecoverySecond, launcherRecoveryPoll), until the test ends.
func rootWaitsM7(t *testing.T) {
	t.Helper()
	shortenM7(t, &launcherRecoverySecond, 250*time.Millisecond)
	shortenM7(t, &launcherRecoveryPoll, 250*time.Millisecond)
}

// productionWaitsM7 is the root's productionWaits (main_test.go): the product's values of the waits rootWaitsM7
// shortens, read before any test runs.
var productionWaitsM7 = map[*time.Duration]time.Duration{
	&launcherRecoverySecond: launcherRecoverySecond,
	&launcherRecoveryPoll:   launcherRecoveryPoll,
}

// productionWaitM7 is the root's productionWait (main_test.go): the product's value of a wait rootWaitsM7 shortens,
// and the one before it after the test.
func productionWaitM7(t testing.TB, wait *time.Duration) {
	t.Helper()
	prod, ok := productionWaitsM7[wait]
	if !ok {
		t.Fatal("productionWaitM7: not a wait rootWaitsM7 shortens")
	}
	old := *wait
	*wait = prod
	t.Cleanup(func() { *wait = old })
}

// shortenM7 is the root's shorten (main_test.go): *v is short until the test ends; given the product's value, it first
// checks *v still is that.
func shortenM7[T comparable](t *testing.T, v *T, short T, product ...T) {
	t.Helper()
	old := *v
	if len(product) > 0 && old != product[0] {
		t.Fatalf("the product's value is %v now, not %v: look at the test's short one again", old, product[0])
	}
	*v = short
	t.Cleanup(func() { *v = old })
}

// fastLauncherRecoveryM7 is the root's fastLauncherRecovery (testkit_launcher): a 2 ms poll for a missing launcher.
func fastLauncherRecoveryM7(t *testing.T) {
	t.Helper()
	old := launcherRecoveryPoll
	launcherRecoveryPoll = 2 * time.Millisecond
	t.Cleanup(func() { launcherRecoveryPoll = old })
}

// setLauncherRecoveryM7 is the root's setLauncherRecovery (testkit_launcher): how long the machine server waits for a
// missing launcher, in seconds, and the launchers it may run instead.
func setLauncherRecoveryM7(h *hostM7, waitSeconds int, fallbacks map[string][]string) {
	h.hello.Models.LauncherRecovery = map[string]assistantwire.LauncherRecovery{
		"server": {WaitSeconds: waitSeconds, Fallbacks: fallbacks},
	}
}

// kindFixtureM7 is the root's kindFixture (launcher_fallback_kind_test), the computer of #4659's report: Claude Code
// installed (a version reported), a Claude wrapper from the shell ("wrap"; the node then lists no plain claude) and a
// Codex alias, no managed launchers. The main chat runs on wrap with a model. Its host is the root fake hub's
// launchers.list (hostM7).
func kindFixtureM7(t *testing.T) (*Component, *hostM7) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.devices = []assistantwire.Device{{ID: "server", Name: "box", Online: true, Reachable: true, ClaudeVersion: "2.1.322"}}
	f.launcherList = []proto.Launcher{{Name: "wrap"}, {Name: "cx", Agent: "codex"}}
	f.agentModels = map[string][]proto.AgentModel{"claude": {{ID: "claude-opus-5-5"}}}
	s := newTestService(t, f)
	h := useHostM7(s, f)
	// The last successful shell discovery establishes the missing wrapper's kind. Tests for a cold cache clear this.
	s.models.Zshrc = map[string][]proto.Launcher{"server": {{Name: "wrap", Source: "zshrc"}}}
	s.models.ZshrcSync = map[string]LauncherSync{}
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.wrap", Model: "claude-opus-5-5"})
	// setSettings(t, s, …) on the hub itself: s's host is hostM7 now.
	if err := f.updateSettings(context.Background(), func(v *rootSettings) { v.Main = "main" }); err != nil {
		t.Fatal(err)
	}
	f.ProfileChanged(context.Background())
	f.setSessions("server", proto.Session{SessionID: "main", Assistant: true})
	return s, h
}

// launcherFitHubM7 is the root's launcherFitHub (testkit_launcher): Model configuration › Agents runs "gateway", which
// only box has (a ~/.zshrc function there); l4 has Claude Code and a launcher of its own; the hub machine's list can't
// be read. The root's store kept task plans too (profileTaskStore); the component reads none, so it is the in-memory
// one.
func launcherFitHubM7(t *testing.T) (*Component, *serviceHost) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.sessions["l4"], f.sessions["box"] = nil, nil
	f.devices = []assistantwire.Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "l4", Name: "l4", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
		{ID: "box", Name: "box", Home: "/Users/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
	}
	f.zshrc = map[string][]proto.Launcher{
		"l4":  {{Name: "other", Source: "zshrc"}},
		"box": {{Name: "gateway", Source: "zshrc"}},
	}
	withRootHostL2(f) // a start waits for its machine's list as long as the root's does
	s := newServiceOn(t, f, &platformtest.MemStore{})
	setModel(t, s, "agent.new", assistantwire.ModelBinding{Provider: "launcher.gateway", Model: "gw-model", Effort: "high"})
	return s, f
}

// desktopHubM7 is the root's desktopHub (models_desktop_test): mac's Claude desktop app keeps Claude Code sessions, so
// its list names claude-desktop (and the Codex App's codex-app); l4 has Claude Code and a launcher of its own, and no
// desktop app. The store is the in-memory one, as in launcherFitHubM7.
func desktopHubM7(t *testing.T) (*Component, *serviceHost) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.sessions["l4"], f.sessions["mac"] = nil, nil
	f.devices = []assistantwire.Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "l4", Name: "l4", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
		{ID: "mac", Name: "mac", Home: "/Users/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
	}
	f.zshrc = map[string][]proto.Launcher{
		"server": {{Name: "claude", Source: "builtin", Agent: "claude"}},
		"l4":     {{Name: "other", Source: "zshrc"}},
		"mac": {
			{Name: "claude-desktop", Source: proto.SourceClaudeDesktop, Agent: "claude"},
			{Name: "codex-app", Source: "codex_app", Agent: "codex"},
		},
	}
	return newServiceOn(t, f, &platformtest.MemStore{}), f
}

// hostSetHubM7 is the root's hostSetHub (launcher_host_set_test): sbox enables Orca and Paseo, def its default. Its
// login shell has codex, krcc and traex; Paseo's providers are claude-sub, codex-cpa and krcc. The store is the
// in-memory one, as in launcherFitHubM7; the host is the root fake hub's launchers.list (hostM7).
func hostSetHubM7(t *testing.T, def string) (*Component, *hostM7) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.sessions["sbox"] = nil
	f.devices = []assistantwire.Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "sbox", Name: "sbox", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0", Engine: def},
	}
	f.zshrc = map[string][]proto.Launcher{"sbox": {{Name: "codex", Agent: "codex", Source: "zshrc"}, {Name: "krcc", Source: "zshrc"}, {Name: "traex", Agent: "traex", Source: "zshrc"}}}
	s := newServiceOn(t, f, &platformtest.MemStore{})
	h := useHostM7(s, f)
	h.hostLaunchers = map[string][]proto.Launcher{"sbox": {
		{Name: "claude-sub", Source: "paseo"}, {Name: "codex-cpa", Source: "paseo", Agent: "codex", PromptOptional: true}, {Name: "krcc", Source: "paseo"},
	}}
	return s, h
}

// reloadBesideM7 is the root's reloadHealthService for a test that goes on with s: the component made again on f with
// s's store (reloadHealthService), after which s serves the hub's routes and is the hub's component again, as the
// root's first Service went on answering its own requests beside the restarted one.
func reloadBesideM7(t *testing.T, s *Component, f *serviceHost) *Component {
	t.Helper()
	mux, c, prefs := f.mux, f.c, f.prefs.Load()
	again := reloadHealthService(t, s, f)
	f.mux, f.c = mux, c
	f.prefs.Store(prefs)
	return again
}

// addProviderM7 is the root's addProvider (testkit_models): body added as a Persona-managed provider, and its view.
func addProviderM7(t *testing.T, s *Component, body string) LauncherView {
	t.Helper()
	r := request(s, "POST", "/api/v1/launchers", body)
	if r.Code != http.StatusOK {
		t.Fatalf("add: %d %s", r.Code, r.Body)
	}
	var out struct {
		Launcher LauncherView `json:"launcher"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Launcher
}

// namesM7 is the root's names (models_launchers_scope_test): the launchers' names, in order.
func namesM7(list []proto.ManagedLauncher) []string {
	var out []string
	for _, l := range list {
		out = append(out, l.Name)
	}
	return out
}

// launcherSyncReplyM7 is the root's launcherSyncReply (models_launchers_sync_test): GET /api/v1/launchers' answer.
type launcherSyncReplyM7 struct {
	Launchers []LauncherView `json:"launchers"`
	Sync      []LauncherSync `json:"sync"`
}

// sessionLimitLineM7 is the root's sessionLimitLine (launcher_health_limit_test): Claude Code's line for a session
// limit that resets in about in (to the minute, in UTC), and that reset.
func sessionLimitLineM7(in time.Duration) (string, time.Time) {
	reset := time.Now().UTC().Add(in).Truncate(time.Minute)
	return fmt.Sprintf("You've hit your session limit · resets %s (UTC)", reset.Format("3:04pm")), reset
}

// waitOrDone waits d, or until ctx is done (its error).
func waitOrDone(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
