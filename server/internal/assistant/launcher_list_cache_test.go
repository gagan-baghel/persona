//go:build !assistant_shard || assistant_launcher

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/launcherlist"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type launcherListTestRead struct {
	list models.LauncherListing
	err  error
}

func readLauncherListForTest(ctx context.Context, s *Service) launcherListTestRead {
	var read launcherListTestRead
	read.err = s.models().CachedLauncherList(ctx, "server", launcherlist.ReadIn(""), &read.list)
	return read
}

func (r launcherListTestRead) want(t *testing.T, name string) {
	t.Helper()
	if r.err != nil || len(r.list.Launchers) != 1 || r.list.Launchers[0].Name != name {
		t.Fatalf("read = %v, %v; want %q", r.list.Launchers, r.err, name)
	}
}

func TestLauncherListCacheServesStaleWhileRefreshing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeHub().withMachine()
		f.launcherList = []proto.Launcher{{Name: "before"}}
		h := &hubOver{Hub: f, deviceCall: func(ctx context.Context, call DeviceCall) (json.RawMessage, error) {
			if call.Method == DeviceLaunchersList && (ctx.Value(requestDeviceMemoKey{}) != nil || ctx.Value(models.SettingsMemoKey{}) != nil) {
				t.Error("shared launcher list flight inherited a request memo")
			}
			return f.DeviceCall(ctx, call)
		}}
		s := New(Options{Hub: h, Logf: testLogf(t)})
		advance := launcherListTestClock(s)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		ctx = withRequestDeviceMemo(ctx)
		readLauncherListForTest(ctx, s).want(t, "before")

		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		defer release()
		f.launcherList = []proto.Launcher{{Name: "after"}}
		f.launcherGate = gate
		advance(launcherlist.CacheTTL - time.Second)
		readLauncherListForTest(ctx, s).want(t, "before")
		if got := countLauncherListRPCs(f, "server"); got != 1 {
			t.Fatalf("RPCs before TTL = %d, want 1", got)
		}

		advance(time.Second)
		const callers = 10
		reads := make(chan launcherListTestRead, callers)
		for range callers {
			go func() { reads <- readLauncherListForTest(ctx, s) }()
		}
		synctest.Wait()
		if got := len(reads); got != callers {
			t.Fatalf("%d/%d stale reads finished while the node was blocked", got, callers)
		}
		for range callers {
			(<-reads).want(t, "before")
		}
		if got := countLauncherListRPCs(f, "server"); got != 2 {
			t.Fatalf("RPCs with concurrent stale reads = %d, want 2", got)
		}

		// Request cancellation must leave the refresh running (#22229).
		cancel()
		synctest.Wait()
		release()
		synctest.Wait()
		readLauncherListForTest(context.Background(), s).want(t, "after")
		if got := countLauncherListRPCs(f, "server"); got != 2 {
			t.Fatalf("RPCs after refresh = %d, want 2", got)
		}
	})
}

func TestLauncherBackgroundRefreshReadsFreshDevices(t *testing.T) {
	t.Run("request-memo", func(t *testing.T) { testLauncherBackgroundRefreshReadsFreshDevices(t, false) })
	t.Run("cached-devices", func(t *testing.T) { testLauncherBackgroundRefreshReadsFreshDevices(t, true) })
}

func testLauncherBackgroundRefreshReadsFreshDevices(t *testing.T, cached bool) {
	synctest.Test(t, func(t *testing.T) {
		f := newFakeHub().withMachine()
		f.devices = []Device{{ID: "server"}}
		f.zshrc = map[string][]proto.Launcher{"server": {{Name: "fresh-launcher"}}}
		st := &memStore{}
		s := New(Options{Hub: f, Store: func() Store { return st }, Logf: testLogf(t)})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		if cached {
			ctx = withCachedDevices(ctx)
		}
		ctx = withRequestDeviceMemo(ctx)
		if d, ok := s.device(ctx, "server"); !ok || d.Online {
			t.Fatalf("request device = %+v, found = %v, want offline server", d, ok)
		}
		f.mu.Lock()
		f.devices[0].Online = true
		f.mu.Unlock()

		s.models().RefreshZshrcLaunchers(ctx, "server")
		cancel()
		synctest.Wait()

		var snapshot map[string][]proto.Launcher
		found, err := st.Setting(t.Context(), models.LaunchersZshrcKey, &snapshot)
		if err != nil || !found || !slices.ContainsFunc(snapshot["server"], func(l proto.Launcher) bool { return l.Name == "fresh-launcher" }) {
			t.Fatalf("saved background snapshot = %+v, found = %v, err = %v; want the newly online server's launchers", snapshot, found, err)
		}
	})
}

type stubConnectedAtDevices struct {
	Devices // newFleetDevs(), never nil: NodeConnected's todo token sync calls CallNode in the background
	mu      sync.Mutex
	conn    map[string]time.Time
}

func (d *stubConnectedAtDevices) ConnectedAt(id string) time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.conn[id]
}

// CallNode: no node answers; a background token sync (NodeConnected) still asks, and nil Devices panicked (#22915).
func (d *stubConnectedAtDevices) CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("stub devices: no node answers")
}
func (d *stubConnectedAtDevices) Canonical(id string) string { return id }
func (d *stubConnectedAtDevices) Has(string) bool            { return false }
func (d *stubConnectedAtDevices) List() []devices.Summary    { return nil }
func (d *stubConnectedAtDevices) Summary(string) (devices.Summary, bool) {
	return devices.Summary{}, false
}
func (d *stubConnectedAtDevices) MachineResources(string) (*proto.Machine, *proto.MetricSample, *bool) {
	return nil, nil, nil
}

func TestLauncherListCacheInvalidatesOnChangeAndReconnect(t *testing.T) {
	t.Run("launchers.changed invalidates only affected machine", func(t *testing.T) {
		f := newFakeHub().withMachine()
		f.devices = []Device{
			{ID: "m1", Name: "M1", Online: true, Reachable: true},
			{ID: "m2", Name: "M2", Online: true, Reachable: true},
		}
		f.zshrc = map[string][]proto.Launcher{
			"m1": {{Name: "m1-v1", Source: "zshrc"}},
			"m2": {{Name: "m2-v1", Source: "zshrc"}},
		}
		f.sessions["m1"], f.sessions["m2"] = nil, nil
		s := newTestService(t, f)
		ctx := context.Background()

		if _, err := s.models().MachineLaunchers(ctx, "m1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.models().MachineLaunchers(ctx, "m2"); err != nil {
			t.Fatal(err)
		}

		f.mu.Lock()
		f.zshrc["m1"] = []proto.Launcher{{Name: "m1-v2", Source: "zshrc"}}
		f.zshrc["m2"] = []proto.Launcher{{Name: "m2-v2", Source: "zshrc"}}
		f.mu.Unlock()

		// launchers.changed on m1 invalidates m1 without touching m2's cache.
		s.NodeEvent("m1", "launchers.changed", json.RawMessage(`{}`))

		gotM1, err := s.models().MachineLaunchers(ctx, "m1")
		if err != nil || !slices.ContainsFunc(gotM1, func(l proto.Launcher) bool { return l.Name == "m1-v2" }) {
			t.Fatalf("m1 after launchers.changed = %v, %v; want m1-v2", gotM1, err)
		}
		gotM2, err := s.models().MachineLaunchers(ctx, "m2")
		if err != nil || !slices.ContainsFunc(gotM2, func(l proto.Launcher) bool { return l.Name == "m2-v1" }) {
			t.Fatalf("m2 was unexpectedly invalidated = %v, %v; want cached m2-v1", gotM2, err)
		}
		if got := countLauncherListRPCs(f, "m2"); got != 1 {
			t.Fatalf("m2 RPCs = %d, want 1", got)
		}
	})

	t.Run("in-flight pre-invalidation fetch does not poison cache", func(t *testing.T) {
		f := newFakeHub().withMachine()
		gate := make(chan struct{})
		f.launcherGate = gate
		f.zshrc = map[string][]proto.Launcher{
			"server": {{Name: "stale", Source: "zshrc"}},
		}
		s := newTestService(t, f)

		entered := make(chan struct{})
		s.models().ModelsConfigState().LauncherLists.OnFlightEnter(func(launcherlist.Key) { close(entered) })

		firstDone := make(chan error, 1)
		go func() {
			_, err := s.models().MachineLaunchers(context.Background(), "server")
			firstDone <- err
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			close(gate)
			t.Fatal("first fetch did not enter singleflight")
		}

		// Wait until the RPC actually reaches fakeHub before mutating & invalidating.
		waitFor(t, "in-flight launchers.list RPC", func() bool {
			return countLauncherListRPCs(f, "server") >= 1
		})

		s.models().ModelsConfigState().LauncherLists.OnFlightEnter(nil)
		// Node state changes and reconnect/invalidation arrives while the first RPC is in flight.
		s.NodeConnected(context.Background(), "server")
		f.mu.Lock()
		f.zshrc["server"] = []proto.Launcher{{Name: "fresh", Source: "zshrc"}}
		f.launcherGate = nil
		f.mu.Unlock()
		close(gate)

		if err := <-firstDone; err != nil {
			t.Fatalf("first fetch err = %v", err)
		}
		// Next read must fetch fresh data rather than reading the stale in-flight result.
		got, err := s.models().MachineLaunchers(context.Background(), "server")
		if err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "fresh" }) {
			t.Fatalf("post-invalidation read = %v, %v; want fresh", got, err)
		}
	})

	t.Run("node detach, reconnect, managedNodeCalls and ConnectedAt change invalidate machine", func(t *testing.T) {
		f := newFakeHub().withMachine()
		f.devices = []Device{
			{ID: "m1", Name: "M1", Online: true, Reachable: true},
			{ID: "m2", Name: "M2", Online: true, Reachable: true},
		}
		f.zshrc = map[string][]proto.Launcher{
			"m1": {{Name: "v1", Source: "zshrc"}},
			"m2": {{Name: "m2-v1", Source: "zshrc"}},
		}
		f.sessions["m1"], f.sessions["m2"] = nil, nil
		s := newTestService(t, f)
		conn1 := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
		devs := &stubConnectedAtDevices{Devices: newFleetDevs(), conn: map[string]time.Time{"m1": conn1, "m2": conn1}}
		s.devs = devs
		ctx := context.Background()

		if _, err := s.models().MachineLaunchers(ctx, "m1"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.models().MachineLaunchers(ctx, "m2"); err != nil {
			t.Fatal(err)
		}

		// 1. NodeDetached invalidates m1 only.
		f.mu.Lock()
		f.zshrc["m1"] = []proto.Launcher{{Name: "v2", Source: "zshrc"}}
		f.mu.Unlock()
		s.NodeDetached("m1")
		if got, err := s.models().MachineLaunchers(ctx, "m1"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v2" }) {
			t.Fatalf("after NodeDetached: %v, %v", got, err)
		}

		// 2. NodeConnected invalidates m1 only.
		f.mu.Lock()
		f.zshrc["m1"] = []proto.Launcher{{Name: "v3", Source: "zshrc"}}
		f.mu.Unlock()
		s.NodeConnected(ctx, "m1")
		if got, err := s.models().MachineLaunchers(ctx, "m1"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v3" }) {
			t.Fatalf("after NodeConnected: %v, %v", got, err)
		}

		// 3. managedNodeCalls (new connection setup) invalidates m1 only.
		f.mu.Lock()
		f.zshrc["m1"] = []proto.Launcher{{Name: "v4", Source: "zshrc"}}
		f.mu.Unlock()
		_ = s.models().ManagedNodeCalls(ctx, "m1")
		if got, err := s.models().MachineLaunchers(ctx, "m1"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v4" }) {
			t.Fatalf("after managedNodeCalls: %v, %v", got, err)
		}

		// 4. ConnectedAt change automatically invalidates m1 even without an explicit callback.
		f.mu.Lock()
		f.zshrc["m1"] = []proto.Launcher{{Name: "v5", Source: "zshrc"}}
		f.mu.Unlock()
		devs.mu.Lock()
		devs.conn["m1"] = conn1.Add(10 * time.Second)
		devs.mu.Unlock()
		if got, err := s.models().MachineLaunchers(ctx, "m1"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v5" }) {
			t.Fatalf("after ConnectedAt change: %v, %v", got, err)
		}

		// m2 remained cached throughout.
		if got := countLauncherListRPCs(f, "m2"); got != 1 {
			t.Fatalf("m2 RPCs = %d, want 1", got)
		}
	})

	t.Run("launcher config mutations and ProfileChanged invalidate cache", func(t *testing.T) {
		s, f, _ := modelService(t)
		// Seed a primary provider first so the launcher added below is not auto-bound to model purposes and can be deleted.
		if code, body := launcherCall(t, s, "POST", "/api/v1/launchers", `{"name":"primary","base_url":"https://primary.example","model":"m0","api_key":"k0"}`); code != http.StatusOK {
			t.Fatalf("seed POST /launchers: %d %s", code, body)
		}
		f.mu.Lock()
		f.zshrc = map[string][]proto.Launcher{"server": {{Name: "claude"}, {Name: "v1", Source: "zshrc"}}}
		f.mu.Unlock()
		ctx := context.Background()

		if _, err := s.models().MachineLaunchers(ctx, "server"); err != nil {
			t.Fatal(err)
		}

		// POST /api/v1/launchers invalidates cache.
		f.mu.Lock()
		f.zshrc["server"] = []proto.Launcher{{Name: "claude"}, {Name: "v2", Source: "zshrc"}}
		f.mu.Unlock()
		if code, body := launcherCall(t, s, "POST", "/api/v1/launchers", `{"name":"gw","base_url":"https://gw.example","model":"m1","api_key":"k"}`); code != http.StatusOK {
			t.Fatalf("POST /launchers: %d %s", code, body)
		}
		if got, err := s.models().MachineLaunchers(ctx, "server"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v2" }) {
			t.Fatalf("after POST /launchers: %v, %v", got, err)
		}

		// PUT /api/v1/launchers/{name} invalidates cache.
		f.mu.Lock()
		f.zshrc["server"] = []proto.Launcher{{Name: "claude"}, {Name: "v3", Source: "zshrc"}}
		f.mu.Unlock()
		if code, body := launcherCall(t, s, "PUT", "/api/v1/launchers/gw", `{"base_url":"https://gw.example","model":"m2"}`); code != http.StatusOK {
			t.Fatalf("PUT /launchers: %d %s", code, body)
		}
		if got, err := s.models().MachineLaunchers(ctx, "server"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v3" }) {
			t.Fatalf("after PUT /launchers: %v, %v", got, err)
		}

		// DELETE /api/v1/launchers/{name} (managed) invalidates cache.
		f.mu.Lock()
		f.zshrc["server"] = []proto.Launcher{{Name: "claude"}, {Name: "v4", Source: "zshrc"}}
		f.mu.Unlock()
		if code, body := launcherCall(t, s, "DELETE", "/api/v1/launchers/gw", ""); code != http.StatusOK {
			t.Fatalf("DELETE /launchers: %d %s", code, body)
		}
		if got, err := s.models().MachineLaunchers(ctx, "server"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v4" }) {
			t.Fatalf("after DELETE /launchers: %v, %v", got, err)
		}

		// DELETE (hide) + POST /restore for an unmanaged launcher invalidate cache.
		f.mu.Lock()
		f.zshrc["server"] = []proto.Launcher{{Name: "claude"}, {Name: "v5", Source: "zshrc"}}
		f.mu.Unlock()
		if code, body := launcherCall(t, s, "DELETE", "/api/v1/launchers/claude", ""); code != http.StatusOK {
			t.Fatalf("hide /launchers/claude: %d %s", code, body)
		}
		if got, err := s.models().MachineLaunchers(ctx, "server"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v5" }) {
			t.Fatalf("after hide /launchers/claude: %v, %v", got, err)
		}

		f.mu.Lock()
		f.zshrc["server"] = []proto.Launcher{{Name: "claude"}, {Name: "v6", Source: "zshrc"}}
		f.mu.Unlock()
		if code, body := launcherCall(t, s, "POST", "/api/v1/launchers/claude/restore", ""); code != http.StatusOK {
			t.Fatalf("restore /launchers/claude: %d %s", code, body)
		}
		if got, err := s.models().MachineLaunchers(ctx, "server"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v6" }) {
			t.Fatalf("after restore /launchers/claude: %v, %v", got, err)
		}

		// ProfileChanged (hub.json / profile reload) invalidates cache.
		f.mu.Lock()
		f.zshrc["server"] = []proto.Launcher{{Name: "claude"}, {Name: "v7", Source: "zshrc"}}
		f.mu.Unlock()
		s.ProfileChanged(ctx)
		if got, err := s.models().MachineLaunchers(ctx, "server"); err != nil || !slices.ContainsFunc(got, func(l proto.Launcher) bool { return l.Name == "v7" }) {
			t.Fatalf("after ProfileChanged: %v, %v", got, err)
		}
	})
}
