//go:build !assistant_shard || assistant_models

package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Only managed-provider reads fail; writes and unrelated settings remain available.
// A selected read fails once, so an unchecked reread can appear healthy again.
type providerReadFaults struct {
	mem           *memStore
	faultMu       sync.Mutex
	reads, failAt int
}

// store is mem with st's read faults.
func (st *providerReadFaults) store() *memOver {
	return &memOver{memStore: st.mem, setting: func(ctx context.Context, key string, out any) (bool, error) {
		if key == models.LaunchersManagedKey {
			st.faultMu.Lock()
			st.reads++
			fail := st.failAt == st.reads || st.failAt < 0
			st.faultMu.Unlock()
			if fail {
				return false, errors.New("synthetic managed-provider read failure")
			}
		}
		return st.mem.Setting(ctx, key, out)
	}}
}

func (st *providerReadFaults) recover() {
	st.faultMu.Lock()
	defer st.faultMu.Unlock()
	st.failAt = 0
}

func providerSettings(st *memStore) (map[string][]byte, int) {
	result := maps.Clone(st.RawPrefix(""))
	for key, value := range result {
		result[key] = bytes.Clone(value)
	}
	return result, st.Puts()
}

func providerPushes(f *fakeHub) []DeviceCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []DeviceCall
	for _, call := range f.calls {
		if call.Method == assistantwire.DeviceLaunchersManaged {
			result = append(result, call)
		}
	}
	return result
}

// Both API and runnable providers are seeded through the real handlers. Every secret is synthetic.
// Only the launcher has custom headers: direct API providers reject that unsupported setting.
func providerReadFixture(t *testing.T) (*Service, *fakeHub, *providerReadFaults) {
	t.Helper()
	f := newFakeHub().withMachine()
	f.ownModels = true
	st := &downStore{memStore: &memStore{}}
	// Keep alias discovery on the real service-to-device call path, without contacting a node.
	hub := &hubOver{Hub: f, deviceCall: func(ctx context.Context, call DeviceCall) (json.RawMessage, error) {
		if call.Method == assistantwire.DeviceLaunchersZshrc {
			return json.Marshal(map[string]any{"aliases": importAliases})
		}
		return f.DeviceCall(ctx, call)
	}}
	s := withSettings(t, f, New(Options{Hub: hub, Store: func() Store { return st }, Logf: testLogf(t)}))
	for _, body := range []string{
		`{"name":"old_api","kind":"api","api":"responses","base_url":"https://api.example.com/v1","model":"original","api_key":"synthetic-api-key"}`,
		`{"name":"old_launcher","base_url":"https://gw.example.com","model":"original","api_key":"sk-test-import-a","headers":"X-Test: synthetic-launcher-header","env":"X_TEST_TOKEN=synthetic-env","args":["--verbose"],"effort":"high"}`,
	} {
		if r := request(s, "POST", "/api/v1/launchers", body); r.Code != http.StatusOK {
			t.Fatalf("seed: %d %s", r.Code, r.Body)
		}
	}
	// Keep API fallback purposes on the surviving gateway, so deletion tests exercise an unused provider.
	for _, id := range []string{"kb", "inbox.triage"} {
		if err := st.memStore.PutSetting(context.Background(), models.ModelRecordKey(id), models.ModelRecord{Revision: 1, Binding: ModelBinding{Provider: "launcher.old_launcher"}}); err != nil {
			t.Fatal(err)
		}
	}
	// Settle display caches before counting mutation effects.
	s.models().LauncherViews(context.Background())
	fault := &providerReadFaults{mem: st.memStore}
	over := fault.store()
	s.setStore(func() Store { return over })
	return s, f, fault
}

func TestProviderReadFailureReconnectKeepsNodeConfiguration(t *testing.T) {
	s, f, st := providerReadFixture(t)
	ctx := context.Background()
	before, writes := providerSettings(st.mem)
	pushes := providerPushes(f)
	st.failAt = -1
	if calls := s.models().ManagedNodeCalls(ctx, "server"); len(calls) != 0 {
		t.Fatal("failed read produced a reconnect replacement")
	}
	if nodes, err := s.models().ManagedForNodes(ctx); err == nil || nodes != nil {
		t.Fatal("node preparation hid its read failure")
	}
	after, afterWrites := providerSettings(st.mem)
	if writes != afterWrites || !reflect.DeepEqual(before, after) || !reflect.DeepEqual(pushes, providerPushes(f)) {
		t.Fatal("failed reconnect read mutated settings or the node")
	}
	st.recover()
	calls := s.models().ManagedNodeCalls(ctx, "server")
	if len(calls) != 1 {
		t.Fatalf("recovery produced %d calls", len(calls))
	}
	_, err := f.DeviceCall(ctx, DeviceCall{Device: calls[0].MachineID, Method: calls[0].Method, Params: calls[0].Params})
	if fb := calls[0].Fallback; models.IsUnknownMethod(err) && fb != nil { // a node from before the catalog, as internal/devices does
		_, err = f.DeviceCall(ctx, DeviceCall{Device: fb.MachineID, Method: fb.Method, Params: fb.Params})
	}
	if err != nil {
		t.Fatal(err)
	}
	got := providerPushes(f)
	if len(got) != len(pushes)+1 || !bytes.Equal(got[len(got)-1].Params, pushes[len(pushes)-1].Params) {
		t.Error("recovered reconnect changed the complete node payload")
	}
	s.trustSrc = &trustStore{memStore: st.mem, pending: []string{"pending_example"}}
	reads := st.reads
	if calls := s.models().ManagedNodeCalls(ctx, "pending_example"); len(calls) != 0 || st.reads != reads {
		t.Error("pending computer received or read credentials")
	}
}
