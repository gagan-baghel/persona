package models

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// What the tests that moved here from the root's models_test.go, models_custom_test.go, models_import_test.go and
// models_meeting_test.go (#7891) need beyond serviceHost: copies of root test helpers the root keeps for its own tests,
// and the root fake hub's answers serviceHost has no field for. Each says what of the root's it is. They carry the
// suffix L1 so that tests moved here by another change at the same time cannot declare the same name twice.

// downStoreL1 is the root's downStore (testkit_models): a MemStore whose settings cannot be read or written while
// failing is on, as a database that went away; its other methods are the MemStore's.
type downStoreL1 struct {
	*platformtest.MemStore
	mu   sync.Mutex
	fail bool
}

func (s *downStoreL1) failing(on bool) { s.mu.Lock(); s.fail = on; s.mu.Unlock() }

func (s *downStoreL1) down() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.fail }

func (s *downStoreL1) Setting(ctx context.Context, key string, out any) (bool, error) {
	if s.down() {
		return false, errors.New("database unavailable")
	}
	return s.MemStore.Setting(ctx, key, out)
}
func (s *downStoreL1) SettingsPrefix(ctx context.Context, prefix string) (map[string]json.RawMessage, error) {
	if s.down() {
		return nil, errors.New("database unavailable")
	}
	return s.MemStore.SettingsPrefix(ctx, prefix)
}
func (s *downStoreL1) PutSetting(ctx context.Context, key string, v any) error {
	if s.down() {
		return errors.New("database unavailable")
	}
	return s.MemStore.PutSetting(ctx, key, v)
}
func (s *downStoreL1) PutSettings(ctx context.Context, values map[string]any) error {
	if s.down() {
		return errors.New("database unavailable")
	}
	return s.MemStore.PutSettings(ctx, values)
}

// downModelServiceL1 is the root's modelService with the store it makes, a downStore: modelService's component on a
// downStoreL1, for the tests that take the database away.
func downModelServiceL1(t *testing.T) (*Component, *serviceHost, *downStoreL1) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.ownModels = true
	st := &downStoreL1{MemStore: &platformtest.MemStore{}}
	return newServiceOn(t, f, st), f, st
}

// lockModelsL1 has the nodes answer launchers.models as the root's fake hub does with its modelsLocked set to locked:
// serviceHost's answer (the launcher's agent and f.agentModels' list, empty when it has none) with the launcher's lock.
func lockModelsL1(f *serviceHost, locked map[string]string) {
	f.answerNode(assistantwire.DeviceLaunchersModels, func(_ string, params json.RawMessage) (any, error) {
		var a map[string]any
		_ = json.Unmarshal(params, &a)
		name, _ := a["name"].(string)
		list := f.agentModels[name] // a node answers with f.mu held
		if list == nil {
			list = []proto.AgentModel{}
		}
		return proto.LauncherModels{Agent: launcherAgent(name), Models: list, Locked: locked[name]}, nil
	})
}

// downDevicesL1 is the root fake hub's devices.list for its machines while those in down are not connected
// (fakeHub.down, the test listing no devices of its own): an entry for each machine the hub has, named by its id, the
// down ones neither online nor reachable. The caller holds f.mu, as the root's tests held the fake hub's lock to set
// its down.
func downDevicesL1(f *serviceHost, down ...string) []assistantwire.Device {
	out := []assistantwire.Device{}
	for id := range f.sessions {
		up := !slices.Contains(down, id)
		out = append(out, assistantwire.Device{ID: id, Name: id, Online: up, Reachable: up})
	}
	return out
}

// setDevsL1 gives the host the device layer d (nil: none), as the root's tests set Service.devs.
func setDevsL1(s *Component, d DeviceLayer) {
	h := s.host.(*serviceHost)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.devs = d
}

// waitForL1 is the root's waitFor (testkit_task): poll ok until it holds, failing the test after 30 seconds.
func waitForL1(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(min(time.Since(start)+time.Millisecond, 10*time.Millisecond)) { // sleep-ok: poll interval of a deadline loop, doubling from 1 ms to 10 ms: most conditions hold within a few ms (#26136)
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// sealedKeyL1 is the root's sealedKey (testkit_models): key sealed with the component's secret.
func sealedKeyL1(t *testing.T, s *Component, key string) string {
	t.Helper()
	sealed, err := s.SealKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

// putMachineKeysL1 is the root's putMachineKeys (models_import_test): the providers' own keys for single computers.
func putMachineKeysL1(t *testing.T, s *Component, keys ...MachineKey) {
	t.Helper()
	if err := s.PutSetting(context.Background(), LaunchersMachineKeysKey, keys); err != nil {
		t.Fatal(err)
	}
}

// importWatchedL1 is the root's importWatched (models_import_test): what an import must not change, as text: the
// purposes' records, the tasks' and the profiles.
func importWatchedL1(t *testing.T, s *Component) string {
	t.Helper()
	ctx := context.Background()
	var b strings.Builder
	for _, id := range append(slices.Clone(ModelConfigIDs), "task.t1") {
		r, err := s.ModelRecord(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(r)
		b.WriteString(id + " " + string(raw) + "\n")
	}
	ps, _, err := s.ReadModelProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ps)
	b.Write(raw)
	return b.String()
}

// apiProviderL1 is the root's apiProvider (models_meeting_test): a keyed direct API connection speaking api.
func apiProviderL1(t *testing.T, s *Component, name, api string) StoredLauncher {
	t.Helper()
	key, err := s.SealKey("private-test-key")
	if err != nil {
		t.Fatal(err)
	}
	return StoredLauncher{ManagedLauncher: proto.ManagedLauncher{Name: name, Kind: "api", API: api,
		BaseURL: "https://" + name + ".example.invalid", Model: name + "-model"}, KeySealed: key}
}

// errorOfL1 is the root's errorOf (models_meeting_test): the error a refused request answered.
func errorOfL1(t *testing.T, body []byte) string {
	t.Helper()
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return out.Error
}

// withFreshGatewayCatalogL1 is the root's withFreshGatewayCatalog (testkit_models): launcher as a gateway that has
// already reported its models, so a configuration read shows it without starting discovery against its synthetic
// address.
func withFreshGatewayCatalogL1(t *testing.T, launcher StoredLauncher) StoredLauncher {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"synced_at": time.Now(), "models": []proto.ProviderModel{{ID: launcher.Model}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &launcher.GatewayCatalog); err != nil {
		t.Fatal(err)
	}
	return launcher
}

// pickerNamesL1 is the root's pickerNames (testkit_launcher): the launchers the computer server's picker offers for
// purpose, in order.
func pickerNamesL1(t *testing.T, s *Component, purpose string) []string {
	t.Helper()
	r := request(s, "GET", "/api/v1/machines/server/launchers?purpose="+purpose, "")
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
