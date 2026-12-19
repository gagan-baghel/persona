package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// The root's fake hub and Service as the models tests that moved here from the root's models_*_test.go and
// launcher_*_test.go files (#7891) use them, beyond what hubST and hostST answer: those tests read the schedule's own
// answers (its tasks, TaskModelOn, TaskModelBaseline), which the models package cannot import, so they run here on
// the real schedule. Each answer is the root's, for what these tests set up; a models Host method none of them reaches
// is the nil Host's (modelsTestHost), and panics. The names carry the suffix SM so that tests moved here by another
// change at the same time cannot declare the same name twice.

// hubSM is hubST with what these tests read of the root's fakeHub besides it: the launcher lists the nodes were asked
// for (the root fake's calls and launcherListParams).
type hubSM struct {
	*hubST
	// listCalls are the launchers.list calls in order, each with its machine and params.
	listCalls []launcherListCallSM
}

type launcherListCallSM struct {
	device string
	params map[string]any
	// listed: the call reached the root fake's own answers (a machine it has, no answer of the test's), where it notes
	// the params (launcherListParams); it counts every call (calls) before that.
	listed bool
}

// newFakeHubSM is the root's newFakeHub: no machine, nothing answered.
func newFakeHubSM() *hubSM { return &hubSM{hubST: newFakeHubST()} }

// withMachine adds the assistant's machine "server" (no sessions yet).
func (f *hubSM) withMachine() *hubSM {
	f.hubST.withMachine()
	return f
}

// call is the root fake's DeviceCall. It notes each launchers.list call, as the root fake's calls and
// launcherListParams. Like the root fake, it checks the machine and a test's own answer (both hubST's) before its own
// answers below; the rest is hubST's.
func (f *hubSM) call(ctx context.Context, device, method string, params any) (any, error) {
	f.mu.Lock()
	_, known := f.sessions[device]
	own := known && f.nodes[method] == nil
	f.mu.Unlock()
	if method == assistantwire.DeviceLaunchersList {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		var a map[string]any
		_ = json.Unmarshal(raw, &a)
		f.mu.Lock()
		f.listCalls = append(f.listCalls, launcherListCallSM{device: device, params: a, listed: own})
		f.mu.Unlock()
	}
	if !own {
		return f.hubST.call(ctx, device, method, params)
	}
	switch method {
	case assistantwire.DeviceClaudeSettings:
		// The root fake has no case for it: its answer to such a method, {} (no settings).
		return map[string]any{}, nil
	case models.DeviceLaunchersCatalog:
		// The root fake's nodes take launchers.catalog only when a test sets catalogNodes, which none here does: a node
		// from before it.
		return nil, fmt.Errorf("unknown method %s", method)
	case assistantwire.DeviceLaunchersManaged:
		// The root fake takes the providers an older node is given (what it keeps of them, managed, no test here reads).
		return map[string]any{"ok": true}, nil
	}
	return f.hubST.call(ctx, device, method, params)
}

// appCall is the root fake's AppCall for what these tests' code asks of the hub's apps besides hubST's: the
// extensions' model lists, none (the root fake's modelExts, which no test here sets).
func (f *hubSM) appCall(ctx context.Context, app, method string, params any) (any, error) {
	if app == assistantwire.AppPlugins && method == assistantwire.PluginsModels {
		return map[string]any{"extensions": nil}, nil
	}
	return f.hubST.appCall(ctx, app, method, params)
}

// setLauncherRecoverySM is the root's tests setting f.hello.Models.LauncherRecovery: the hub hello's launcher recovery
// policies, which every Service on the hub reads from then on.
func (f *hubSM) setLauncherRecoverySM(policies map[string]assistantwire.LauncherRecovery) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hello.Models.LauncherRecovery = policies
	f.syncLocked()
}

// launcherListCallsSM is the root's launcherListCalls (launcher_recovery_test.go): the launchers.list params in order.
func launcherListCallsSM(f *hubSM) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, c := range f.listCalls {
		if c.listed {
			out = append(out, c.params)
		}
	}
	return out
}

// countLauncherListRPCsSM is the root's countLauncherListRPCs (testkit_launcher_test.go): the launchers.list calls to
// machine (every machine for "").
func countLauncherListRPCsSM(f *hubSM, machine string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.listCalls {
		if machine == "" || call.device == machine {
			n++
		}
	}
	return n
}

// modelsHostSM is the models component's Host as the root's modelsHost (models_wire.go) answers it for these tests:
// modelsHostST, with the schedule's own task views.
type modelsHostSM struct{ *modelsHostST }

// TaskViews is the schedule's own, as the root's modelsHost answers it.
func (h *modelsHostSM) TaskViews(ctx context.Context) []assistantwire.TaskView {
	return h.schedule.TaskViews(ctx)
}

// SecretRefs is the root's Service.refs: the provider extensions' launcher secrets, none here (the root's tests'
// Service is given no extensions, SetExtensions).
func (h *modelsHostSM) SecretRefs() models.LauncherSecrets { return nil }

// NodeSessionsWhere is the root's nodeSessionsWhere with no device layer (Service.devs nil, as the root's tests'
// Service has; DeviceLayer here is none too): no sessions.
func (h *modelsHostSM) NodeSessionsWhere(string, func(*proto.Session) bool) ([]proto.Session, int) {
	return nil, 0
}

// MachinePending is the root's machinePending with no machine trust list (Options.Trust nil, as the root's tests'
// Service has): no computer waits to be confirmed.
func (h *modelsHostSM) MachinePending(context.Context, string) bool { return false }

// OrcaChatStarts: the root's tests' Service is given no OrcaChats (Options{}), so no computer starts New Agents as Orca
// chats (modelsHost.OrcaChatStarts).
func (h *modelsHostSM) OrcaChatStarts(context.Context, string) bool { return false }

// The root's per-request device list memo (devices_list_cache.go), which the models' routes put on each request: the
// base keeps no device list to share (its devices are what the hub set), so only the mark the models read, and the
// models' settings memo the root's memo turns on with it.

type requestDeviceMemoSM struct{}

// WithRequestDeviceMemo is the root's withRequestDeviceMemo.
func (h *modelsHostSM) WithRequestDeviceMemo(ctx context.Context) context.Context {
	return context.WithValue(models.WithSettingsMemo(ctx), requestDeviceMemoSM{}, true)
}

// WithoutRequestDeviceMemo is the root's withoutRequestDeviceMemo: both memos off for what follows.
func (h *modelsHostSM) WithoutRequestDeviceMemo(ctx context.Context) context.Context {
	if on, _ := ctx.Value(requestDeviceMemoSM{}).(bool); !on {
		return ctx
	}
	ctx = context.WithValue(ctx, requestDeviceMemoSM{}, nil)
	return context.WithValue(ctx, models.SettingsMemoKey{}, nil)
}

// newServiceOnSM is the root's newServiceOn on hub f: newServiceOnST's schedule, with the models component the root's
// New makes (its secret key with no file named, its routes, served as the root's Service served them) on modelsHostSM,
// and the fake hub's launchers each taken as opted in (the root's withSettings).
func newServiceOnSM(t testing.TB, f *hubSM, st platform.Store) *Component {
	t.Helper()
	c := newServiceOnST(t, f.hubST, st)
	l4 := c.host.(*hostST).hostL4
	l4.HandleCalls(f.call)
	l4.HandleAppCalls(f.appCall)
	mh := &modelsHostSM{&modelsHostST{tagsModelHost: &tagsModelHost{&modelsTestHost{base: l4.FakeBase}}, FakeBase: l4.FakeBase, schedule: c}}
	m := models.New(mh)
	m.SetModelsSecret(secretkey.NewWithFallback(""))
	m.ModelPickRoutes()
	m.LastGoodRoutes()
	m.ExecutionRoutes()
	m.ModelConfigRoutes()
	m.PurposeHealthRoutes()
	m.ModelProfileRoutes()
	m.LauncherRoutes()
	m.MachineLauncherRoutes()
	m.LauncherQuotaRoutes()
	m.ProviderProbeRoutes()
	m.ProviderCatalogRoutes()
	m.LauncherImportRoutes()
	m.LauncherHealthRoutes()
	m.AllowAllDiscovered(true)
	l4.models = m
	return c
}

// newTestServiceSM is the root's newTestService on hub f: a memory database of its own. The root's also gives the hub's
// hello its fake model connection (fakeModel), which these tests assert nothing of: in the root it only puts the legacy
// connections into the provider lists that the launcher-list test's agent.new and default reads build, and takes one
// port probe (GET /) during the picker test, which it answers not found. No hub here has it.
func newTestServiceSM(t testing.TB, f *hubSM) *Component {
	return newServiceOnSM(t, f, &platformtest.MemStore{})
}

// modelServiceSM is the root's modelService (testkit_models_test.go): an assistant on a fake hub with one machine
// (server) whose hello has no model connection (the root's ownModels; no hub here gives its hello the fake model). The
// root's store is a downStore, which none of these tests takes down: a MemStore here.
func modelServiceSM(t *testing.T) (*Component, *hubSM) {
	t.Helper()
	f := newFakeHubSM().withMachine()
	return newServiceOnSM(t, f, &platformtest.MemStore{}), f
}

// modelRequestSM is the root's modelRequest (testkit_models_test.go): method on the model configuration, or on its
// purpose id.
func modelRequestSM(s *Component, method, id, body string) *httptest.ResponseRecorder {
	path := "/api/v1/model-config"
	if id != "" {
		path += "/purposes/" + id
	}
	r := httptest.NewRecorder()
	serveST(s).ServeHTTP(r, httptest.NewRequest(method, path, strings.NewReader(body)))
	return r
}

// purposeOfSM is the root's purposeOf (testkit_models_test.go): the purpose id as the model configuration route
// answers it.
func purposeOfSM(t *testing.T, s *Component, id string) models.ModelPurpose {
	t.Helper()
	r := modelRequestSM(s, "GET", id, "")
	if r.Code != 200 {
		t.Fatalf("%s: %d %s", id, r.Code, r.Body.String())
	}
	var out struct {
		Purpose models.ModelPurpose `json:"purpose"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Purpose
}

// addScheduledTaskSM is the root's addScheduledTask (testkit_models_test.go): task saved with the schedule's others.
func addScheduledTaskSM(t *testing.T, s *Component, task Task) {
	t.Helper()
	sc := s.LoadSchedule(context.Background())
	sc.Mu.Lock()
	defer sc.Mu.Unlock()
	if err := s.SaveLocked(sc, append(sc.Tasks, task)); err != nil {
		t.Fatal(err)
	}
}

// launcherRecoverySecondSM is the product's launcher rediscovery second: a package variable is set before any test
// runs, as the root's productionWaits (main_test.go) keeps it.
var launcherRecoverySecondSM = func() time.Duration { _, second := models.LauncherRecoveryWaits(); return *second }()

// launcherWaitsSM gives a test the models' rediscovery waits for a missing launcher (models.LauncherRecoveryWaits) it
// had in the root until it ends: the root's TestMain (main_test.go) set the poll and the second to 250 ms, and
// fastLauncherRecovery, fastLauncherBudget (testkit_launcher_test.go) and productionWait (main_test.go) set them from
// there. This package's TestMain shortens neither.
func launcherWaitsSM(t *testing.T, poll, second time.Duration) {
	t.Helper()
	p, s := models.LauncherRecoveryWaits()
	oldPoll, oldSecond := *p, *s
	*p, *s = poll, second
	t.Cleanup(func() { *p, *s = oldPoll, oldSecond })
}

// Fake aliases only: no real gateway, key or header. importKeyASM is the root's importKeyA (testkit_models_test.go).
const importKeyASM = "sk-test-import-a"

// hideAliasSM is the root's hideAlias (testkit_models_test.go): the alias every hide case imports from m1 ("Laptop"):
// its own gateway and key.
var hideAliasSM = models.ZshrcAlias{Alias: "acc", Command: "claude", File: "~/.bashrc", Env: map[string]string{
	"ANTHROPIC_BASE_URL": "https://a.example.com", "ANTHROPIC_API_KEY": importKeyASM, "ANTHROPIC_MODEL": "a1"}}

// hideRemoteSM is the root's hideRemote (testkit_models_test.go, which drops it with its last user, the case moved
// here): what another computer's node answers for its own aliases (err: no answer).
type hideRemoteSM struct {
	aliases []models.ZshrcAlias
	err     error
}

// hideTestHubOnSM is the root's hideTestHubOn (testkit_models_test.go, which folds it into hideTestHub, its one caller
// left, once the case moved here no longer calls it): an import hub with three computers, the assistant's (server),
// m1 (Laptop, imported from) and m2 (Studio), on store st; rc are their rc-file launchers, the other computers answer
// their own aliases from remote (none: they have none); asked are the computers other than m1 asked for theirs.
func hideTestHubOnSM(t *testing.T, st platform.Store, aliases []models.ZshrcAlias, rc map[string][]proto.Launcher, remote map[string]hideRemoteSM) (*Component, http.Handler, *[]string) {
	t.Helper()
	f := newFakeHubSM().withMachine()
	s := newServiceOnSM(t, f, st)
	devices := []assistantwire.Device{{ID: "server", Name: "server", Online: true, Reachable: true}, {ID: "m1", Name: "Laptop", Online: true, Reachable: true},
		{ID: "m2", Name: "Studio", Online: true, Reachable: true}}
	f.setDevices(devices...)
	for _, d := range devices {
		f.setSessions(d.ID) // a node answers there
	}
	f.mu.Lock()
	f.zshrc = rc
	f.mu.Unlock()
	var mu sync.Mutex
	asked := []string{}
	old := models.ZshrcAliases
	underLock := 0
	models.ZshrcAliases = func(_ context.Context, _ *models.Component, machine string) ([]models.ZshrcAlias, error) {
		if machine == "m1" {
			return aliases, nil
		}
		// No node is asked while the configuration lock is held (the import asks before it takes the lock).
		free := s.host.Models().ModelsConfigState().Mu.TryLock()
		if free {
			s.host.Models().UnlockModels()
		}
		mu.Lock()
		asked = append(asked, machine)
		if !free {
			underLock++
		}
		mu.Unlock()
		return remote[machine].aliases, remote[machine].err
	}
	t.Cleanup(func() {
		models.ZshrcAliases = old
		if underLock > 0 {
			t.Errorf("%d computers were asked for their aliases under the configuration lock", underLock)
		}
	})
	return s, serveST(s), &asked
}

// importRequestSM is the root's importRequest (models_import_test.go): method on m1's launcher import.
func importRequestSM(mux http.Handler, method, body string) *httptest.ResponseRecorder {
	r := httptest.NewRecorder()
	mux.ServeHTTP(r, httptest.NewRequest(method, "/api/v1/launchers/import?machine=m1", strings.NewReader(body)))
	return r
}

// previewProvidersSM is the root's previewProviders (models_import_test.go): the preview's providers.
func previewProvidersSM(t *testing.T, mux http.Handler) []models.ImportedProvider {
	t.Helper()
	r := importRequestSM(mux, "GET", "")
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	var out struct {
		Providers []models.ImportedProvider `json:"providers"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &out); err != nil || len(out.Providers) == 0 {
		t.Fatalf("%s: %v", r.Body.String(), err)
	}
	return out.Providers
}

// previewSourcesSM is the root's previewSources (models_import_test.go): the preview's sources of its first provider.
func previewSourcesSM(t *testing.T, mux http.Handler) []models.ImportSource {
	t.Helper()
	return previewProvidersSM(t, mux)[0].Sources
}

// importAnswerSM is the root's importAnswer (models_import_test.go): the import's answer to body, failing the test on
// anything but 200.
func importAnswerSM(t *testing.T, mux http.Handler, body string) models.LauncherImportResult {
	t.Helper()
	r := importRequestSM(mux, "POST", body)
	if r.Code != 200 {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	var res models.LauncherImportResult
	if err := json.Unmarshal(r.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

// importWatchedSM is the root's importWatched (models_import_test.go): what an import must not change, as text: the
// purposes' records, the tasks' and the profiles.
func importWatchedSM(t *testing.T, s *Component) string {
	t.Helper()
	ctx := context.Background()
	var b strings.Builder
	for _, id := range append(slices.Clone(models.ModelConfigIDs), "task.t1") {
		r, err := s.host.Models().ModelRecord(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(r)
		b.WriteString(id + " " + string(raw) + "\n")
	}
	ps, _, err := s.host.Models().ReadModelProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ps)
	b.Write(raw)
	return b.String()
}
