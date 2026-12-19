package nodecallback_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/nodecallback"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// TestDomainRules verifies this package obeys the server's domain layer rules.
func TestDomainRules(t *testing.T) { domainrules.Check(t) }

func rpcCode(err error) string {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re.Code
	}
	return ""
}

func rpcError(err error) *rpc.Error {
	var re *rpc.Error
	if errors.As(err, &re) {
		return re
	}
	return nil
}

func validBinding(now time.Time) nodecallback.Binding {
	installedAt := now.Add(-time.Hour).UTC().Truncate(time.Microsecond)
	return nodecallback.NewBinding("box-1", "example-helper", "slot-example", installedAt, now.UnixNano(), true).
		WithEnabled(true).
		WithRunsOnMachine(true).
		WithProcessRun("host-proc-run-1").
		WithLease(now.Add(15*time.Minute)).
		WithStorageGrant(true, true).
		WithHubScopeChecker(func(string) bool { return true })
}

func TestNodeAndHubShareMethodPolicy(t *testing.T) {
	wantKB := map[string]string{
		assistantwire.MethodKBList:               extension.ScopeKBRead,
		assistantwire.MethodKBGet:                extension.ScopeKBRead,
		assistantwire.MethodKBDay:                extension.ScopeKBRead,
		assistantwire.MethodKBSearch:             extension.ScopeKBRead,
		assistantwire.MethodKBRecent:             extension.ScopeKBRead,
		assistantwire.MethodKBOwner:              extension.ScopeKBRead,
		assistantwire.MethodKBUpdate:             extension.ScopeKBWrite,
		assistantwire.MethodKBPutRecording:       extension.ScopeKBWrite,
		assistantwire.MethodKBPutDoc:             extension.ScopeKBWrite,
		assistantwire.MethodKBPutSpeakerTurns:    extension.ScopeKBPutSpeakerTurns,
		assistantwire.MethodKBReadRecordingAudio: extension.ScopeKBReadRecordingAudio,
		assistantwire.MethodKBAckRecordingAudio:  extension.ScopeKBAckRecordingAudio,
		assistantwire.MethodKBRegenerateRecap:    extension.ScopeKBRegenerateRecap,
	}
	wantStorage := []string{"storage.get", "storage.list", "storage.transaction"}

	legacyMethods := nodecallback.LegacyKBMethods()
	if len(legacyMethods) != len(wantKB) {
		t.Fatalf("LegacyKBMethods() = %v (len %d), want %d methods", legacyMethods, len(legacyMethods), len(wantKB))
	}
	for method, wantScope := range wantKB {
		p, ok := nodecallback.Lookup(method)
		if !ok || !p.NodeSafe() || !p.LegacyKB() || p.RequiresOptIn() || p.Scope() != wantScope || p.Category() != nodecallback.CategoryKB {
			t.Fatalf("Lookup(%q) = (%+v, %v), want legacy KB NodeSafe with scope %q", method, p, ok, wantScope)
		}
		if !proto.PluginNodeHubMethod(method) || !proto.PluginNodeSafeMethod(method) || proto.PluginNodeStorageMethod(method) {
			t.Fatalf("proto predicates disagree with policy for legacy KB method %q", method)
		}
		if !proto.PluginNodeRelayAllowed(method, nil) {
			t.Fatalf("proto.PluginNodeRelayAllowed(%q, nil) = false, want true", method)
		}
		if _, allowedOff := nodecallback.AllowedOnNode(method, false); !allowedOff {
			t.Fatalf("AllowedOnNode(%q, false) = false, want true", method)
		}
		if _, allowedOn := nodecallback.AllowedOnNode(method, true); !allowedOn {
			t.Fatalf("AllowedOnNode(%q, true) = false, want true", method)
		}
	}

	optInStorage := nodecallback.OptInStorageMethods()
	if !slices.Equal(optInStorage, wantStorage) {
		t.Fatalf("OptInStorageMethods() = %v, want %v", optInStorage, wantStorage)
	}
	for _, method := range wantStorage {
		p, ok := nodecallback.Lookup(method)
		if !ok || !p.NodeSafe() || p.LegacyKB() || !p.RequiresOptIn() || p.Scope() != nodecallback.ScopeStorage || p.Category() != nodecallback.CategoryStorage {
			t.Fatalf("Lookup(%q) = (%+v, %v), want opt-in v1 storage NodeSafe policy", method, p, ok)
		}
		if proto.PluginNodeHubMethod(method) || !proto.PluginNodeStorageMethod(method) || !proto.PluginNodeSafeMethod(method) {
			t.Fatalf("proto predicates disagree with policy for v1 storage method %q", method)
		}
		// Default-off on both hub router and node relay.
		if _, allowedOff := nodecallback.AllowedOnNode(method, false); allowedOff {
			t.Fatalf("AllowedOnNode(%q, false) = true, want false (default off)", method)
		}
		if proto.PluginNodeRelayAllowed(method, nil) {
			t.Fatalf("proto.PluginNodeRelayAllowed(%q, nil) = true, want false (default off)", method)
		}
		// Opt-in enables both hub router and node relay.
		if _, allowedOn := nodecallback.AllowedOnNode(method, true); !allowedOn {
			t.Fatalf("AllowedOnNode(%q, true) = false, want true", method)
		}
		if !proto.PluginNodeRelayAllowed(method, optInStorage) {
			t.Fatalf("proto.PluginNodeRelayAllowed(%q, optInStorage) = false, want true", method)
		}
	}

	// Default-off router emits no extra CallbackMethods and refuses v1 storage until opted in.
	var zeroRouter nodecallback.Router
	if zeroRouter.StorageEnabled() || zeroRouter.CallbackMethods() != nil {
		t.Fatalf("zero Router must start disabled with nil CallbackMethods, got enabled=%v methods=%v", zeroRouter.StorageEnabled(), zeroRouter.CallbackMethods())
	}
	zeroRouter.SetStorageEnabled(true)
	if !slices.Equal(zeroRouter.CallbackMethods(), wantStorage) {
		t.Fatalf("CallbackMethods() when enabled = %v, want %v", zeroRouter.CallbackMethods(), wantStorage)
	}

	// Closed set: hub-only methods never inherit NodeSafe, even if listed in allowed.
	hubOnly := nodecallback.HubOnlyMethods()
	if len(hubOnly) == 0 {
		t.Fatal("HubOnlyMethods() is empty")
	}
	for _, method := range hubOnly {
		if _, ok := nodecallback.LookupNodeSafe(method); ok {
			t.Fatalf("hub-only method %q unexpectedly marked NodeSafe", method)
		}
		if _, ok := nodecallback.AllowedOnNode(method, true); ok {
			t.Fatalf("hub-only method %q allowed on node", method)
		}
		if proto.PluginNodeSafeMethod(method) || proto.PluginNodeRelayAllowed(method, []string{method}) {
			t.Fatalf("proto allowed hub-only method %q", method)
		}
	}

	// Verify the JSON schema closed enums stay in exact lockstep with policy.
	schemaPath := filepath.Join("..", "..", "..", "..", "schema", "extension", "hostmodule", "nodecallback.schema.json")
	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		t.Fatalf("read nodecallback.schema.json: %v", err)
	}
	var doc struct {
		Defs map[string]struct {
			Enum []string `json:"enum"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal nodecallback.schema.json: %v", err)
	}
	if !slices.Equal(doc.Defs["LegacyKBCallbackMethod"].Enum, nodecallback.LegacyKBMethods()) {
		t.Fatalf("schema LegacyKBCallbackMethod = %v, want %v", doc.Defs["LegacyKBCallbackMethod"].Enum, nodecallback.LegacyKBMethods())
	}
	if !slices.Equal(doc.Defs["OptInV1StorageCallbackMethod"].Enum, nodecallback.OptInStorageMethods()) {
		t.Fatalf("schema OptInV1StorageCallbackMethod = %v, want %v", doc.Defs["OptInV1StorageCallbackMethod"].Enum, nodecallback.OptInStorageMethods())
	}
	if !slices.Equal(doc.Defs["NodeSafeMethod"].Enum, nodecallback.NodeSafeMethods()) {
		t.Fatalf("schema NodeSafeMethod = %v, want %v", doc.Defs["NodeSafeMethod"].Enum, nodecallback.NodeSafeMethods())
	}
}

func TestNodeStorageRunIsMachineBound(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	installedA := now.Add(-2 * time.Hour)
	installedB := now.Add(-1 * time.Hour)
	revA := now.Add(-10 * time.Minute).UnixNano()
	revB := now.Add(-5 * time.Minute).UnixNano()

	rt := nodecallback.NewRouter(nil, func() time.Time { return now })
	rt.SetStorageEnabled(true)

	route := func(binding nodecallback.Binding, method string, params json.RawMessage) (nodecallback.ResolvedCall, error) {
		var captured nodecallback.ResolvedCall
		_, err := rt.Route(t.Context(), binding, method, params, func(_ context.Context, resolved nodecallback.ResolvedCall) (any, error) {
			captured = resolved
			return map[string]bool{"ok": true}, nil
		})
		return captured, err
	}

	base := nodecallback.NewBinding("machine-a", "example-helper", "slot-1", installedA, revA, true).
		WithEnabled(true).
		WithRunsOnMachine(true).
		WithProcessRun("proc-run-1").
		WithLease(now.Add(10*time.Minute)).
		WithStorageGrant(true, true)

	// Guest-forged authority fields in params must never influence the bound run or machine ID.
	forgedParams := json.RawMessage(`{"key":"state","machine_id":"machine-b","run":"forged-run","installation":"slot-victim","lease":"forever"}`)
	gotA1, err := route(base, "storage.get", forgedParams)
	if err != nil {
		t.Fatalf("machine-a storage.get failed: %v", err)
	}
	if !strings.HasPrefix(gotA1.BoundRun(), "node:") || len(gotA1.BoundRun()) != 45 {
		t.Fatalf("BoundRun() = %q, want bounded node:<40-hex> token", gotA1.BoundRun())
	}
	if gotA1.MachineID() != "machine-a" || gotA1.StorageKey() != "slot-1" || gotA1.ExtensionID() != "example-helper" {
		t.Fatalf("ResolvedCall leaked guest fields: machine=%q slot=%q ext=%q", gotA1.MachineID(), gotA1.StorageKey(), gotA1.ExtensionID())
	}

	// Same inputs produce the exact same bound run across storage.get, storage.list, storage.transaction.
	for _, method := range []string{"storage.list", "storage.transaction"} {
		gotSame, err := route(base, method, json.RawMessage(`{}`))
		if err != nil {
			t.Fatalf("%s failed: %v", method, err)
		}
		if gotSame.BoundRun() != gotA1.BoundRun() {
			t.Fatalf("%s BoundRun = %q, want %q", method, gotSame.BoundRun(), gotA1.BoundRun())
		}
	}

	// Changing ANY host binding dimension produces a distinct bound run.
	variants := []struct {
		name    string
		binding nodecallback.Binding
	}{
		{
			name: "different machine",
			binding: nodecallback.NewBinding("machine-b", "example-helper", "slot-1", installedA, revA, true).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("proc-run-1").WithLease(now.Add(10*time.Minute)).WithStorageGrant(true, true),
		},
		{
			name: "different installation slot",
			binding: nodecallback.NewBinding("machine-a", "example-helper", "slot-2", installedA, revA, true).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("proc-run-1").WithLease(now.Add(10*time.Minute)).WithStorageGrant(true, true),
		},
		{
			name: "different installation epoch",
			binding: nodecallback.NewBinding("machine-a", "example-helper", "slot-1", installedB, revA, true).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("proc-run-1").WithLease(now.Add(10*time.Minute)).WithStorageGrant(true, true),
		},
		{
			name: "different revision",
			binding: nodecallback.NewBinding("machine-a", "example-helper", "slot-1", installedA, revB, true).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("proc-run-1").WithLease(now.Add(10*time.Minute)).WithStorageGrant(true, true),
		},
		{
			name: "restarted process run",
			binding: nodecallback.NewBinding("machine-a", "example-helper", "slot-1", installedA, revA, true).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("proc-run-2").WithLease(now.Add(10*time.Minute)).WithStorageGrant(true, true),
		},
	}
	seenRuns := map[string]string{gotA1.BoundRun(): "base"}
	for _, tc := range variants {
		got, err := route(tc.binding, "storage.get", json.RawMessage(`{"key":"state"}`))
		if err != nil {
			t.Fatalf("%s failed: %v", tc.name, err)
		}
		if prev, dup := seenRuns[got.BoundRun()]; dup {
			t.Fatalf("%s collided with %s on BoundRun %q", tc.name, prev, got.BoundRun())
		}
		seenRuns[got.BoundRun()] = tc.name
	}

	// Missing host process run (or proto helper without host run) is refused.
	noProcRun := base.WithProcessRun("")
	if _, err := route(noProcRun, "storage.get", json.RawMessage(`{"key":"state"}`)); rpcCode(err) != extension.CodePermissionDenied {
		t.Fatalf("missing process run: err = %v, want permission_denied", err)
	}
	if _, ok := proto.NewPluginNodeHubCall("example-helper", revA, "storage.get", json.RawMessage(`{"key":"state"}`), ""); ok {
		t.Fatal("proto.NewPluginNodeHubCall accepted storage.get without a host process run")
	}
}

func TestSecretAndOtherMachineMethodsRefused(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	guard := hostmodule.NewGuard(nil)
	guard.SetEnabled(true)
	gen, err := guard.Enable("example-helper",
		"kb.read", "kb.write", "storage", "secrets", "machines", "assistant.read", "assistant.events", "model.complete", "call:",
	)
	if err != nil {
		t.Fatalf("guard.Enable: %v", err)
	}

	rt := nodecallback.NewRouter(guard, func() time.Time { return now })
	rt.SetStorageEnabled(true)
	binding := validBinding(now).WithGuard(gen, "inv-refused")

	forbidden := []string{
		// Credential broker.
		"secrets.get", "secrets.put", "secrets.delete", "secrets.list",
		"connector.secrets.get", "connector.secrets.put", "connector.secrets.delete",
		"connector.credentials.gh_token",
		"lark_tokens.tenant", "lark_tokens.user", "lark_tokens.endpoint",
		// Other machines / device relay.
		"nodes.call", "machines.pair_link", "machines.status", "machines.usage_snapshot",
		"browser.machines", "browser.run",
		"device.relay.devices", "device.relay.call", "device.relay.cancel",
		// Agent control / assistant / host CLI.
		"assistant.conversations", "assistant.messages", "assistant.session_places",
		"assistant.memory", "assistant.entries.list", "assistant.entries.write",
		"assistant.entries.withdraw", "assistant.rulebooks.list", "assistant.memory_deliveries.list",
		"assistant.event", "assistant.data_status",
		"model.complete", "cli.call", "review.run", "activity.read",
		"style.resolve", "style.current", "style.propose", "style.proposal",
		"transcription.start", "transcription.audio", "transcription.finish", "transcription.cancel",
		// Cross-extension and manager-internal methods.
		"extension.call", "call:other-ext",
		"kb.extension_update", "kb.extension_put_recording", "kb.extension_put_doc",
		"kb.extension_put_speaker_turns", "kb.extension_ack_recording_audio", "kb.extension_regenerate_recap",
		"kb.forget", "hub.context", "notify.compat", "sent.record",
		"quota.http", "gateway.http", "usage.http", "gateway.launchers", "gateway.open", "usage.gateway_accounts",
		// Non-v1 storage methods.
		"storage.request",
		"storage.queue.list", "storage.queue.enqueue", "storage.queue.claim",
		"storage.queue.renew", "storage.queue.ack", "storage.queue.forget", "storage.queue.retry",
		"storage.blob.create", "storage.blob.write", "storage.blob.finish", "storage.blob.delete", "storage.blob.read",
		// Unknown method.
		"custom.arbitrary",
	}

	var calls atomic.Int64
	for _, method := range forbidden {
		if proto.PluginNodeSafeMethod(method) {
			t.Fatalf("proto.PluginNodeSafeMethod(%q) = true, want false", method)
		}
		if proto.PluginNodeRelayAllowed(method, []string{method}) {
			t.Fatalf("proto.PluginNodeRelayAllowed(%q, [%q]) = true, want false", method, method)
		}
		_, err := rt.Route(t.Context(), binding, method, json.RawMessage(`{}`), func(context.Context, nodecallback.ResolvedCall) (any, error) {
			calls.Add(1)
			return nil, nil
		})
		if rpcCode(err) != extension.CodeUnknownMethod {
			t.Fatalf("Route(%q) err = %v (code %q), want unknown_method", method, err, rpcCode(err))
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("refused methods reached executor %d times", calls.Load())
	}
}

func TestStaleRevisionAndLeaseDenied(t *testing.T) {
	baseTime := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	currentTime := baseTime
	nowFn := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return currentTime
	}

	guard := hostmodule.NewGuard(nil)
	guard.SetEnabled(true)
	gen1, err := guard.Enable("example-helper", "kb.read", "storage")
	if err != nil {
		t.Fatalf("guard.Enable: %v", err)
	}

	rt := nodecallback.NewRouter(guard, nowFn)
	rt.SetStorageEnabled(true)

	var calls atomic.Int64
	exec := func(_ context.Context, _ nodecallback.ResolvedCall) (any, error) {
		calls.Add(1)
		return map[string]bool{"ok": true}, nil
	}

	// Sanity: active binding succeeds.
	active := validBinding(baseTime).WithGuard(gen1, "inv-ok")
	if _, err := rt.Route(t.Context(), active, "storage.get", json.RawMessage(`{"key":"state"}`), exec); err != nil {
		t.Fatalf("active binding failed: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}

	installedAt := baseTime.Add(-time.Hour)
	deniedCases := []struct {
		name    string
		method  string
		binding nodecallback.Binding
	}{
		{
			name:   "stale revision on storage",
			method: "storage.get",
			binding: nodecallback.NewBinding("box-1", "example-helper", "slot-example", installedAt, baseTime.UnixNano(), false).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("host-proc-run-1").
				WithLease(baseTime.Add(10*time.Minute)).WithStorageGrant(true, true).WithGuard(gen1, "inv-stale-rev"),
		},
		{
			name:   "stale revision on kb",
			method: "kb.get",
			binding: nodecallback.NewBinding("box-1", "example-helper", "slot-example", installedAt, baseTime.UnixNano(), false).
				WithEnabled(true).WithRunsOnMachine(true).WithLease(baseTime.Add(10*time.Minute)).
				WithHubScopeChecker(func(string) bool { return true }).WithGuard(gen1, "inv-stale-kb"),
		},
		{
			name:    "disabled extension",
			method:  "storage.get",
			binding: active.WithEnabled(false),
		},
		{
			name:    "unselected machine",
			method:  "storage.get",
			binding: active.WithRunsOnMachine(false),
		},
		{
			name:   "unknown machine",
			method: "storage.get",
			binding: nodecallback.NewBinding("", "example-helper", "slot-example", installedAt, baseTime.UnixNano(), true).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("host-proc-run-1").
				WithLease(baseTime.Add(10*time.Minute)).WithStorageGrant(true, true).WithGuard(gen1, "inv-no-machine"),
		},
		{
			name:   "missing host lease on storage",
			method: "storage.list",
			binding: nodecallback.NewBinding("box-1", "example-helper", "slot-example", installedAt, baseTime.UnixNano(), true).
				WithEnabled(true).WithRunsOnMachine(true).WithProcessRun("host-proc-run-1").
				WithStorageGrant(true, true).WithGuard(gen1, "inv-no-lease"),
		},
		{
			name:    "expired lease deadline on storage",
			method:  "storage.transaction",
			binding: active.WithLease(baseTime.Add(-time.Second)),
		},
		{
			name:    "expired lease deadline on kb",
			method:  "kb.get",
			binding: active.WithLease(baseTime.Add(-time.Second)),
		},
		{
			name:    "explicit lease_expired state",
			method:  "kb.get",
			binding: active.WithLeaseExpired(),
		},
	}

	for _, tc := range deniedCases {
		t.Run(tc.name, func(t *testing.T) {
			before := calls.Load()
			if _, err := rt.Route(t.Context(), tc.binding, tc.method, json.RawMessage(`{}`), exec); rpcCode(err) != extension.CodePermissionDenied {
				t.Fatalf("Route(%s) err = %v (code %q), want permission_denied", tc.method, err, rpcCode(err))
			}
			if calls.Load() != before {
				t.Fatalf("denied case %q executed handler", tc.name)
			}
		})
	}

	// Advancing host clock past the lease expires an active binding immediately.
	clockMu.Lock()
	currentTime = baseTime.Add(20 * time.Minute)
	clockMu.Unlock()
	if _, err := rt.Route(t.Context(), active, "storage.get", json.RawMessage(`{"key":"state"}`), exec); rpcCode(err) != extension.CodePermissionDenied {
		t.Fatalf("clock past lease: err = %v, want permission_denied", err)
	}
	clockMu.Lock()
	currentTime = baseTime
	clockMu.Unlock()

	// Disable/re-enable retires gen1 (ABA prevention via P3-P1 hostmodule.Guard).
	guard.Disable("example-helper")
	gen2, err := guard.Enable("example-helper", "kb.read", "storage")
	if err != nil {
		t.Fatalf("guard re-enable: %v", err)
	}
	if _, err := rt.Route(t.Context(), active.WithGuard(gen1, "inv-old-gen"), "storage.get", json.RawMessage(`{"key":"state"}`), exec); rpcCode(err) != extension.CodePermissionDenied {
		t.Fatalf("stale guard generation: err = %v, want permission_denied", err)
	}
	if _, err := rt.Route(t.Context(), active.WithGuard(gen2, "inv-new-gen"), "storage.get", json.RawMessage(`{"key":"state"}`), exec); err != nil {
		t.Fatalf("fresh guard generation failed: %v", err)
	}

	// Revoking storage stops further storage calls immediately while leaving kb.read intact.
	guard.Revoke("example-helper", "storage")
	if _, err := rt.Route(t.Context(), active.WithGuard(gen2, "inv-revoked"), "storage.get", json.RawMessage(`{"key":"state"}`), exec); rpcCode(err) != extension.CodePermissionDenied {
		t.Fatalf("revoked storage permission: err = %v, want permission_denied", err)
	}
	if _, err := rt.Route(t.Context(), active.WithGuard(gen2, "inv-kb-still-ok"), "kb.get", json.RawMessage(`{}`), exec); err != nil {
		t.Fatalf("kb.get after revoking storage failed: %v", err)
	}

	// Concurrent route + toggle/revoke stress under -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _ = rt.Route(context.Background(), active.WithGuard(gen2, ""), "kb.get", json.RawMessage(`{}`), func(context.Context, nodecallback.ResolvedCall) (any, error) {
					return nil, nil
				})
			}
		}()
	}
	for i := 0; i < 10; i++ {
		rt.SetStorageEnabled(i%2 == 0)
		guard.Revoke("example-helper", "kb.read")
		_, _ = guard.Enable("example-helper", "kb.read", "storage")
	}
	wg.Wait()
}

func TestScopeCheckedBeforeParamsOnNode(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	rt := nodecallback.NewRouter(nil, func() time.Time { return now })
	rt.SetStorageEnabled(true)

	malformedPayloads := []json.RawMessage{
		json.RawMessage(`{broken-json`),
		json.RawMessage(`{"unexpected_field":123}`),
		json.RawMessage(`{}`),
		json.RawMessage(`null`),
	}

	var execCalls atomic.Int64
	strictParamValidator := func(_ context.Context, resolved nodecallback.ResolvedCall) (any, error) {
		execCalls.Add(1)
		var obj map[string]any
		if err := json.Unmarshal(resolved.Params(), &obj); err != nil {
			return nil, &rpc.Error{Code: "invalid_params", Message: "bad json"}
		}
		if _, ok := obj["unexpected_field"]; ok {
			return nil, &rpc.Error{Code: "invalid_params", Message: "unknown field"}
		}
		return map[string]bool{"ok": true}, nil
	}

	// 1. Storage methods without storage grant: permission_denied BEFORE param decoding/validation.
	noStorage := validBinding(now).WithStorageGrant(true, false)
	nonPublicRuntime := validBinding(now).WithStorageGrant(false, true)
	for _, tc := range []struct {
		name    string
		binding nodecallback.Binding
	}{
		{"missing storage grant", noStorage},
		{"non-public runtime", nonPublicRuntime},
	} {
		for _, method := range []string{"storage.get", "storage.list", "storage.transaction"} {
			for _, payload := range malformedPayloads {
				_, err := rt.Route(t.Context(), tc.binding, method, payload, strictParamValidator)
				if rpcCode(err) != extension.CodePermissionDenied {
					t.Fatalf("%s %s with %q: err = %v (code %q), want permission_denied before params check", tc.name, method, payload, err, rpcCode(err))
				}
			}
		}
	}

	// 2. KB methods without matching hub scope: permission_denied (with {scope} data) BEFORE param decoding.
	writeOnlyKB := validBinding(now).WithHubScopeChecker(func(scope string) bool { return scope == extension.ScopeKBWrite })
	for _, method := range []string{"kb.get", "kb.list", "kb.search", "kb.put_speaker_turns"} {
		for _, payload := range malformedPayloads {
			_, err := rt.Route(t.Context(), writeOnlyKB, method, payload, strictParamValidator)
			re := rpcError(err)
			if re == nil || re.Code != extension.CodePermissionDenied {
				t.Fatalf("%s without scope and payload %q: err = %v, want permission_denied", method, payload, err)
			}
			wantPolicy, _ := nodecallback.Lookup(method)
			if !strings.Contains(string(re.Data), `"`+wantPolicy.Scope()+`"`) {
				t.Fatalf("%s denial data = %s, want scope %q", method, re.Data, wantPolicy.Scope())
			}
		}
	}
	if execCalls.Load() != 0 {
		t.Fatalf("scope-denied calls reached param validator %d times", execCalls.Load())
	}

	// 3. Once scope IS granted, malformed params reach the validator and fail with invalid_params.
	granted := validBinding(now)
	if _, err := rt.Route(t.Context(), granted, "storage.get", json.RawMessage(`{"unexpected_field":123}`), strictParamValidator); rpcCode(err) != "invalid_params" {
		t.Fatalf("granted storage.get with invalid params: err = %v, want invalid_params", err)
	}
	if execCalls.Load() != 1 {
		t.Fatalf("execCalls = %d, want 1", execCalls.Load())
	}
}

func TestLegacyKBCallbackWireUnchanged(t *testing.T) {
	// 1. Method constant and wire JSON for legacy KB callbacks remain byte-for-byte identical.
	if proto.MethodPluginNodeHubCall != "plugin.node.hub_call" {
		t.Fatalf("MethodPluginNodeHubCall = %q, want %q", proto.MethodPluginNodeHubCall, "plugin.node.hub_call")
	}
	req, ok := proto.NewPluginNodeHubCall("example-helper", 42, "kb.put_recording", json.RawMessage(`{"id":"x"}`), "ignored-host-run")
	if !ok {
		t.Fatal("NewPluginNodeHubCall rejected legacy KB call")
	}
	if req.Run != "" {
		t.Fatalf("legacy KB call carried Run = %q, want empty", req.Run)
	}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal legacy KB call: %v", err)
	}
	const wantWire = `{"identity_revision":42,"id":"example-helper","method":"kb.put_recording","params":{"id":"x"}}`
	if string(raw) != wantWire {
		t.Fatalf("legacy KB wire JSON = %s, want %s", raw, wantWire)
	}

	// Legacy KB call also succeeds without a host process run (backward compatible with legacy relay paths).
	reqNoRun, ok := proto.NewPluginNodeHubCall("example-helper", 42, "kb.owner", nil, "")
	if !ok {
		t.Fatal("NewPluginNodeHubCall rejected legacy KB call without run")
	}
	rawNoRun, err := json.Marshal(reqNoRun)
	if err != nil {
		t.Fatalf("marshal legacy KB call without params: %v", err)
	}
	const wantNoRunWire = `{"identity_revision":42,"id":"example-helper","method":"kb.owner"}`
	if string(rawNoRun) != wantNoRunWire {
		t.Fatalf("legacy KB wire JSON (no params) = %s, want %s", rawNoRun, wantNoRunWire)
	}

	// Default PluginNodeStart omits callback_methods so start wire JSON is unchanged.
	startRaw, err := json.Marshal(proto.PluginNodeStart{
		ID: "notes", Name: "Notes", Version: "1.0.0", Command: "node/helper", RPC: true, Keep: "lease", Init: proto.PluginNodeInitPayload("{}"),
	})
	if err != nil {
		t.Fatalf("marshal PluginNodeStart: %v", err)
	}
	if strings.Contains(string(startRaw), `"callback_methods"`) {
		t.Fatalf("default PluginNodeStart unexpectedly emitted callback_methods: %s", startRaw)
	}

	// 2. Both default-off and opt-in-on routers preserve legacy KB routing, empty-param normalization, and empty BoundRun.
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, optIn := range []bool{false, true} {
		rt := nodecallback.NewRouter(nil, func() time.Time { return now })
		rt.SetStorageEnabled(optIn)
		// Legacy KB does not require storage grant or process run; missing lease on keep-always reconnect remains compatible.
		legacyBinding := nodecallback.NewBinding("box-1", "example-helper", "slot-example", now.Add(-time.Hour), now.UnixNano(), true).
			WithEnabled(true).
			WithRunsOnMachine(true).
			WithHubScopeChecker(func(string) bool { return true })

		for _, method := range nodecallback.LegacyKBMethods() {
			var got nodecallback.ResolvedCall
			out, err := rt.Route(t.Context(), legacyBinding, method, nil, func(_ context.Context, resolved nodecallback.ResolvedCall) (any, error) {
				got = resolved
				return map[string]string{"method": resolved.Method()}, nil
			})
			if err != nil {
				t.Fatalf("optIn=%v legacy method %s failed: %v", optIn, method, err)
			}
			if got.BoundRun() != "" {
				t.Fatalf("optIn=%v legacy method %s got BoundRun=%q, want empty", optIn, method, got.BoundRun())
			}
			if string(got.Params()) != `{}` {
				t.Fatalf("optIn=%v legacy method %s params = %s, want {}", optIn, method, got.Params())
			}
			if out.(map[string]string)["method"] != method {
				t.Fatalf("optIn=%v legacy method %s output = %v", optIn, method, out)
			}
		}
	}
}
