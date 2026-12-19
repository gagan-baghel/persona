package assistant

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/devicelist"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Test helpers of the launcher tests that tests in other files also use. A testkit_*_test.go file
// holds helpers only (no Test, Benchmark, Fuzz or Example functions) and carries no shard
// build tag, so every shard build of this package compiles it.

// paseoFitHub: pbox's engine is Paseo, whose providers are claude-sub, codex-cpa and krcc (a name its login shell has
// too); its own list (Settings, the main chat) is the shell's codex, krcc and traex. Model configuration › Agents runs
// the shell's codex.
func paseoFitHub(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.sessions["pbox"] = nil
	f.devices = []Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "pbox", Name: "pbox", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0", Engine: proto.EnginePaseo},
	}
	f.zshrc = map[string][]proto.Launcher{"pbox": {{Name: "codex", Agent: "codex", Source: "zshrc"}, {Name: "krcc", Source: "zshrc"}, {Name: "traex", Agent: "traex", Source: "zshrc"}}}
	f.hostLaunchers = map[string][]proto.Launcher{"pbox": {
		{Name: "claude-sub", Source: "paseo"}, {Name: "codex-cpa", Source: "paseo", Agent: "codex", PromptOptional: true}, {Name: "krcc", Source: "paseo"},
	}}
	f.agentModels = map[string][]proto.AgentModel{"codex-cpa": {{ID: "gpt-x", Default: true}}}
	s := newServiceOn(t, f, &profileTaskStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}})
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.codex", Model: "gpt-6", Effort: "xhigh"})
	return s, f
}

// containsAll: every one of words is in text (the notes are in the user's language; the names and values are not).
func containsAll(text string, words ...string) bool {
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

// launcherFitHub: Model configuration › Agents runs "gateway", which only box has (a ~/.zshrc function there); l4 has
// Claude Code and a launcher of its own; the hub machine's list can't be read.
func launcherFitHub(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.sessions["l4"], f.sessions["box"] = nil, nil
	f.devices = []Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "l4", Name: "l4", Home: "/home/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
		{ID: "box", Name: "box", Home: "/Users/me", Online: true, Reachable: true, ClaudeVersion: "2.1.0"},
	}
	f.zshrc = map[string][]proto.Launcher{
		"l4":  {{Name: "other", Source: "zshrc"}},
		"box": {{Name: "gateway", Source: "zshrc"}},
	}
	s := newServiceOn(t, f, &profileTaskStore{memStore: &memStore{}, plans: map[string]db.TaskPlanRow{}}) // plans and settings
	setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.gateway", Model: "gw-model", Effort: "high"})
	return s, f
}

func planID(t *testing.T, res string) string {
	t.Helper()
	id := regexp.MustCompile(`plan_[0-9a-f]+`).FindString(res)
	if id == "" {
		t.Fatalf("no plan in %q", res)
	}
	return id
}

// unset: a start param that says nothing (absent, or "" as the node takes it).
func unset(v any) bool {
	s, _ := v.(string)
	return s == ""
}

// saveTier makes a model profile with tier name in use.
func saveTier(t *testing.T, s *Service, name string, tier models.ModelTier) {
	t.Helper()
	ctx := context.Background()
	ps := models.ModelProfiles{Revision: 1, Profiles: []models.ModelProfile{{ID: "p", Name: "P", Tiers: map[string]models.ModelTier{name: tier}}}}
	if err := s.store().PutSetting(ctx, models.ModelProfilesKey, ps); err != nil {
		t.Fatal(err)
	}
	if err := s.store().PutSetting(ctx, models.ModelProfileStateKey, models.ModelProfileState{Active: "p"}); err != nil {
		t.Fatal(err)
	}
}

// todoIDOfPlan is the todo the first task of started plan id became.
func todoIDOfPlan(t *testing.T, s *Service, id string) string {
	t.Helper()
	p, err := s.loadPlan(context.Background(), id)
	if err != nil || p.Tasks[0].TodoID == "" {
		t.Fatalf("plan %s: %+v %v", id, p, err)
	}
	return p.Tasks[0].TodoID
}

// terminalRefusal is the node's refusal of a start whose new tab's shell had no launcher (node/shellmiss.go, #1642).
func terminalRefusal(code, launcher string) *rpc.Error {
	data, _ := json.Marshal(map[string]string{"delivered": "none", "launcher": launcher, "missing": launcher, "kind": "not_found",
		"where": "terminal", "pane_shell": "bash", "launcher_shell": "zsh", "rc_file": "~/.zshrc", "line": "bash: " + launcher + ": command not found"})
	return &rpc.Error{Code: code, Message: "the new tab's shell (bash) has no command " + launcher, Data: data}
}

// launcherHealthHub is a hub with three machines (the assistant's "server", a broken "l4", a healthy "box") that all run the
// launcher "work", which model settings › Agents starts with.
func launcherHealthHub(t *testing.T) (*Service, *fakeHub) {
	return launcherHealthHubOn(t, newTestService)
}

// launcherHealthHubOn is launcherHealthHub with the service made by mk (newStorelessService keeps plans in memory;
// with no database the model settings stay as it is, so tasks name the launcher).
func launcherHealthHubOn(t *testing.T, mk func(*testing.T, *fakeHub) *Service) (*Service, *fakeHub) {
	t.Helper()
	wasStagger := models.HealthStagger
	models.HealthStagger = 40 * time.Millisecond // the real one would add half a minute to every round here
	t.Cleanup(func() { models.HealthStagger = wasStagger })
	f := newFakeHub().withMachine()
	f.sessions["l4"], f.sessions["box"] = nil, nil
	f.devices = []Device{
		{ID: "server", Name: "server", Home: "/home/me", Online: true, Reachable: true},
		{ID: "l4", Name: "l4", Home: "/home/me", SSHHost: "l4-ssh", Online: true, Reachable: true},
		{ID: "box", Name: "box", Home: "/Users/me", Online: true, Reachable: true},
	}
	f.launcherList = []proto.Launcher{{Name: "work"}}
	f.checks = map[string]proto.LauncherCheck{
		"l4/work": {Agent: "claude", Error: `API Error: 400 Bare Claude model name cannot be routed`},
	}
	f.hello.Agents.LauncherHealth.Enabled = new(true) // off unless hub.json says so
	s := mk(t, f)
	if s.store() != nil {
		setModel(t, s, "agent.new", ModelBinding{Provider: "launcher.work"})
	}
	return s, f
}

func healthState(s *Service, machine, launcher string) models.LauncherHealth {
	r, _ := s.models().LauncherHealth(context.Background(), machine, launcher)
	return r
}

// launcherNamesAt is what GET path offers, in order.
func launcherNamesAt(t *testing.T, s *Service, path string) []string {
	t.Helper()
	var body struct {
		Launchers []models.LauncherWithHealth `json:"launchers"`
	}
	raw := getJSON(t, s, path)
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	names := make([]string, 0, len(body.Launchers))
	for _, l := range body.Launchers {
		names = append(names, l.Name)
	}
	return names
}

func getJSON(t *testing.T, s *Service, path string) []byte {
	t.Helper()
	w := serve(s, "GET", path, "")
	if w.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, w.Code, w.Body)
	}
	return w.Body.Bytes()
}

func countLauncherListRPCs(f *fakeHub, machine string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call.Method == DeviceLaunchersList && (machine == "" || call.Device == machine) {
			n++
		}
	}
	return n
}

func freezeDeviceListCache(s *Service) {
	now := time.Now()
	s.devicesList = devicelist.New[devicesListReply](func() time.Time { return now })
}

func launcherListTestClock(s *Service) func(time.Duration) {
	var mu sync.Mutex
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	s.models().ModelsConfigState().LauncherLists.UseClock(func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	})
	return func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
	}
}

// The machine of these tests lists plain claude, a ~/.zshrc Codex alias, a Paseo provider, a runtime that runs the
// assistant, TRAE CLI, and the managed launchers: one Claude, one Codex.
func mainChatFixture(t *testing.T) (*Service, *fakeHub) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.launcherList = []proto.Launcher{
		{Name: "claude"},
		{Name: "cx", Agent: "codex"},
		{Name: "cc-relay", Source: "paseo"},
		{Name: "agy-rt", Source: "agy", Agent: "agy", Assistant: true},
		{Name: "traex", Agent: "traex", BaseURL: "(traex)"},
	}
	s := newTestService(t, f)
	putLaunchers(t, s,
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "gw", BaseURL: "https://gw.example", Model: "m1"}},
		models.StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: "codex-gw", Agent: "codex", BaseURL: "https://gw.example/v1", Model: "gpt"}})
	return s, f
}

func pickerNames(t *testing.T, s *Service, purpose string) []string {
	t.Helper()
	r := request(s, "GET", "/api/v1/machines/server/launchers?purpose="+purpose, "")
	if r.Code != 200 {
		t.Fatalf("%s: %d %s", purpose, r.Code, r.Body.String())
	}
	var out struct {
		Launchers []ConfiguredLauncher `json:"launchers"`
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

func fastLauncherRecovery(t *testing.T) {
	t.Helper()
	old := *launcherRecoveryPoll
	*launcherRecoveryPoll = 2 * time.Millisecond
	t.Cleanup(func() { *launcherRecoveryPoll = old })
}

// fastLauncherBudget is fastLauncherRecovery with a 100 ms second, for a run that waits out a missing launcher's whole
// budget. Not much less: the budget also bounds the first fresh discovery read, and one it cuts off fails the run.
func fastLauncherBudget(t *testing.T) {
	t.Helper()
	fastLauncherRecovery(t)
	shorten(t, launcherRecoverySecond, 100*time.Millisecond)
}

func setLauncherRecovery(f *fakeHub, waitSeconds int, fallbacks map[string][]string) {
	f.hello.Models.LauncherRecovery = map[string]LauncherRecovery{
		"server": {WaitSeconds: waitSeconds, Fallbacks: fallbacks},
	}
}

// fakeLauncherSecrets is a provider extension for exv:// references, with what extmgr keeps of launcher keys: values
// by reference, every resolution that reached the provider noted, a kept value answering until it is revoked.
type fakeLauncherSecrets struct {
	mu       sync.Mutex
	values   map[string]string
	resolved []string // reference|launcher|machine
	forgot   []string
	// keeps: keep values as extmgr does (off: every use asks the provider). kept is what is kept, by
	// reference|launcher|machine; away: references whose provider cannot be asked now (not signed in).
	keeps bool
	kept  map[string]string
	away  map[string]bool
	// channelAsks counts ChannelSecret calls: a channel's key asks only on a save or a rotation.
	channelAsks int
}

func keptName(ref, launcher, machine string) string { return ref + "|" + launcher + "|" + machine }

// resolve is the provider's answer for ref, as extmgr's resolveSecret takes it (f.mu held): a revoking failure drops
// what is kept of ref.
func (f *fakeLauncherSecrets) resolve(ref, launcher, machine string) (string, error) {
	f.resolved = append(f.resolved, keptName(ref, launcher, machine))
	if f.away[ref] {
		return "", extmgr.NewSecretError("not_signed_in", i18n.Args{"provider": "Example Vault"})
	}
	if v, ok := f.values[ref]; ok {
		return v, nil
	}
	for k := range f.kept {
		if strings.HasPrefix(k, ref+"|") {
			delete(f.kept, k)
		}
	}
	return "", extmgr.NewSecretError("not_found", i18n.Args{"provider": "Example Vault"})
}

func (f *fakeLauncherSecrets) keep(ref, launcher, machine, v string) {
	if f.kept == nil {
		f.kept = map[string]string{}
	}
	for k := range f.kept {
		if strings.HasPrefix(k, ref+"|"+launcher+"|") {
			f.kept[k] = v
		}
	}
	f.kept[keptName(ref, launcher, machine)] = v
}

func (f *fakeLauncherSecrets) LauncherSecret(_ context.Context, ref, launcher, machine string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.kept[keptName(ref, launcher, machine)]
	if ok && f.keeps {
		return v, nil
	}
	fresh, err := f.resolve(ref, launcher, machine)
	switch {
	case err == nil:
		f.keep(ref, launcher, machine, fresh)
	case ok && f.keeps && f.away[ref]:
		return v, nil
	}
	return fresh, err
}

func (f *fakeLauncherSecrets) RefreshLauncherSecret(_ context.Context, ref, launcher, machine string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, err := f.resolve(ref, launcher, machine)
	if err == nil {
		f.keep(ref, launcher, machine, v)
	}
	return err
}

// ChannelSecret asks the provider every time, keeping nothing (extmgr's does the same): noted as ref|channel|.
func (f *fakeLauncherSecrets) ChannelSecret(_ context.Context, ref, channel string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.channelAsks++
	return f.resolve(ref, channel, "")
}

func (f *fakeLauncherSecrets) ForgetLauncherSecrets(launcher string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forgot = append(f.forgot, launcher)
	for k := range f.kept {
		if strings.Split(k, "|")[1] == launcher {
			delete(f.kept, k)
		}
	}
}

func (f *fakeLauncherSecrets) RetainLauncherSecrets(_ context.Context, keep func(launcher, machine, reference string) bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k := range f.kept {
		p := strings.Split(k, "|")
		if !keep(p[1], p[2], p[0]) {
			delete(f.kept, k)
			f.forgot = append(f.forgot, k)
		}
	}
}

// keptNames are the uses kept, sorted.
func (f *fakeLauncherSecrets) keptNames() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := slices.Collect(maps.Keys(f.kept))
	slices.Sort(out)
	return out
}

func (f *fakeLauncherSecrets) SecretProviderOf(ref string) (extension.SecretProvider, bool) {
	if !strings.HasPrefix(ref, "exv://") {
		return extension.SecretProvider{}, false
	}
	return extension.SecretProvider{Extension: "example-vault", Contribution: "vault", Name: "Example Vault"}, true
}

func (f *fakeLauncherSecrets) SecretReference(_ context.Context, ref string) *extmgr.SecretReferenceView {
	return &extmgr.SecretReferenceView{Provider: "example-vault", ProviderName: "Example Vault", Reference: ref, Title: "Item › " + ref[strings.LastIndex(ref, "/")+1:]}
}

func (f *fakeLauncherSecrets) noted() (resolved, forgot []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.resolved), slices.Clone(f.forgot)
}
