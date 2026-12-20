package models

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launcherlist"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The main chat's menu offers only what a message can run on; New Agent's keeps every launcher the machine starts.
func TestMainChatPickerListsOnlyWhatRunsTheAssistant(t *testing.T) {
	s, _ := mainChatFixture(t)
	if got := strings.Join(pickerNamesL1(t, s, "assistant"), ","); got != "claude,cx,agy-rt,gw,codex-gw" {
		t.Fatalf("assistant: %s", got)
	}
	if got := strings.Join(pickerNamesL1(t, s, "agent.new"), ","); got != "claude,cx,cc-relay,agy-rt,traex,gw,codex-gw" {
		t.Fatalf("agent.new: %s", got)
	}
}

func TestMainChatPickerForwardsAnExplicitRefresh(t *testing.T) {
	s, f := mainChatFixture(t)
	f.mu.Lock()
	start := len(f.calls)
	f.mu.Unlock()
	for _, refresh := range []string{"", "&refresh=1"} {
		r := request(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant"+refresh, "")
		if r.Code != 200 {
			t.Fatalf("picker response: %d %s", r.Code, r.Body.String())
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var refreshes []bool
	for _, call := range f.calls[start:] {
		if call.Method != assistantwire.DeviceLaunchersList {
			continue
		}
		var params struct{ Refresh bool }
		if err := json.Unmarshal(call.Params, &params); err != nil {
			t.Fatal(err)
		}
		refreshes = append(refreshes, params.Refresh)
	}
	if !slices.Equal(refreshes, []bool{false, true}) {
		t.Fatalf("launcher_list refresh flags = %v, want [false true]", refreshes)
	}
}

type failingLauncherRefreshHub struct {
	*serviceHost
	err error
}

func (h failingLauncherRefreshHub) Call(ctx context.Context, device, method string, p, out any) error {
	if method == assistantwire.DeviceLaunchersList {
		raw, err := json.Marshal(p)
		if err != nil {
			return err
		}
		var params struct {
			Refresh   bool
			CacheOnly bool `json:"cache_only"`
		}
		if err := json.Unmarshal(raw, &params); err != nil {
			return err
		}
		if params.Refresh {
			if h.err != nil {
				return h.err
			}
		}
		// The original scan is still running. Only a cache-only read can bypass it.
		if !params.CacheOnly {
			<-ctx.Done()
			return ctx.Err()
		}
	}
	return h.serviceHost.Call(ctx, device, method, p, out)
}

func TestMainChatPickerRetryUsesNodeSnapshot(t *testing.T) {
	old := LauncherSyncTimeout
	LauncherSyncTimeout = 200 * time.Millisecond
	t.Cleanup(func() { LauncherSyncTimeout = old })
	for _, tc := range []struct {
		name    string
		err     error
		hasRows bool
	}{
		{name: "slow refresh with stale snapshot", hasRows: true},
		{name: "failed refresh with stale snapshot", err: errors.New("incomplete shell output"), hasRows: true},
		{name: "slow refresh without snapshot"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			f.launcherList = []proto.Launcher{}
			if tc.hasRows {
				f.launcherList = []proto.Launcher{{Name: "recovered", Source: "zshrc"}}
			}
			s := newTestService(t, f)
			s.host = failingLauncherRefreshHub{serviceHost: f, err: tc.err}
			if tc.hasRows {
				if got := pickerNamesM7(t, s, "assistant&refresh=1"); !slices.Equal(got, []string{"recovered"}) {
					t.Fatalf("picker = %v, want the cached node scan", got)
				}
			} else {
				r := requestM7(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant&refresh=1", "")
				if r.Code != 502 || !strings.Contains(r.Body.String(), `"code":"timeout"`) {
					t.Fatalf("empty cache should stay retryable: %d %s", r.Code, r.Body.String())
				}
			}
		})
	}
}

func TestMainChatPickerUsesKnownProvidersDuringShellTimeout(t *testing.T) {
	s, f := mainChatFixture(t)
	h := useHostM7(s, f)
	advance := launcherListTestClockL2(s)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "m1", OwnService: "skip"}})
	old := LauncherSyncTimeout
	LauncherSyncTimeout = 50 * time.Millisecond
	t.Cleanup(func() { LauncherSyncTimeout = old })
	widenPickerSlack(t)
	f.mu.Lock()
	h.slowLaunchers = map[string]bool{"server": true}
	callStart := len(f.calls)
	f.mu.Unlock()

	if got := pickerNamesM7(t, s, "assistant"); !slices.Equal(got, []string{"gw"}) {
		t.Fatalf("managed launcher without a shell snapshot = %v", got)
	}

	f.mu.Lock()
	calls := slices.Clone(f.calls[callStart:])
	h.slowLaunchers = nil
	f.sessions["other"] = nil
	f.zshrc = map[string][]proto.Launcher{
		"server": {
			{Name: "cached-alias", Source: "zshrc"},
			{Name: "connected-runtime", Source: "agy", Agent: "agy", Assistant: true},
		},
		"other": {{Name: "other-machine", Source: "zshrc"}},
	}
	f.mu.Unlock()
	shellReads, ownServiceReads := 0, 0
	for _, call := range calls {
		if call.Method == assistantwire.DeviceLaunchersList && !strings.Contains(string(call.Params), `"cache_only":true`) {
			shellReads++
		}
		if call.Method == DeviceLaunchersOwnService {
			ownServiceReads++
		}
	}
	if shellReads != 1 {
		t.Fatalf("cold picker made %d shell reads, want 1", shellReads)
	}
	if ownServiceReads != 1 {
		t.Fatalf("cold picker made %d own-service reads, want 1 even on an older node", ownServiceReads)
	}
	// The timed-out read is remembered for launcherlist.FailureTTL (#22271, #22409): a picker inside that window answers at
	// once with what it knows and what the node holds (its connected runtime), though the shell answers again, without a
	// new scan, and the first picker past it asks the shell again.
	f.mu.Lock()
	h.heldLaunchers = map[string][]proto.Launcher{"server": {{Name: "connected-runtime", Source: "agy", Agent: "agy", Assistant: true}}}
	windowStart := len(f.calls)
	f.mu.Unlock()
	if got := pickerNamesM7(t, s, "assistant"); !slices.Equal(got, []string{"connected-runtime", "gw"}) {
		t.Fatalf("picker inside the failure window = %v", got)
	}
	f.mu.Lock()
	for _, call := range f.calls[windowStart:] {
		if call.Method == assistantwire.DeviceLaunchersList && !strings.Contains(string(call.Params), `"cache_only":true`) {
			t.Errorf("picker inside the failure window scanned the shell: %s", call.Params)
		}
	}
	h.heldLaunchers = nil
	f.mu.Unlock()
	advance(launcherlist.FailureTTL)
	if got := pickerNamesM7(t, s, "assistant"); !slices.Equal(got, []string{"cached-alias", "connected-runtime", "gw"}) {
		t.Fatalf("picker with live runtime = %v", got)
	}
	_ = s.ZshrcLaunchers(t.Context(), true)
	s.InvalidateLauncherListCache("server")
	f.mu.Lock()
	h.slowLaunchers = map[string]bool{"server": true}
	f.mu.Unlock()
	if got := pickerNamesM7(t, s, "assistant"); !slices.Equal(got, []string{"cached-alias", "gw"}) {
		t.Fatalf("picker during shell timeout = %v", got)
	}

	f.mu.Lock()
	h.slowLaunchers = nil
	f.zshrc["server"] = []proto.Launcher{{Name: "live-alias", Source: "zshrc"}}
	f.mu.Unlock()
	advance(launcherlist.FailureTTL) // past the timed-out read's failure window
	if got := pickerNamesM7(t, s, "assistant"); !slices.Equal(got, []string{"live-alias", "gw"}) {
		t.Fatalf("picker after shell recovery = %v", got)
	}
}

// Past the shell list's timeout the node still answers what it holds, its connected runtimes included: the main chat's
// menu keeps a connected agy runtime, able to run the assistant. The hub's last-seen list fills in shell launchers only
// while the node holds no scan of its own, and never a runtime the node no longer has.
func TestMainChatPickerKeepsConnectedRuntimeDuringShellTimeout(t *testing.T) {
	s, f := mainChatFixture(t)
	h := useHostM7(s, f)
	old := LauncherSyncTimeout
	LauncherSyncTimeout = 50 * time.Millisecond
	t.Cleanup(func() { LauncherSyncTimeout = old })
	agy := proto.Launcher{Name: "agy", Source: "agy", Agent: "agy", Assistant: true}
	gone := proto.Launcher{Name: "gone-runtime", Source: "agy", Agent: "agy", Assistant: true}
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "cached-alias", Source: "zshrc"}, agy, gone}}
	f.mu.Unlock()
	_ = s.ZshrcLaunchers(t.Context(), true) // the hub's last-seen list
	s.InvalidateLauncherListCache("server")
	picker := func(held ...proto.Launcher) []string {
		t.Helper()
		f.mu.Lock()
		h.slowLaunchers = map[string]bool{"server": true}
		h.heldLaunchers = map[string][]proto.Launcher{"server": held}
		f.mu.Unlock()
		var out struct {
			Launchers []assistantwire.ConfiguredLauncher `json:"launchers"`
		}
		r := requestM7(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant", "")
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatalf("picker: %d %s", r.Code, r.Body.String())
		}
		var names []string
		for _, l := range out.Launchers {
			names = append(names, l.Name)
			if l.Name == "agy" && !l.Assistant {
				t.Fatalf("connected agy lost its assistant capability: %+v", l)
			}
		}
		return names
	}

	// The node holds no scan yet: its runtime and the last-seen alias, not the runtime it no longer has.
	if names := picker(agy); !slices.Contains(names, "agy") || !slices.Contains(names, "cached-alias") || slices.Contains(names, "gone-runtime") {
		t.Fatalf("picker during shell timeout = %v, want agy and cached-alias without gone-runtime", names)
	}
	// The node holds a scan in which the alias was removed: the last-seen list does not bring it back.
	if names := picker(agy, proto.Launcher{Name: "live-alias", Source: "zshrc"}); !slices.Contains(names, "live-alias") ||
		slices.Contains(names, "cached-alias") || slices.Contains(names, "gone-runtime") {
		t.Fatalf("picker with the node's own scan = %v, want live-alias and agy only from the node", names)
	}
}

// At production proportions, the node's held list taking most of its slack (a tenth of the sync timeout) leaves the
// own-service probe after it its own slack: a provider that skips the agent's own service is still listed as unavailable.
func TestMainChatPickerKeepsOwnServiceWindowAfterHeldList(t *testing.T) {
	s, f := mainChatFixture(t)
	h := useHostM7(s, f)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "m1", OwnService: proto.OwnServiceSkip}})
	old := LauncherSyncTimeout
	LauncherSyncTimeout = 2 * time.Second
	t.Cleanup(func() { LauncherSyncTimeout = old })
	f.mu.Lock()
	h.slowLaunchers = map[string]bool{"server": true}
	h.heldLaunchers = map[string][]proto.Launcher{"server": {{Name: "agy", Source: "agy", Agent: "agy", Assistant: true}}}
	h.heldDelay = PickerSlack() * 9 / 10
	h.ownServiceDelay = PickerSlack() / 2
	f.ownServices = map[string]proto.OwnServiceState{"server/claude": {Agent: "claude", Known: true, Own: true, Via: "login"}}
	f.mu.Unlock()
	var out struct {
		Launchers   []assistantwire.ConfiguredLauncher `json:"launchers"`
		Unavailable []UnavailableLauncher              `json:"unavailable"`
	}
	if r := requestM7(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant", ""); r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
		t.Fatalf("picker: %d %s", r.Code, r.Body.String())
	}
	if !slices.ContainsFunc(out.Launchers, func(l assistantwire.ConfiguredLauncher) bool { return l.Name == "agy" }) {
		t.Fatalf("picker = %+v, want the node's held agy", out.Launchers)
	}
	if !slices.ContainsFunc(out.Unavailable, func(u UnavailableLauncher) bool { return u.Name == "gw" && u.Code == proto.CodeLauncherOwnService }) {
		t.Fatalf("unavailable = %+v, want gw with %s: the own-service probe ran out of time", out.Unavailable, proto.CodeLauncherOwnService)
	}
}

// The main chat's picker lists what the machine has now: a shell launcher added after the global discovery snapshot,
// and a runtime that declares it runs the assistant (a configured wrapper is the root's, which sends on it too).
func TestMainChatPickerUsesCurrentLauncherFacts(t *testing.T) {
	t.Run("shell added after the global discovery cache", func(t *testing.T) {
		s, f := mainChatFixture(t)
		_ = s.ModelProviders(t.Context()) // Prime the global discovery snapshot before the node's current list changes.
		s.InvalidateLauncherListCache("server")
		f.launcherList = append(f.launcherList, proto.Launcher{Name: "fresh-shell", Source: "zshrc", Agent: "claude"})
		if names := pickerNamesL1(t, s, "assistant"); !slices.Contains(names, "fresh-shell") {
			t.Fatalf("current shell launcher missing from assistant picker: %v", names)
		}
	})
	t.Run("runtime declares assistant capability", func(t *testing.T) {
		s, f := mainChatFixture(t)
		f.launcherList = append(f.launcherList, proto.Launcher{Name: "dsh-rt", Source: "dsh", Agent: "dsh", Assistant: true})
		if names := pickerNamesL1(t, s, "assistant"); !slices.Contains(names, "dsh-rt") {
			t.Fatalf("assistant-capable runtime missing from assistant picker: %v", names)
		}
	})
}

// Past the shell list's timeout the main chat's picker still applies a provider's own-service rule: one that skips the
// agent's own service, which the machine runs, is listed off with that reason, alone or next to one that does not.
func TestMainChatPickerChecksOwnServiceAfterShellTimeout(t *testing.T) {
	s, f := mainChatFixture(t)
	h := useHostM7(s, f)
	gw := StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", Model: "m1", OwnService: proto.OwnServiceSkip}}
	putLaunchers(t, s, gw, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "fallback", Model: "m1", OwnService: proto.OwnServiceUse}})
	old := LauncherSyncTimeout
	LauncherSyncTimeout = 50 * time.Millisecond
	t.Cleanup(func() { LauncherSyncTimeout = old })
	widenPickerSlack(t)
	f.mu.Lock()
	h.slowLaunchers = map[string]bool{"server": true}
	f.ownServices = map[string]proto.OwnServiceState{"server/claude": {Agent: "claude", Known: true, Own: true, Via: "login"}}
	f.mu.Unlock()
	picker := func() (names []string, off []UnavailableLauncher) {
		t.Helper()
		var out struct {
			Launchers   []assistantwire.ConfiguredLauncher `json:"launchers"`
			Unavailable []UnavailableLauncher              `json:"unavailable"`
		}
		if r := requestM7(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant", ""); r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatalf("picker: %d %s", r.Code, r.Body.String())
		}
		for _, l := range out.Launchers {
			names = append(names, l.Name)
		}
		return names, out.Unavailable
	}
	if names, off := picker(); !slices.Equal(names, []string{"fallback"}) || len(off) != 1 || off[0].Name != "gw" || off[0].Code != proto.CodeLauncherOwnService {
		t.Fatalf("picker during shell timeout = %v, unavailable %+v; want [fallback] and gw with %s", names, off, proto.CodeLauncherOwnService)
	}
	putLaunchers(t, s, gw)
	if names, off := picker(); len(names) != 0 || len(off) != 1 || off[0].Name != "gw" || off[0].Code != proto.CodeLauncherOwnService {
		t.Fatalf("picker with only a skipped provider = %v, unavailable %+v; want an unavailable gw with %s", names, off, proto.CodeLauncherOwnService)
	}
}

func TestMainChatPickerDefaultUsesFreshAlias(t *testing.T) {
	s, f := mainChatFixture(t)
	if err := s.SaveModelRecord(t.Context(), "assistant", 0, assistantwire.ModelBinding{Provider: "launcher.live-alias"}); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.launcherList = []proto.Launcher{{Name: "live-alias", Source: "zshrc", Model: "example-model"}}
	f.mu.Unlock()
	r := request(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant", "")
	var res struct {
		Default struct {
			Provider string
			Model    string
		}
	}
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &res) != nil ||
		res.Default.Provider != "live-alias" || res.Default.Model != "example-model" {
		t.Fatalf("picker lost the configured alias default: %d %s", r.Code, r.Body.String())
	}
}

func TestMainChatPickerDefaultRequiresLauncherBinding(t *testing.T) {
	s, _ := mainChatFixture(t)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "messages", Kind: "api", API: "messages", Model: "configured-model",
	}})
	ctx := t.Context()
	read := func() map[string]string {
		t.Helper()
		r := request(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant", "")
		var out struct{ Default map[string]string }
		if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &out) != nil {
			t.Fatalf("picker response: %d %s", r.Code, r.Body.String())
		}
		return out.Default
	}
	if err := s.SaveModelRecord(ctx, "assistant", 0, assistantwire.ModelBinding{Provider: "legacy.ai"}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != nil {
		t.Fatalf("API binding without a launcher supplied a picker default: %v", got)
	}
	if err := s.SaveModelRecord(ctx, "assistant", 1, assistantwire.ModelBinding{Provider: "launcher.messages"}); err != nil {
		t.Fatal(err)
	}
	if got := read(); got["provider"] != "messages" || got["model"] != "configured-model" || got["model_source"] != "launcher" {
		t.Fatalf("Messages provider's launcher default = %v", got)
	}
}

func TestMainChatPickerShellTimeoutWithoutChoicesStaysRetryable(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	useHostM7(s, f).slowLaunchers = map[string]bool{"server": true}
	old := LauncherSyncTimeout
	LauncherSyncTimeout = 50 * time.Millisecond
	t.Cleanup(func() { LauncherSyncTimeout = old })

	for _, refresh := range []string{"", "&refresh=1"} {
		r := requestM7(s, "GET", "/api/v1/machines/server/launchers?purpose=assistant"+refresh, "")
		if r.Code != 502 || !strings.Contains(r.Body.String(), `"code":"timeout"`) {
			t.Fatalf("picker without choices (%q) = %d %s", refresh, r.Code, r.Body.String())
		}
	}
}

// Every client replays these candidates: an assistant-purpose read adds the eligible Messages API provider and keeps
// the declared runtime and managed Codex. New Agent keeps its generic launcher answer (Direct APIs are not Agents).
func TestMainChatPickerReplaysSharedLauncherFixture(t *testing.T) {
	var fixture struct {
		Version int `json:"version"`
		Cases   []struct {
			Name       string `json:"name"`
			Candidates []struct {
				Name      string `json:"name"`
				Kind      string `json:"kind"`
				API       string `json:"api"`
				Agent     string `json:"agent"`
				Source    string `json:"source"`
				BaseURL   string `json:"base_url"`
				Model     string `json:"model"`
				Assistant bool   `json:"assistant"`
			} `json:"candidates"`
			Assistant []string `json:"assistant"`
			AgentNew  []string `json:"agent_new"`
		} `json:"cases"`
	}
	raw, err := os.ReadFile("../../../../spec/fixtures/assistant-launchers/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.Version != 1 || len(fixture.Cases) != 1 {
		t.Fatalf("fixture version/cases: %d/%d", fixture.Version, len(fixture.Cases))
	}
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			f := newFakeHub().withMachine()
			s := newTestService(t, f)
			var managed []StoredLauncher
			for _, c := range tc.Candidates {
				switch c.Kind {
				case "runtime":
					f.launcherList = append(f.launcherList, proto.Launcher{Name: c.Name, Source: c.Source, Agent: c.Agent, Model: c.Model, Assistant: c.Assistant})
				case "api", "launcher":
					managed = append(managed, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
						Kind: c.Kind, API: c.API, Name: c.Name, Agent: c.Agent, BaseURL: c.BaseURL, Model: c.Model,
					}})
				default:
					t.Fatalf("candidate %s has unknown kind %q", c.Name, c.Kind)
				}
			}
			putLaunchers(t, s, managed...)
			if got := pickerNamesL1(t, s, "assistant"); !slices.Equal(got, tc.Assistant) {
				t.Fatalf("assistant choices = %v, want %v", got, tc.Assistant)
			}
			if got := pickerNamesL1(t, s, "agent.new"); !slices.Equal(got, tc.AgentNew) {
				t.Fatalf("generic New Agent choices = %v, want %v", got, tc.AgentNew)
			}
		})
	}
}

// Plain CLI fallbacks for agy and omp (Source "zshrc", Assistant false when their companion runtime is away) stay out
// of the assistant picker and in unavailable; once the companion connects with Assistant true, agy is offered.
func TestPlainAgyAndOmpRequireConnectedAssistantRuntime(t *testing.T) {
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{
		{Name: "claude"},
		{Name: "agy", Source: "zshrc", Agent: "agy"},
		{Name: "omp", Source: "zshrc", Agent: "omp"},
	}
	s := newTestService(t, f)
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "agy-gw", Agent: "agy", BaseURL: "https://gw.example", Model: "m1"}})
	if got := strings.Join(pickerNamesL1(t, s, "assistant"), ","); got != "claude" {
		t.Fatalf("assistant without runtime: %s", got)
	}
	if got := strings.Join(pickerNamesL1(t, s, "agent.new"), ","); got != "claude,agy,omp,agy-gw" {
		t.Fatalf("agent.new without runtime: %s", got)
	}

	f.launcherList = []proto.Launcher{
		{Name: "claude"},
		{Name: "agy", Source: "agy", Agent: "agy", Assistant: true},
		{Name: "omp", Source: "zshrc", Agent: "omp"},
	}
	s.InvalidateLauncherListCache("server")
	if got := strings.Join(pickerNamesL1(t, s, "assistant"), ","); got != "claude,agy,agy-gw" {
		t.Fatalf("assistant with agy runtime: %s", got)
	}
}

// A main chat on a launcher that Model settings' provider list leaves out, but the main chat's picker offers on its
// computer, is not "Provider missing or incompatible" (#11772): a runtime that runs it (DSH declaring caps.assistant), or
// a hub.json wrapper only that computer names. Its status is the one any launcher there gets, and the uses that follow
// the main chat say the same. The room keeps its own word for a runtime (TestMeetingRoomExplainsAMainChatOnARuntime).
func TestMainChatOnARuntimeIsNotIncompatible(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "dsh-rt", Source: "dsh", Agent: "dsh", Assistant: true}, {Name: "cc", Source: "zshrc"}}}
	f.hello.Models.Launchers = map[string][]assistantwire.ConfiguredLauncher{"server": {{Launcher: proto.Launcher{Name: "cc-wrapper"}, AgentType: "claude"}}}
	f.mu.Unlock()
	names, providers := pickerNamesL1(t, s, "assistant"), s.ModelProviders(ctx)
	for _, name := range []string{"dsh-rt", "cc-wrapper"} {
		if !slices.Contains(names, name) {
			t.Fatalf("the main chat can't run on %s, so this proves nothing: %v", name, names)
		}
		if slices.ContainsFunc(providers, func(v ModelProvider) bool { return v.ID == "launcher."+name }) {
			t.Fatalf("the provider list names %s, so this proves nothing", name)
		}
		setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher." + name})
		for _, id := range []string{"assistant", "schedule", PurposeSupervise} {
			if p := purposeOf(t, s, id); p.Effective.Provider != "launcher."+name || p.Status != ModelUnverified {
				t.Fatalf("%s on %s: %+v; want status %q", id, name, p, ModelUnverified)
			}
		}
	}
}

// A runtime's launcher the main chat can't run on is still "Provider missing or incompatible": one that does not declare
// the assistant, and one gone from its computer's list after the main chat was set to it.
func TestMainChatOnAMissingRuntimeIsIncompatible(t *testing.T) {
	ctx := context.Background()
	t.Run("without the assistant capability", func(t *testing.T) {
		s, f, _ := modelService(t)
		f.mu.Lock()
		f.zshrc = map[string][]proto.Launcher{"server": {{Name: "dsh-rt", Source: "dsh", Agent: "dsh"}, {Name: "cc", Source: "zshrc"}}}
		f.mu.Unlock()
		if names := pickerNamesL1(t, s, "assistant"); slices.Contains(names, "dsh-rt") {
			t.Fatalf("the picker offers a runtime without the capability, so this proves nothing: %v", names)
		}
		setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.dsh-rt"})
		if p, want := purposeOf(t, s, "assistant"), Mc(s.RequestCtxLang(ctx), "status_provider_incompatible"); p.Status != want {
			t.Fatalf("a runtime that can't run the main chat: %+v; want status %q", p, want)
		}
	})
	t.Run("gone from the computer", func(t *testing.T) {
		s, f, _ := modelService(t)
		f.mu.Lock()
		f.zshrc = map[string][]proto.Launcher{"server": {{Name: "dsh-rt", Source: "dsh", Agent: "dsh", Assistant: true}, {Name: "cc", Source: "zshrc"}}}
		f.mu.Unlock()
		setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.dsh-rt"})
		if p := purposeOf(t, s, "assistant"); p.Status != ModelUnverified {
			t.Fatalf("on the runtime while it is there: %+v; want status %q", p, ModelUnverified)
		}
		f.mu.Lock()
		f.zshrc = map[string][]proto.Launcher{"server": {{Name: "cc", Source: "zshrc"}}}
		f.mu.Unlock()
		s.ZshrcLaunchers(ctx, true) // the computer's list as it is now: the runtime has gone
		if p, want := purposeOf(t, s, "assistant"), Mc(s.RequestCtxLang(ctx), "status_provider_incompatible"); p.Effective.Provider != "launcher.dsh-rt" || p.Status != want {
			t.Fatalf("on a runtime gone from the computer: %+v; want status %q", p, want)
		}
	})
}

// A Persona-managed provider in the computer's scope takes the place of the computer's own launcher by its name, in the
// picker and in mainChatFit. Managed Codex is a supported native assistant path;
// its shadowed shell alias cannot change the effective provider or model.
func TestMainChatOnAManagedCodexProviderOverItsOwnLauncher(t *testing.T) {
	s, f, _ := modelService(t)
	ctx := context.Background()
	f.mu.Lock()
	f.zshrc = map[string][]proto.Launcher{"server": {{Name: "cx", Source: "zshrc"}, {Name: "cc", Source: "zshrc"}}}
	f.mu.Unlock()
	setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.cx"})
	if p := purposeOf(t, s, "assistant"); p.Status != ModelUnverified {
		t.Fatalf("on the computer's own Claude alias: %+v; want status %q, or this proves nothing", p, ModelUnverified)
	}
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "cx", Agent: "codex", BaseURL: "https://gw.example/v1", Model: "gpt"}})
	if names := pickerNamesL1(t, s, "assistant"); !slices.Contains(names, "cx") {
		t.Fatalf("the main chat's picker omitted the managed Codex provider: %v", names)
	}
	if fit, _ := s.MainChatFit(ctx, "server", "cx"); fit != MainChatFits {
		t.Fatalf("mainChatFit on the managed Codex provider: %v; want fits", fit)
	}
	want := ModelUnverified
	for _, id := range []string{"assistant", "schedule", PurposeSupervise} {
		if p := purposeOf(t, s, id); p.Effective.Provider != "launcher.cx" || p.Status != want {
			t.Fatalf("%s on the managed Codex provider cx: %+v; want status %q", id, p, want)
		}
	}
}

// Model settings' status asks no node (mainChatOffers): with the main chat on a runtime's launcher and a Persona-managed
// provider that skips a computer with its own service, but no answer on that yet or one out of date, reading the model
// configuration does not ask the node (launchers.own_service, up to ownServiceWait each time). The pickers still ask.
func TestMainChatStatusAsksNoNodeAboutItsOwnService(t *testing.T) {
	for name, stale := range map[string]bool{"no answer yet": false, "an answer out of date": true} {
		t.Run(name, func(t *testing.T) {
			s, f, _ := modelService(t)
			f.mu.Lock()
			f.zshrc = map[string][]proto.Launcher{"server": {{Name: "dsh-rt", Source: "dsh", Agent: "dsh", Assistant: true}, {Name: "cc", Source: "zshrc"}}}
			f.ownServices = map[string]proto.OwnServiceState{"server/claude": {Agent: "claude", Known: true, Own: true}}
			f.mu.Unlock()
			putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1", OwnService: proto.OwnServiceSkip}})
			setModel(t, s, "assistant", assistantwire.ModelBinding{Provider: "launcher.dsh-rt"})
			if stale {
				s.models.OwnMu.Lock()
				s.models.Own = map[string]OwnSeen{"server/claude": {St: proto.OwnServiceState{Agent: "claude", Known: true, Own: true}, At: time.Now().Add(-2 * OwnServiceFresh)}}
				s.models.OwnMu.Unlock()
			}
			asked := func() int {
				f.mu.Lock()
				defer f.mu.Unlock()
				return len(slices.DeleteFunc(slices.Clone(f.calls), func(c assistantwire.DeviceCall) bool { return c.Method != DeviceLaunchersOwnService }))
			}
			for _, id := range []string{"assistant", "schedule", PurposeSupervise} {
				if p := purposeOf(t, s, id); p.Effective.Provider != "launcher.dsh-rt" || p.Status != ModelUnverified {
					t.Fatalf("%s on the runtime: %+v; want status %q", id, p, ModelUnverified)
				}
			}
			if r := modelRequest(s, "GET", "", ""); r.Code != 200 {
				t.Fatalf("%d %s", r.Code, r.Body.String())
			}
			if n := asked(); n != 0 {
				t.Fatalf("reading the model configuration asked the node about its own service %d times", n)
			}
			pickerNamesL1(t, s, "agent.new")
			if asked() == 0 {
				t.Fatal("New Agent's picker did not ask either, so this proves nothing")
			}
		})
	}
}

// widenPickerSlack keeps the shell's timeout short but gives the held-list read and own-service probes a window a loaded
// machine meets: a tenth of a 50 ms timeout leaves them about 10 ms.
func widenPickerSlack(t *testing.T) {
	t.Helper()
	old := pickerSlackFloor
	pickerSlackFloor = 250 * time.Millisecond
	t.Cleanup(func() { pickerSlackFloor = old })
}
