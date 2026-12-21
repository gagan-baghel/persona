package extmgr

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/nodecallback"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type nodeCallbackClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *nodeCallbackClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *nodeCallbackClock) Set(t time.Time) {
	c.mu.Lock()
	c.now = t
	c.mu.Unlock()
}

func setupNodeCallbackFixture(t *testing.T, storagePerm *extension.StoragePermission, machines []string) (*Manager, *storageMemory, *nodeCallbackClock, int64) {
	t.Helper()
	ctx := t.Context()
	h, base := extensionTestHub(t)
	clock := &nodeCallbackClock{now: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)}
	h.extensionLeaseNow = clock.Now

	stateDoc, err := json.Marshal(storage.NewState())
	if err != nil {
		t.Fatal(err)
	}
	mem := &storageMemory{data: stateDoc}
	h.opts.Store = &struct {
		Store
		*storageMemory
	}{Store: base, storageMemory: mem}

	box, _ := extensionNodeMachine(t, h, "box", "linux", "amd64", false)
	other, _ := extensionNodeMachine(t, h, "other", "linux", "amd64", false)

	dir := helperPackage(t)
	raw, err := os.ReadFile(filepath.Join(dir, extension.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	permJSON := `"permissions": {"hub": ["kb.write"]`
	if storagePerm != nil {
		b, err := json.Marshal(storagePerm)
		if err != nil {
			t.Fatal(err)
		}
		permJSON += `, "storage": ` + string(b)
	}
	permJSON += `}, "engines":`
	manifest := strings.Replace(string(raw), `"engines":`, permJSON, 1)
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := h.extensions.reg
	pv, err := reg.Preview(ctx, "dir:"+dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Install(ctx, pv.ID, pv.Digest, "test"); err != nil {
		t.Fatal(err)
	}
	// The fixture manifest declares this secret name; the value is a placeholder, not a credential.
	secretName, secretValue := "api_key", "placeholder"
	if err := reg.SetSecret(ctx, "example-helper", secretName, secretValue, "test"); err != nil {
		t.Fatal(err)
	}
	cfgJSON, _ := json.Marshal(map[string]any{"computers": machines})
	if err := reg.SetConfig(ctx, "example-helper", cfgJSON, "test"); err != nil {
		t.Fatal(err)
	}
	for _, m := range []*Machine{box, other} {
		for _, id := range machines {
			if m.cfg.ID == id {
				if err := h.syncExtensionNodes(ctx, m); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	rev := extensionNodeRevision(reg.SnapshotExact("example-helper"))
	return h, mem, clock, rev
}

func nodeCallbackCode(err error) string {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

func TestNodeCallbackManagerDefaultOffAndOptInStorageRoundTrip(t *testing.T) {
	ctx := t.Context()
	h, mem, _, rev := setupNodeCallbackFixture(t, &extension.StoragePermission{Keys: []string{"state"}, Patterns: []string{"items/*"}}, []string{"box"})

	call := func(machine, method, run, params string) (any, error) {
		raw, err := json.Marshal(proto.PluginNodeHubCall{
			ID:       "example-helper",
			Revision: rev,
			Method:   method,
			Params:   proto.PluginNodeHubCallParams(params),
			Run:      run,
		})
		if err != nil {
			t.Fatal(err)
		}
		return h.NodeProgramHubCall(ctx, machine, raw)
	}

	// Default-off: storage methods return unknown_method and BindNodeStorageRun fails closed.
	if h.NodeCallbackStorageEnabled() || h.NodeCallbackMethods() != nil {
		t.Fatalf("manager must start default-off, got enabled=%v methods=%v", h.NodeCallbackStorageEnabled(), h.NodeCallbackMethods())
	}
	if _, err := call("box", "storage.get", "proc-run-1", `{"key":"state"}`); nodeCallbackCode(err) != extension.CodeUnknownMethod {
		t.Fatalf("default-off storage.get err = %v, want unknown_method", err)
	}
	if _, err := h.BindNodeStorageRun(ctx, "box", "example-helper", "proc-run-1"); !errors.Is(err, nodecallback.ErrStorageDisabled) {
		t.Fatalf("BindNodeStorageRun while disabled err = %v, want ErrStorageDisabled", err)
	}

	// Opt in and bind machine "box" storage run.
	h.SetNodeCallbackStorageEnabled(true)
	if len(h.NodeCallbackMethods()) != 3 {
		t.Fatalf("NodeCallbackMethods() = %v, want 3 v1 storage methods", h.NodeCallbackMethods())
	}
	boundRun, err := h.BindNodeStorageRun(ctx, "box", "example-helper", "proc-run-1")
	if err != nil {
		t.Fatalf("BindNodeStorageRun: %v", err)
	}
	if !strings.HasPrefix(boundRun, "node:") || mem.run != boundRun {
		t.Fatalf("boundRun = %q, backend run = %q", boundRun, mem.run)
	}

	// storage.transaction writes state and items/1.
	reqID := storage.NewRequestID(time.Now())
	val1 := base64.StdEncoding.EncodeToString([]byte("hello-node"))
	txParams, _ := json.Marshal(map[string]any{
		"request_id": reqID,
		"operations": []map[string]any{
			{"kind": "put", "key": "state", "data": val1},
			{"kind": "put", "key": "items/1", "data": val1},
		},
	})
	if _, err := call("box", "storage.transaction", "proc-run-1", string(txParams)); err != nil {
		t.Fatalf("storage.transaction: %v", err)
	}

	// storage.get reads back the exact entry written by the transaction.
	got, err := call("box", "storage.get", "proc-run-1", `{"key":"state"}`)
	if err != nil {
		t.Fatalf("storage.get: %v", err)
	}
	entry, ok := got.(storage.Entry)
	if !ok || entry.Data != val1 || entry.Revision == "" {
		t.Fatalf("storage.get = %#v, want Entry with data %q", got, val1)
	}

	// storage.list returns the granted keys.
	listed, err := call("box", "storage.list", "proc-run-1", `{"prefix":"items/"}`)
	if err != nil {
		t.Fatalf("storage.list: %v", err)
	}
	listMap, _ := listed.(map[string]any)
	items, _ := listMap["items"].([]storage.Item)
	if len(items) != 1 || items[0].Key != "items/1" {
		t.Fatalf("storage.list = %#v, want [items/1]", listed)
	}

	// Ungranted key is refused by storage scope policy with permission_denied.
	if _, err := call("box", "storage.get", "proc-run-1", `{"key":"forbidden"}`); nodeCallbackCode(err) != extension.CodePermissionDenied {
		t.Fatalf("storage.get ungranted key err = %v, want permission_denied", err)
	}
}

func TestNodeCallbackManagerStorageRunIsMachineBound(t *testing.T) {
	ctx := t.Context()
	h, _, _, rev := setupNodeCallbackFixture(t, &extension.StoragePermission{Keys: []string{"state"}}, []string{"box", "other"})
	h.SetNodeCallbackStorageEnabled(true)

	boxRun, err := h.BindNodeStorageRun(ctx, "box", "example-helper", "same-proc-run")
	if err != nil {
		t.Fatalf("BindNodeStorageRun(box): %v", err)
	}
	call := func(machine, run string) error {
		raw, _ := json.Marshal(proto.PluginNodeHubCall{
			ID: "example-helper", Revision: rev, Method: "storage.list", Params: proto.PluginNodeHubCallParams(`{}`), Run: run,
		})
		_, err := h.NodeProgramHubCall(ctx, machine, raw)
		return err
	}

	if err := call("box", "same-proc-run"); err != nil {
		t.Fatalf("box with bound run failed: %v", err)
	}
	// Another machine with the exact same extension, revision, and process run gets a different bound run and is retired.
	if err := call("other", "same-proc-run"); nodeCallbackCode(err) != "storage_retired" {
		t.Fatalf("other machine with same process run err = %v, want storage_retired", err)
	}

	// Rebinding "box" with a restarted process run retires the old process run.
	boxRun2, err := h.BindNodeStorageRun(ctx, "box", "example-helper", "restarted-proc-run")
	if err != nil {
		t.Fatalf("BindNodeStorageRun(box restarted): %v", err)
	}
	if boxRun2 == boxRun {
		t.Fatalf("restarted process run reused previous bound run %q", boxRun)
	}
	if err := call("box", "same-proc-run"); nodeCallbackCode(err) != "storage_retired" {
		t.Fatalf("stale process run err = %v, want storage_retired", err)
	}
	if err := call("box", "restarted-proc-run"); err != nil {
		t.Fatalf("new process run failed: %v", err)
	}
}

func TestNodeCallbackManagerScopeBeforeParamsAndLifecycleGuards(t *testing.T) {
	ctx := t.Context()

	t.Run("missing scope denied before parameter validation", func(t *testing.T) {
		h, _, _, rev := setupNodeCallbackFixture(t, nil, []string{"box"})
		h.SetNodeCallbackStorageEnabled(true)

		call := func(method, run string, revision int64, params string) error {
			raw, _ := json.Marshal(proto.PluginNodeHubCall{
				ID: "example-helper", Revision: revision, Method: method, Params: proto.PluginNodeHubCallParams(params), Run: run,
			})
			_, err := h.NodeProgramHubCall(ctx, "box", raw)
			return err
		}

		// Without storage grant, invalid storage params fail with permission_denied BEFORE param validation.
		if err := call("storage.get", "proc-run-1", rev, `{"unexpected":true}`); nodeCallbackCode(err) != extension.CodePermissionDenied {
			t.Fatalf("storage.get without grant and invalid params: err = %v, want permission_denied", err)
		}
		// Without kb.read grant, invalid kb.get params fail with permission_denied BEFORE assistant dispatch.
		if err := call("kb.get", "", rev, `{"unexpected":true}`); nodeCallbackCode(err) != extension.CodePermissionDenied {
			t.Fatalf("kb.get without kb.read and invalid params: err = %v, want permission_denied", err)
		}
		// Forbidden methods are always unknown_method even with opt-in enabled.
		for _, method := range []string{"secrets.get", "nodes.call", "machines.status", "assistant.messages", "extension.call", "storage.request"} {
			if err := call(method, "proc-run-1", rev, `{}`); nodeCallbackCode(err) != extension.CodeUnknownMethod {
				t.Fatalf("%s err = %v, want unknown_method", method, err)
			}
		}
	})

	t.Run("granted scope enforces params, stale revision, guard, and lease expiry", func(t *testing.T) {
		h, _, clock, rev := setupNodeCallbackFixture(t, &extension.StoragePermission{Keys: []string{"state"}}, []string{"box"})
		h.SetNodeCallbackStorageEnabled(true)
		if _, err := h.BindNodeStorageRun(ctx, "box", "example-helper", "proc-run-1"); err != nil {
			t.Fatalf("BindNodeStorageRun: %v", err)
		}
		call := func(method, run string, revision int64, params string) error {
			raw, _ := json.Marshal(proto.PluginNodeHubCall{
				ID: "example-helper", Revision: revision, Method: method, Params: proto.PluginNodeHubCallParams(params), Run: run,
			})
			_, err := h.NodeProgramHubCall(ctx, "box", raw)
			return err
		}

		// With storage granted, invalid params reach wire.ValidateParams and return invalid_params.
		if err := call("storage.get", "proc-run-1", rev, `{"unexpected":true}`); nodeCallbackCode(err) != "invalid_params" {
			t.Fatalf("storage.get with grant and invalid params: err = %v, want invalid_params", err)
		}
		// Stale revision is denied.
		if err := call("storage.list", "proc-run-1", rev+1, `{}`); nodeCallbackCode(err) != extension.CodePermissionDenied {
			t.Fatalf("stale revision err = %v, want permission_denied", err)
		}

		// Attach P3-P1 hostmodule.Guard and verify generation/revocation fence.
		guard := hostmodule.NewGuard(nil)
		guard.SetEnabled(true)
		gen, err := guard.Enable("example-helper", "storage")
		if err != nil {
			t.Fatalf("guard.Enable: %v", err)
		}
		h.SetNodeCallbackGuard(guard)
		h.SetNodeCallbackGeneration("example-helper", gen)
		if err := call("storage.list", "proc-run-1", rev, `{}`); err != nil {
			t.Fatalf("storage.list with active guard failed: %v", err)
		}
		guard.Revoke("example-helper", "storage")
		if err := call("storage.list", "proc-run-1", rev, `{}`); nodeCallbackCode(err) != extension.CodePermissionDenied {
			t.Fatalf("storage.list after guard revoke err = %v, want permission_denied", err)
		}

		// Detach guard and expire the host lease: denied immediately.
		h.SetNodeCallbackGuard(nil)
		clock.Set(time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC))
		if err := call("storage.list", "proc-run-1", rev, `{}`); nodeCallbackCode(err) != extension.CodePermissionDenied {
			t.Fatalf("storage.list after lease expiry err = %v, want permission_denied", err)
		}
	})
}
