package outboundcomposeadapt

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhook"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// bridgePut records one conditional write.
type bridgePut struct {
	key   string
	value any
}

// bridgeKV is an in-memory modeBridgeKV with ON CONFLICT DO NOTHING semantics.
// It embeds the test MemStore only to satisfy the full platform.Store interface
// the Host.Store return type requires; the bridge path uses the overridden
// Setting and the extra PutSettingIfUnset.
type bridgeKV struct {
	*platformtest.MemStore
	mu        sync.Mutex
	settings  map[string]json.RawMessage
	puts      []bridgePut
	putErr    error
	readErr   error
	putCalls  int
	readCalls int
	// readFailKeys, when non-empty, makes Setting fail only for those keys.
	readFailKeys map[string]bool
}

func newBridgeKV() *bridgeKV {
	return &bridgeKV{
		MemStore: &platformtest.MemStore{},
		settings: map[string]json.RawMessage{},
	}
}

func (k *bridgeKV) Setting(_ context.Context, key string, out any) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.readCalls++
	if k.readErr != nil {
		return false, k.readErr
	}
	if k.readFailKeys[key] {
		return false, errors.New("transient read failure for " + key)
	}
	raw, ok := k.settings[key]
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false, err
	}
	return true, nil
}

func (k *bridgeKV) PutSettingIfUnset(_ context.Context, key string, value any) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.putCalls++
	if k.putErr != nil {
		return k.putErr
	}
	if _, exists := k.settings[key]; exists {
		// Mirror INSERT ... ON CONFLICT (key) DO NOTHING.
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	k.settings[key] = raw
	k.puts = append(k.puts, bridgePut{key: key, value: value})
	return nil
}

func (k *bridgeKV) raw(key string) json.RawMessage {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.settings[key]
}

func (k *bridgeKV) putCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return len(k.puts)
}

func (k *bridgeKV) readCount() int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.readCalls
}

// Neutral fixture codes for the adapter tests. They stand in for an external
// provider's own open code namespace; the adapter never names any one provider.
// The real outbound-style codes are bound by the composition root and pinned by
// its wiring test in internal/modules/all.
const (
	testHintDecisionAsk        = "fixture.decision_ask"
	testHintDialect            = "fixture.dialect_residual"
	testGuardWhitespace        = "fixture.whitespace"
	testHintReferencedDocStale = "brief.referenced_doc_stale"
)

// Test-only target registration. The production registration happens in the
// composition root; the adapt package's own test binary does not import it.
// Unique purposes keep these tests independent of the global real mapping.
//
// The hint bindings exercise the neutral code->hint registry end to end without
// the adapter naming the outbound-style vocabulary.
func init() {
	RegisterModeBridgeTarget("test-compose", ModeBridgeDomainCompose, "extension.test-compose-style")
	RegisterModeBridgeTarget("test-doc", ModeBridgeDomainDoc, "extension.test-doc-brief")
	outboundhook.RegisterAnnotationHints("test-hook-hints", map[string]outboundhookwire.AnnotationHint{
		testHintDecisionAsk:        outboundhookwire.AnnotationHintMissingDecisionAsk,
		testHintDialect:            outboundhookwire.AnnotationHintDialectResidual,
		testHintReferencedDocStale: outboundhookwire.AnnotationHintReferencedDocStale,
	})
}

func bridgeSnap(domain, mode string, legacy json.RawMessage, targetExists bool) modeBridgeDomainSnapshot {
	targetKey := modeBridgeModelKey(modeBridgeTargetPurposeOrTest(domain))
	return modeBridgeDomainSnapshot{
		Domain:       domain,
		Mode:         mode,
		TargetKey:    targetKey,
		SentinelKey:  modeBridgeSentinelKey(domain),
		LegacyRaw:    legacy,
		TargetExists: targetExists,
	}
}

// modeBridgeTargetPurposeOrTest mirrors the registry lookup with a test-only
// fallback for an unregistered domain used by the pure planner tests.
func modeBridgeTargetPurposeOrTest(domain string) string {
	if target, ok := modeBridgeTargetFor(domain); ok {
		return target.purpose
	}
	return "extension.test-" + domain
}

// The required default-off case: an inactive domain writes nothing at all
// (not even its sentinel), and is therefore not considered complete.
func TestModeBridgeDomainOffWritesNothing(t *testing.T) {
	for _, mode := range []string{"", "off", "bogus"} {
		kv := newBridgeKV()
		snap := bridgeSnap(ModeBridgeDomainCompose, mode, nil, false)
		n, err := applyModeBridgeDomain(context.Background(), kv, snap)
		if err != nil {
			t.Fatalf("mode=%q unexpected error: %v", mode, err)
		}
		if n != 0 || kv.putCount() != 0 {
			t.Fatalf("mode=%q off domain must write nothing, n=%d puts=%d", mode, n, kv.putCount())
		}
	}
}

// An opted-in domain with an explicit legacy pin seeds its own slot verbatim
// and records its own per-domain sentinel.
func TestModeBridgeDomainFirstRunAppliesSeedAndSentinel(t *testing.T) {
	legacy := json.RawMessage(`{"revision":3,"binding":{"provider":"launcher.home","model":"answer-pro","effort":"high"}}`)
	kv := newBridgeKV()
	snap := bridgeSnap(ModeBridgeDomainCompose, "enforce", legacy, false)
	n, err := applyModeBridgeDomain(context.Background(), kv, snap)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 || kv.putCount() != 2 {
		t.Fatalf("applied=%d puts=%d, want seed+sentinel", n, kv.putCount())
	}
	if got := kv.raw(snap.TargetKey); string(got) != string(legacy) {
		t.Fatalf("seed=%s want legacy %s", got, legacy)
	}
	if got := kv.raw(snap.SentinelKey); string(got) != "true" {
		t.Fatalf("sentinel=%s, want true", got)
	}
	ops := planModeBridgeDomain(snap)
	if len(ops) != 2 || ops[1].Key != snap.SentinelKey {
		t.Fatalf("ops order=%+v, want seed then sentinel", ops)
	}
}

// The two domains have independent sentinel keys: migrating compose must not
// mark doc done and vice versa.
func TestModeBridgeDomainsHaveIndependentSentinels(t *testing.T) {
	if modeBridgeSentinelKey(ModeBridgeDomainCompose) == modeBridgeSentinelKey(ModeBridgeDomainDoc) {
		t.Fatal("compose and doc sentinel keys must differ")
	}
	cSnap := bridgeSnap(ModeBridgeDomainCompose, "enforce", json.RawMessage(`{"binding":{"model":"m"}}`), false)
	dSnap := bridgeSnap(ModeBridgeDomainDoc, "enforce", json.RawMessage(`{"binding":{"model":"m"}}`), false)
	if planModeBridgeDomain(cSnap)[len(planModeBridgeDomain(cSnap))-1].Key != cSnap.SentinelKey {
		t.Fatal("compose planner must use the compose sentinel")
	}
	if planModeBridgeDomain(dSnap)[len(planModeBridgeDomain(dSnap))-1].Key != dSnap.SentinelKey {
		t.Fatal("doc planner must use the doc sentinel")
	}
}

// A legacy record with no explicit binding inherits kb, exactly like the
// extension purpose, so only the domain sentinel is written.
func TestModeBridgeInheritedLegacyBindingOnlySentinel(t *testing.T) {
	legacy := json.RawMessage(`{"revision":2,"binding":{}}`)
	kv := newBridgeKV()
	snap := bridgeSnap(ModeBridgeDomainDoc, "shadow", legacy, false)
	if n, _ := applyModeBridgeDomain(context.Background(), kv, snap); n != 1 {
		t.Fatalf("n=%d, want only sentinel", n)
	}
	if kv.raw(snap.TargetKey) != nil {
		t.Fatal("an inherited legacy binding must not be copied")
	}
}

// Effort-only pins are explicit: a record whose binding carries only effort
// must still be copied so the chosen reasoning effort survives the cutover.
func TestModeBridgeEffortOnlyBindingIsExplicit(t *testing.T) {
	if !legacyHasExplicitBinding(json.RawMessage(`{"binding":{"effort":"xhigh"}}`)) {
		t.Fatal("effort-only binding must count as explicit")
	}
	if legacyHasExplicitBinding(json.RawMessage(`{"binding":{"provider":"","model":"","effort":"  "}}`)) {
		t.Fatal("blank effort must not count as explicit")
	}
	legacy := json.RawMessage(`{"revision":7,"binding":{"effort":"medium"}}`)
	kv := newBridgeKV()
	snap := bridgeSnap(ModeBridgeDomainCompose, "enforce", legacy, false)
	if _, err := applyModeBridgeDomain(context.Background(), kv, snap); err != nil {
		t.Fatal(err)
	}
	if got := kv.raw(snap.TargetKey); string(got) != string(legacy) {
		t.Fatalf("effort-only seed=%s want %s", got, legacy)
	}
}

// A present sentinel makes the planner a strict no-op, preserving later user
// edits.
func TestModeBridgeSentinelPresentNoop(t *testing.T) {
	snap := bridgeSnap(ModeBridgeDomainCompose, "enforce",
		json.RawMessage(`{"binding":{"model":"legacy"}}`), false)
	snap.Sentinel = true
	if ops := planModeBridgeDomain(snap); len(ops) != 0 {
		t.Fatalf("sentinel present must plan no ops, got %+v", ops)
	}
}

// PutSettingIfUnset never overwrites a slot the user already created.
func TestModeBridgeConditionalWriteNeverOverwritesExistingSlot(t *testing.T) {
	legacy := json.RawMessage(`{"revision":1,"binding":{"model":"legacy"}}`)
	userValue := json.RawMessage(`{"revision":5,"binding":{"model":"user"}}`)
	kv := newBridgeKV()
	snap := bridgeSnap(ModeBridgeDomainCompose, "enforce", legacy, true)
	kv.settings[snap.TargetKey] = userValue
	if _, err := applyModeBridgeDomain(context.Background(), kv, snap); err != nil {
		t.Fatal(err)
	}
	if got := kv.raw(snap.TargetKey); string(got) != string(userValue) {
		t.Fatalf("existing slot must win, got %s", got)
	}
}

// A seed store error aborts before the sentinel so a later run retries.
func TestModeBridgeStoreErrorLeavesSentinelUnwritten(t *testing.T) {
	kv := newBridgeKV()
	kv.putErr = errors.New("db down")
	snap := bridgeSnap(ModeBridgeDomainCompose, "enforce",
		json.RawMessage(`{"binding":{"model":"m"}}`), false)
	if _, err := applyModeBridgeDomain(context.Background(), kv, snap); err == nil {
		t.Fatal("expected store error to propagate")
	}
	if kv.raw(snap.SentinelKey) != nil {
		t.Fatal("sentinel must not be written when a seed fails")
	}
}

// bridgeHost overrides Store to return the conditional-write fake while
// retaining the stub host's ComposeMode/Knowledge/Logf behavior.
type bridgeHost struct {
	*stubHost
	kv       *bridgeKV
	docMode  outboundcompose.Mode
	docCalls int
}

func (h *bridgeHost) Store() platform.Store { return h.kv }

func (h *bridgeHost) DocBriefMode(context.Context) outboundcompose.Mode {
	h.docCalls++
	return h.docMode
}

func newBridgeComponent(t *testing.T, kv *bridgeKV, composeMode, docMode outboundcompose.Mode) (*Component, *bridgeHost) {
	t.Helper()
	sh := newStubHost(t)
	sh.mode = composeMode
	host := &bridgeHost{stubHost: sh, kv: kv, docMode: docMode}
	return New(host), host
}

// Running the full bridge once migrates every active domain. After the first
// successful run the in-memory marker suppresses repeat IO; the durable
// sentinels independently guard restart.
func TestComponentRunModeBridgeMigratesBothDomains(t *testing.T) {
	kv := newBridgeKV()
	legacy := json.RawMessage(`{"revision":1,"binding":{"provider":"launcher.x","model":"m-x","effort":"high"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	comp, _ := newBridgeComponent(t, kv, outboundcompose.ModeEnforce, outboundcompose.ModeEnforce)
	comp.runModeBridge(context.Background())

	cKey := modeBridgeModelKey("extension.test-compose-style")
	dKey := modeBridgeModelKey("extension.test-doc-brief")
	if got := kv.raw(cKey); string(got) != string(legacy) {
		t.Fatalf("compose slot not seeded: %s", got)
	}
	if got := kv.raw(dKey); string(got) != string(legacy) {
		t.Fatalf("doc slot not seeded: %s", got)
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainCompose)) == nil ||
		kv.raw(modeBridgeSentinelKey(ModeBridgeDomainDoc)) == nil {
		t.Fatal("both per-domain sentinels must be written")
	}
	firstCalls := kv.putCalls
	comp.runModeBridge(context.Background())
	if kv.putCalls != firstCalls {
		t.Fatalf("in-memory markers must suppress repeat writes: %d -> %d", firstCalls, kv.putCalls)
	}
}

// Migration order independence: compose active first while doc is off must
// migrate compose only; switching doc on afterwards migrates doc without
// touching compose's already-completed state. The reverse order must also work.
func TestComponentPerDomainOrderingComposeFirstThenDoc(t *testing.T) {
	kv := newBridgeKV()
	legacy := json.RawMessage(`{"binding":{"model":"m"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	comp, host := newBridgeComponent(t, kv, outboundcompose.ModeEnforce, outboundcompose.ModeOff)

	// First call: only compose is active.
	comp.runModeBridge(context.Background())
	cKey := modeBridgeModelKey("extension.test-compose-style")
	dKey := modeBridgeModelKey("extension.test-doc-brief")
	if kv.raw(cKey) == nil {
		t.Fatal("compose domain should migrate while active")
	}
	if kv.raw(dKey) != nil {
		t.Fatal("off doc domain must not migrate")
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainDoc)) != nil {
		t.Fatal("off doc domain must not write its sentinel")
	}
	if !comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("compose should be memory-complete")
	}
	if comp.bridge.completed(ModeBridgeDomainDoc) {
		t.Fatal("doc must stay incomplete while off")
	}

	// Runtime transition: doc switches on. The in-memory doc marker is absent,
	// so the next call migrates it; compose stays a no-op via its marker.
	host.docMode = outboundcompose.ModeEnforce
	comp.runModeBridge(context.Background())
	if kv.raw(dKey) == nil {
		t.Fatal("doc domain should migrate after off->enforce transition")
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainDoc)) == nil {
		t.Fatal("doc sentinel should be written after migration")
	}
}

// Reverse ordering: doc first, compose later.
func TestComponentPerDomainOrderingDocFirstThenCompose(t *testing.T) {
	kv := newBridgeKV()
	legacy := json.RawMessage(`{"binding":{"model":"m"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	comp, host := newBridgeComponent(t, kv, outboundcompose.ModeOff, outboundcompose.ModeShadow)
	comp.runModeBridge(context.Background())

	cKey := modeBridgeModelKey("extension.test-compose-style")
	dKey := modeBridgeModelKey("extension.test-doc-brief")
	if kv.raw(dKey) == nil {
		t.Fatal("doc domain should migrate first")
	}
	if kv.raw(cKey) != nil {
		t.Fatal("off compose domain must not migrate")
	}

	host.mode = outboundcompose.ModeEnforce
	comp.runModeBridge(context.Background())
	if kv.raw(cKey) == nil {
		t.Fatal("compose domain should migrate after off->enforce transition")
	}
}

// A transient read error must not consume the domain: the marker stays unset
// and a retry after the store recovers migrates fully. This replaces the old
// sync.Once behavior that swallowed errors forever.
func TestComponentTransientReadErrorRetries(t *testing.T) {
	kv := newBridgeKV()
	legacy := json.RawMessage(`{"binding":{"model":"m"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	comp, _ := newBridgeComponent(t, kv, outboundcompose.ModeEnforce, outboundcompose.ModeOff)

	// Fail the compose sentinel read once.
	kv.readFailKeys = map[string]bool{modeBridgeSentinelKey(ModeBridgeDomainCompose): true}
	comp.runModeBridge(context.Background())
	if comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("read failure must not mark the domain complete")
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainCompose)) != nil {
		t.Fatal("no sentinel may be written after a read failure")
	}

	// Recover and retry.
	kv.readFailKeys = nil
	comp.runModeBridge(context.Background())
	if !comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("successful retry must mark the domain complete")
	}
	if kv.raw(modeBridgeModelKey("extension.test-compose-style")) == nil {
		t.Fatal("retry should complete the seed")
	}
}

// A transient apply error likewise leaves the domain retryable.
func TestComponentTransientApplyErrorRetries(t *testing.T) {
	kv := newBridgeKV()
	legacy := json.RawMessage(`{"binding":{"model":"m"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	comp, _ := newBridgeComponent(t, kv, outboundcompose.ModeEnforce, outboundcompose.ModeOff)
	kv.putErr = errors.New("deadline exceeded")
	comp.runModeBridge(context.Background())
	if comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("apply failure must not mark the domain complete")
	}

	kv.putErr = nil
	comp.runModeBridge(context.Background())
	if !comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("retry after apply recovery must complete")
	}
}

// The mutex marker map is safe for concurrent use.
func TestModeBridgeStateConcurrentMarks(t *testing.T) {
	var st modeBridgeState
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			st.markCompleted(ModeBridgeDomainCompose)
			_ = st.completed(ModeBridgeDomainCompose)
		}()
	}
	wg.Wait()
	if !st.completed(ModeBridgeDomainCompose) {
		t.Fatal("domain should be complete after concurrent marks")
	}
}

// An unregistered domain (the persona_core_only build leaves the registry
// empty for every target) is a natural no-op and is not marked complete.
func TestUnregisteredDomainIsNoop(t *testing.T) {
	kv := newBridgeKV()
	comp, _ := newBridgeComponent(t, kv, outboundcompose.ModeEnforce, outboundcompose.ModeEnforce)
	comp.runDomainModeBridge(context.Background(), kv, "domain-with-no-target")
	if kv.putCount() != 0 {
		t.Fatalf("unregistered domain must not write, got %d puts", kv.putCount())
	}
	if comp.bridge.completed("domain-with-no-target") {
		t.Fatal("unregistered domain must remain incomplete")
	}
}

// A runtime-switched-off owner module is treated as absent: the bridge performs
// no read or write of that target's model slot or sentinel and leaves the domain
// incomplete. Re-enabling the module at runtime (the live predicate is read on
// every run) migrates it normally. This is the runtime-switch half of the
// core-and-modules contract; the registry's moduleID drives the gate.
func TestModeBridgeRuntimeSwitchOffSkipsIOAndReenableMigrates(t *testing.T) {
	kv := newBridgeKV()
	legacy := json.RawMessage(`{"revision":4,"binding":{"provider":"launcher.x","model":"m-x","effort":"high"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	baselinePuts := kv.putCount() // the setup write of the legacy pin, not a bridge write

	// A mutex-guarded live Set models the manager's effective switch, which a
	// hot toggle changes without rebuilding the Component.
	var switchMu sync.RWMutex
	current := moduleswitch.Set{}
	moduleOn := func(id string) bool {
		switchMu.RLock()
		defer switchMu.RUnlock()
		return current.On(id)
	}

	sh := newStubHost(t)
	sh.mode = outboundcompose.ModeEnforce
	host := &bridgeHost{stubHost: sh, kv: kv, docMode: outboundcompose.ModeOff}
	comp := New(host, WithModuleSwitchOn(moduleOn))

	const moduleID = "test-compose"
	if target, ok := modeBridgeTargetFor(ModeBridgeDomainCompose); !ok || target.moduleID != moduleID {
		t.Fatalf("test registration must preserve module id %q, got %+v ok=%v", moduleID, target, ok)
	}

	// Runtime switch-off before the first bridge run: zero kv IO and no marker.
	switchMu.Lock()
	current = moduleswitch.Off(moduleID)
	switchMu.Unlock()
	comp.runDomainModeBridge(context.Background(), kv, ModeBridgeDomainCompose)
	if reads := kv.readCount(); reads != 0 {
		t.Fatalf("switched-off module must not read settings/sentinel, got %d reads", reads)
	}
	if puts := kv.putCount() - baselinePuts; puts != 0 {
		t.Fatalf("switched-off module must not write settings/sentinel, got %d bridge puts", puts)
	}
	if comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("switched-off module must not be marked complete")
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainCompose)) != nil {
		t.Fatal("switched-off module must not write its sentinel")
	}
	if kv.raw(modeBridgeModelKey("extension.test-compose-style")) != nil {
		t.Fatal("switched-off module must not write its model slot")
	}

	// Runtime re-enable: the same long-lived component now migrates normally.
	switchMu.Lock()
	current = moduleswitch.Set{}
	switchMu.Unlock()
	comp.runDomainModeBridge(context.Background(), kv, ModeBridgeDomainCompose)
	cKey := modeBridgeModelKey("extension.test-compose-style")
	if got := kv.raw(cKey); string(got) != string(legacy) {
		t.Fatalf("re-enabled module should seed its slot, got %s", got)
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainCompose)) == nil {
		t.Fatal("re-enabled module should write its sentinel")
	}
	if !comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("re-enabled module should be marked complete after migration")
	}

	// A switch that names a different module must not gate this target: the
	// registry carries the target's own module id.
	otherKV := newBridgeKV()
	otherComp := New(
		&bridgeHost{stubHost: newStubHost(t), kv: otherKV, docMode: outboundcompose.ModeOff},
		WithModuleSwitchOn(func(id string) bool { return id != "unrelated-module" }),
	)
	otherComp.runDomainModeBridge(context.Background(), otherKV, ModeBridgeDomainCompose)
	if otherKV.readCount() == 0 {
		t.Fatal("an unrelated off module must not gate the registered target")
	}

	// Concurrent reads of the live predicate while toggling must stay race-free.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = comp.moduleEnabled(moduleID)
			switchMu.Lock()
			if i%2 == 0 {
				current = moduleswitch.Off(moduleID)
			} else {
				current = moduleswitch.Set{}
			}
			switchMu.Unlock()
		}(i)
	}
	wg.Wait()
}

// The switch predicate is consulted per run, not captured at construction: a
// component built with a fixed all-on predicate keeps migrating even if a later
// toggle would switch the module off (the production closure reads the live
// runtime Set; this test pins that the gate is evaluated on each invocation).
func TestModeBridgeSwitchGateEvaluatedPerRun(t *testing.T) {
	kv := newBridgeKV()
	legacy := json.RawMessage(`{"binding":{"model":"m"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	baselinePuts := kv.putCount()
	enabled := true
	comp, _ := newBridgeComponent(t, kv, outboundcompose.ModeEnforce, outboundcompose.ModeOff)
	comp.moduleOn = func(string) bool { return enabled }

	enabled = false
	comp.runDomainModeBridge(context.Background(), kv, ModeBridgeDomainCompose)
	if kv.readCount() != 0 || kv.putCount()-baselinePuts != 0 {
		t.Fatal("off predicate must skip all IO")
	}
	enabled = true
	comp.runDomainModeBridge(context.Background(), kv, ModeBridgeDomainCompose)
	if kv.raw(modeBridgeModelKey("extension.test-compose-style")) == nil {
		t.Fatal("on predicate must migrate on the next run")
	}
}

// bridgeContributorSource is a scripted installed-extension list for the
// surface-discovery fallback.
type bridgeContributorSource struct {
	contributors []outboundhookwire.Contributor
}

func (s *bridgeContributorSource) OutboundContributors() []outboundhookwire.Contributor {
	return s.contributors
}

// The generic discovery maps a neutral domain to the installed extension that
// declares the matching manifest surface, deriving the purpose from the
// extension id without any Core module literal.
func TestModeBridgeDiscoveredTargetMapsDeclaredSurfaces(t *testing.T) {
	contributors := []outboundhookwire.Contributor{
		{ID: "doc-extension", Surfaces: []outboundhookwire.Surface{outboundhookwire.SurfaceDocument}},
		{ID: "style-extension", Surfaces: []outboundhookwire.Surface{outboundhookwire.SurfaceMessage}},
		{ID: "  ", Surfaces: []outboundhookwire.Surface{outboundhookwire.SurfaceMessage}},
	}

	compose, ok := modeBridgeDiscoveredTarget(ModeBridgeDomainCompose, contributors)
	if !ok || compose.moduleID != "style-extension" ||
		compose.purpose != assistantwire.ExtensionPurposePrefix+"style-extension" {
		t.Fatalf("compose target = %+v ok=%v", compose, ok)
	}
	doc, ok := modeBridgeDiscoveredTarget(ModeBridgeDomainDoc, contributors)
	if !ok || doc.moduleID != "doc-extension" ||
		doc.purpose != assistantwire.ExtensionPurposePrefix+"doc-extension" {
		t.Fatalf("doc target = %+v ok=%v", doc, ok)
	}

	// A document-only extension must not own the message domain.
	if _, ok := modeBridgeDiscoveredTarget(ModeBridgeDomainCompose,
		[]outboundhookwire.Contributor{{ID: "doc-only", Surfaces: []outboundhookwire.Surface{outboundhookwire.SurfaceDocument}}}); ok {
		t.Fatal("document-only contributor must not resolve the compose domain")
	}
	// Unknown domains and empty lists resolve nothing.
	if _, ok := modeBridgeDiscoveredTarget("other", contributors); ok {
		t.Fatal("unknown domain must not resolve a target")
	}
	if _, ok := modeBridgeDiscoveredTarget(ModeBridgeDomainCompose, nil); ok {
		t.Fatal("empty contributor list must resolve nothing")
	}
}

// P2 regression: in persona_core_only/trimmed builds the builtin
// RegisterModeBridgeTarget init is compiled out, so the static registry has no
// target. A separately installed same-surface extension must still receive the
// legacy explicit pin via installed-extension discovery.
func TestModeBridgeDiscoveredInstalledExtensionMigratesWithoutStaticTarget(t *testing.T) {
	// The package test init registers static compose/doc targets; simulate a
	// trimmed build by removing the compose registration for this test and
	// restoring it afterwards. No test in this package runs in parallel.
	modeBridgeTargetsMu.Lock()
	saved, hadSaved := modeBridgeTargets[ModeBridgeDomainCompose]
	delete(modeBridgeTargets, ModeBridgeDomainCompose)
	modeBridgeTargetsMu.Unlock()
	t.Cleanup(func() {
		modeBridgeTargetsMu.Lock()
		defer modeBridgeTargetsMu.Unlock()
		if hadSaved {
			modeBridgeTargets[ModeBridgeDomainCompose] = saved
		} else {
			delete(modeBridgeTargets, ModeBridgeDomainCompose)
		}
	})

	kv := newBridgeKV()
	legacy := json.RawMessage(`{"revision":1,"binding":{"provider":"launcher.x","model":"m-x","effort":"high"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	src := &bridgeContributorSource{contributors: []outboundhookwire.Contributor{{
		ID:       "outbound-style",
		Surfaces: []outboundhookwire.Surface{outboundhookwire.SurfaceMessage},
	}}}
	sh := newStubHost(t)
	sh.mode = outboundcompose.ModeEnforce
	host := &bridgeHost{stubHost: sh, kv: kv, docMode: outboundcompose.ModeOff}
	comp := New(host, WithHookProviders(src))

	comp.runDomainModeBridge(context.Background(), kv, ModeBridgeDomainCompose)

	wantKey := modeBridgeModelKey(assistantwire.ExtensionPurposePrefix + "outbound-style")
	if got := kv.raw(wantKey); string(got) != string(legacy) {
		t.Fatalf("discovered extension slot not seeded: got %s want %s", got, legacy)
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainCompose)) == nil {
		t.Fatal("domain sentinel must be written after discovery migration")
	}
	if !comp.bridge.completed(ModeBridgeDomainCompose) {
		t.Fatal("discovered domain must be marked complete")
	}
}

// P2 regression (ma-review comment 4980310326): a contributor whose public ID
// changed through an identity-preserving rename keeps the stable StorageKey.
// The discovered model purpose must use that storage key (the same identity
// model configuration and model.complete key on), while moduleID stays the
// current public id the runtime switch is keyed by.
func TestModeBridgeDiscoveredTargetUsesStorageKeyForPurpose(t *testing.T) {
	contributors := []outboundhookwire.Contributor{{
		ID:         "outbound-style-new-public-id",
		StorageKey: "outbound-style",
		Surfaces:   []outboundhookwire.Surface{outboundhookwire.SurfaceMessage},
	}}
	target, ok := modeBridgeDiscoveredTarget(ModeBridgeDomainCompose, contributors)
	if !ok {
		t.Fatal("renamed contributor must resolve the compose domain")
	}
	if target.moduleID != "outbound-style-new-public-id" {
		t.Fatalf("moduleID must keep the public id for the runtime switch, got %q", target.moduleID)
	}
	if want := assistantwire.ExtensionPurposePrefix + "outbound-style"; target.purpose != want {
		t.Fatalf("purpose must use the storage key %q, got %q", want, target.purpose)
	}

	// A contributor without a distinct storage key falls back to the public id.
	fallback, ok := modeBridgeDiscoveredTarget(ModeBridgeDomainCompose, []outboundhookwire.Contributor{{
		ID:       "style-plain",
		Surfaces: []outboundhookwire.Surface{outboundhookwire.SurfaceMessage},
	}})
	if !ok || fallback.purpose != assistantwire.ExtensionPurposePrefix+"style-plain" {
		t.Fatalf("empty StorageKey must fall back to ID, got %+v ok=%v", fallback, ok)
	}
}

// End-to-end P2 regression: in a trimmed build with no static target, a
// renamed installed extension (public ID != storage key) must receive the
// legacy outbound.compose pin in the extension.<storage-key> slot that model
// calls actually use, never in the extension.<new-public-id> slot.
func TestModeBridgeDiscoveredRenamedExtensionSeedsStorageKeySlot(t *testing.T) {
	modeBridgeTargetsMu.Lock()
	saved, hadSaved := modeBridgeTargets[ModeBridgeDomainCompose]
	delete(modeBridgeTargets, ModeBridgeDomainCompose)
	modeBridgeTargetsMu.Unlock()
	t.Cleanup(func() {
		modeBridgeTargetsMu.Lock()
		defer modeBridgeTargetsMu.Unlock()
		if hadSaved {
			modeBridgeTargets[ModeBridgeDomainCompose] = saved
		} else {
			delete(modeBridgeTargets, ModeBridgeDomainCompose)
		}
	})

	kv := newBridgeKV()
	legacy := json.RawMessage(`{"revision":2,"binding":{"provider":"launcher.x","model":"m-x","effort":"high"}}`)
	if err := kv.PutSettingIfUnset(context.Background(), legacyComposeModelKey, legacy); err != nil {
		t.Fatal(err)
	}
	src := &bridgeContributorSource{contributors: []outboundhookwire.Contributor{{
		ID:         "outbound-style-renamed",
		StorageKey: "outbound-style",
		Surfaces:   []outboundhookwire.Surface{outboundhookwire.SurfaceMessage},
	}}}
	sh := newStubHost(t)
	sh.mode = outboundcompose.ModeEnforce
	host := &bridgeHost{stubHost: sh, kv: kv, docMode: outboundcompose.ModeOff}
	comp := New(host, WithHookProviders(src))

	comp.runDomainModeBridge(context.Background(), kv, ModeBridgeDomainCompose)

	wantKey := modeBridgeModelKey(assistantwire.ExtensionPurposePrefix + "outbound-style")
	if got := kv.raw(wantKey); string(got) != string(legacy) {
		t.Fatalf("legacy pin must seed the storage-key slot %s, got %s", wantKey, got)
	}
	wrongKey := modeBridgeModelKey(assistantwire.ExtensionPurposePrefix + "outbound-style-renamed")
	if kv.raw(wrongKey) != nil {
		t.Fatalf("pin must not be written to the new public-id slot %s", wrongKey)
	}
	if kv.raw(modeBridgeSentinelKey(ModeBridgeDomainCompose)) == nil {
		t.Fatal("domain sentinel must be written after storage-key migration")
	}
}

// WithHookProviders must expose the installed contributor list to the bridge.
func TestWithHookProvidersExposesContributorSource(t *testing.T) {
	src := &bridgeContributorSource{contributors: []outboundhookwire.Contributor{{ID: "x", Surfaces: []outboundhookwire.Surface{outboundhookwire.SurfaceMessage}}}}
	comp := New(newStubHost(t), WithHookProviders(src))
	if comp.bridgeContributors == nil {
		t.Fatal("expected contributor source to be retained")
	}
	target, ok := comp.discoverModeBridgeTarget(ModeBridgeDomainCompose)
	if !ok || target.moduleID != "x" {
		t.Fatalf("component discovery = %+v ok=%v", target, ok)
	}
}
