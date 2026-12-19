// mode_bridge.go implements the per-domain, idempotent compatibility bridge for
// the PR-4c main-route cutover (#34534).
//
// Before the cutover both outbound domains ran on the Core LLM engine bound to
// the single model purpose "outbound.compose" (which inherits the "kb" root).
// After the cutover the production enforce route calls the bundled style and
// document-brief extensions, whose authenticated model purposes are registered
// by the composition root (see RegisterModeBridgeTarget). Each also inherits
// "kb". Users who never overrode the legacy purpose therefore keep working
// through the shared kb root with no migration. Users who pinned an explicit
// provider/model/effort on "outbound.compose" would otherwise lose that pin
// silently; this bridge seeds each active domain's extension slot from the
// legacy record.
//
// The two domains are migrated independently. A single global marker used to
// lock both domains after the first one ran, so enabling the second domain
// later never migrated it; the per-domain sentinel keys and per-domain in-memory
// completion markers below fix that.
//
// Safety invariants:
//   - The mode keys themselves are unchanged and keep their existing dual-read
//     resolution (saved setting over manager.json/hello fallback). The bridge
//     only reads the effective modes to decide whether a domain is active; an
//     off domain writes nothing and is not marked complete, so a later switch
//     to shadow/enforce migrates it.
//   - A durable per-domain sentinel makes each domain run at most once per hub.
//     A second run is a strict no-op, so a later user change (including editing
//     or deleting the seeded extension slot) is never overwritten.
//   - Every model seed uses PutSettingIfUnset (INSERT ... ON CONFLICT DO NOTHING),
//     so even a concurrent run or a slot the user already created wins.
//   - Read/apply failures do not set the completion marker or the sentinel, so a
//     later call retries. The bridge is best-effort and never blocks or changes
//     the compose result: any store fault is logged with a fixed classification
//     and the route still fails open to the deterministic baseline.

package outboundcomposeadapt

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
)

// modeBridgeTimeout bounds the per-domain settings reads/writes so a slow store
// cannot eat the compose deadline.
const modeBridgeTimeout = 5 * time.Second

const (
	// legacyComposeModelKey is the pre-cutover shared model purpose record.
	legacyComposeModelKey = "model_config.outbound.compose"
)

// Neutral domain keys the bridge migrates. Core knows only these generic
// surfaces; the composition root maps each to an optional extension purpose.
const (
	ModeBridgeDomainCompose = "compose"
	ModeBridgeDomainDoc     = "doc"
)

// modeBridgeSentinelKey returns the durable per-domain migration marker. It is a
// plain migration marker in persona_settings, not a product setting. The legacy
// single global marker "migration.outbound_route_bridge.v1" is intentionally not
// consulted: it could have been written after only one domain was active and
// would permanently skip the other domain. Per-domain markers re-run the
// idempotent seeds for every domain that still needs one.
func modeBridgeSentinelKey(domain string) string {
	return "migration.outbound_route_bridge." + domain + ".v1"
}

// modeBridgeModelKey builds the model_config setting key for an authenticated
// extension model purpose.
func modeBridgeModelKey(modelPurpose string) string {
	return "model_config." + modelPurpose
}

// modeBridgeKV is the durable conditional-write capability the bridge needs.
// *db.DB implements it; the assistant platform.Store interface alone only
// offers unconditional PutSetting, which the bridge must not use for seeds.
type modeBridgeKV interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSettingIfUnset(ctx context.Context, key string, value any) error
}

// modeBridgePort is the stable seam name the composition root fills. It is the
// call string the composition-root switch test matches.
const modeBridgePort = "outboundcomposeadapt.RegisterModeBridgeTarget"

// modeBridgeTarget is one neutral domain's registration. moduleID is the runtime
// switch id of the optional module that owns the target; purpose is the
// authenticated extension model purpose the bridge seeds.
type modeBridgeTarget struct {
	moduleID string
	purpose  string
}

// modeBridgeTargetRegistry maps a neutral domain to the target that owns it. It
// is populated only by the composition root; Core never names an optional module
// id. A core-only build leaves it empty, so every domain is skipped and the
// bridge is a natural no-op.
var (
	modeBridgeTargetsMu sync.RWMutex
	modeBridgeTargets   = map[string]modeBridgeTarget{}
)

// RegisterModeBridgeTarget registers the extension model purpose for a neutral
// outbound domain. moduleID is the composition-root module id used by the
// runtime switch; modelPurpose is the authenticated extension model purpose.
// It is intended for composition-root init functions and is safe to call
// before the hub serves traffic. It also records a moduleswitch seam so the
// composition-root switch gate sees the registration follow the module switch.
func RegisterModeBridgeTarget(moduleID, domain, modelPurpose string) {
	moduleID = strings.TrimSpace(moduleID)
	domain = strings.TrimSpace(domain)
	modelPurpose = strings.TrimSpace(modelPurpose)
	if moduleID == "" || domain == "" || modelPurpose == "" {
		return
	}
	modeBridgeTargetsMu.Lock()
	modeBridgeTargets[domain] = modeBridgeTarget{moduleID: moduleID, purpose: modelPurpose}
	modeBridgeTargetsMu.Unlock()

	moduleswitch.Provided(modeBridgePort, moduleID, func(s moduleswitch.Set) bool {
		return s.On(moduleID)
	})
}

func modeBridgeTargetFor(domain string) (modeBridgeTarget, bool) {
	modeBridgeTargetsMu.RLock()
	defer modeBridgeTargetsMu.RUnlock()
	target, ok := modeBridgeTargets[domain]
	return target, ok
}

// modeBridgeContributorSource is the optional installed-extension list the
// extension manager implements. It lets the bridge find a domain owner
// generically from manifest-declared surfaces when the composition root's
// static RegisterModeBridgeTarget call is compiled out (persona_core_only /
// individually trimmed builds) but the same extension is installed separately.
type modeBridgeContributorSource interface {
	OutboundContributors() []outboundhookwire.Contributor
}

// modeBridgeSurfaceForDomain maps a neutral bridge domain to the manifest
// outbound surface that owns it.
func modeBridgeSurfaceForDomain(domain string) (outboundhookwire.Surface, bool) {
	switch domain {
	case ModeBridgeDomainCompose:
		return outboundhookwire.SurfaceMessage, true
	case ModeBridgeDomainDoc:
		return outboundhookwire.SurfaceDocument, true
	default:
		return "", false
	}
}

// modeBridgeDiscoveredTarget picks the first installed contributor declaring
// the domain's surface. Contributors are sorted by id, so the choice is
// deterministic. The purpose uses the stable StorageKey (falling back to the
// public ID), matching ModelExtension.StorageKey/model.complete; moduleID keeps
// the public id the runtime switch is keyed by. No module id is hardcoded.
func modeBridgeDiscoveredTarget(domain string, contributors []outboundhookwire.Contributor) (modeBridgeTarget, bool) {
	want, ok := modeBridgeSurfaceForDomain(domain)
	if !ok {
		return modeBridgeTarget{}, false
	}
	for _, contributor := range contributors {
		id := strings.TrimSpace(string(contributor.ID))
		if id == "" {
			continue
		}
		storageKey := strings.TrimSpace(string(contributor.StorageKey))
		if storageKey == "" {
			storageKey = id
		}
		for _, surface := range contributor.Surfaces {
			if surface == want {
				return modeBridgeTarget{
					moduleID: id,
					purpose:  assistantwire.ExtensionPurposePrefix + storageKey,
				}, true
			}
		}
	}
	return modeBridgeTarget{}, false
}

// discoverModeBridgeTarget resolves a target through the wired installed
// extension list. It is the generic fallback behind the static registry.
func (c *Component) discoverModeBridgeTarget(domain string) (modeBridgeTarget, bool) {
	if c == nil || c.bridgeContributors == nil {
		return modeBridgeTarget{}, false
	}
	return modeBridgeDiscoveredTarget(domain, c.bridgeContributors.OutboundContributors())
}

// moduleEnabled reports whether the registered target's module is runtime-on.
// The component is wired with the manager's effective switch predicate
// (moduleswitch.Set.On, read live so a hot toggle is observed). A component
// without one (tests, embeddings) defaults to enabled, preserving the historical
// behavior for hosts that do not supply a switch.
func (c *Component) moduleEnabled(moduleID string) bool {
	if c == nil || c.moduleOn == nil {
		return true
	}
	return c.moduleOn(moduleID)
}

// WithModuleSwitchOn supplies the manager's effective runtime module switch
// predicate (the moduleswitch.Set.On function). It is read on every bridge run,
// so a runtime switch-off/re-enable is observed without rebuilding the component.
func WithModuleSwitchOn(on func(moduleID string) bool) ComponentOption {
	return func(c *Component) {
		if on != nil {
			c.moduleOn = on
		}
	}
}

// modeBridgeDomainSnapshot is the pure input to one domain's planner. All fields
// are value data so the decision logic is fully unit-testable without a DB.
type modeBridgeDomainSnapshot struct {
	// Domain is the neutral domain key (compose | doc).
	Domain string
	// Mode is the already-resolved effective mode (off | shadow | enforce).
	Mode string
	// TargetKey is the extension model_config slot key for this domain.
	TargetKey string
	// SentinelKey is the per-domain durable marker key.
	SentinelKey string
	// Sentinel reports whether that marker is already stored.
	Sentinel bool
	// LegacyRaw is the raw model_config.outbound.compose JSON record.
	LegacyRaw json.RawMessage
	// TargetExists reports whether the extension slot key is already set.
	TargetExists bool
}

// modeBridgeOp is one idempotent key/value write. Seeds carry the raw legacy
// model record; the sentinel carries true.
type modeBridgeOp struct {
	Key   string
	Value any
}

// legacyBindingProbe reads only the explicit binding fields needed to decide
// whether the legacy purpose had a non-inherited model pin. Effort-only pins
// count as explicit because they change model behavior even without a provider
// or model override.
type legacyBindingProbe struct {
	Binding struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Effort   string `json:"effort"`
	} `json:"binding"`
}

// planModeBridgeDomain returns the ordered writes for one domain. It is a pure
// function: no I/O, no clock, no logging. A present sentinel, an inactive (off)
// domain or an unregistered target yields zero operations, so the default off
// installation writes nothing.
func planModeBridgeDomain(s modeBridgeDomainSnapshot) []modeBridgeOp {
	if s.Sentinel || s.TargetKey == "" || !modeBridgeActive(s.Mode) {
		return nil
	}

	var ops []modeBridgeOp

	// Only a genuinely explicit legacy pin needs copying. An empty binding means
	// the legacy purpose inherited kb, and the extension purpose inherits the
	// same kb root, so there is nothing to seed.
	if legacyHasExplicitBinding(s.LegacyRaw) && !s.TargetExists {
		// Copy the verbatim record (revision and all binding fields survive)
		// into the extension slot. PutSettingIfUnset protects a slot the user
		// already configured.
		ops = append(ops, modeBridgeOp{Key: s.TargetKey, Value: json.RawMessage(s.LegacyRaw)})
	}

	// The sentinel is written last by the applier ordering (ops are applied in
	// order); seeds precede it so a crash between them simply retries idempotently.
	ops = append(ops, modeBridgeOp{Key: s.SentinelKey, Value: true})
	return ops
}

// modeBridgeActive reports whether a resolved mode participates in the new
// route. Shadow and enforce both matter because shadow users also exercise the
// extension provider; off (and any invalid/empty value) does not.
func modeBridgeActive(mode string) bool {
	m := outboundcompose.ResolveMode(strPtr(mode), "")
	return m == outboundcompose.ModeShadow || m == outboundcompose.ModeEnforce
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func legacyHasExplicitBinding(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var probe legacyBindingProbe
	if err := json.Unmarshal(raw, &probe); err != nil {
		return false
	}
	b := probe.Binding
	return strings.TrimSpace(b.Provider) != "" ||
		strings.TrimSpace(b.Model) != "" ||
		strings.TrimSpace(b.Effort) != ""
}

// applyModeBridgeDomain executes the planned operations against kv. Every write
// is conditional (PutSettingIfUnset); it returns on the first store error so the
// caller can retry on a later run without having advanced the sentinel.
func applyModeBridgeDomain(ctx context.Context, kv modeBridgeKV, s modeBridgeDomainSnapshot) (int, error) {
	if kv == nil {
		return 0, nil
	}
	ops := planModeBridgeDomain(s)
	applied := 0
	for _, op := range ops {
		if err := kv.PutSettingIfUnset(ctx, op.Key, op.Value); err != nil {
			return applied, err
		}
		applied++
	}
	return applied, nil
}

// modeBridgeState serializes the in-process per-domain trigger. The durable
// per-domain sentinel is the cross-process and restart guard; this map only
// avoids redundant reads/writes on every compose call within one process. Unlike
// sync.Once it is not consumed by a failed or off-domain attempt, so a transient
// store error or a later off->enforce switch retries naturally.
type modeBridgeState struct {
	mu   sync.Mutex
	done map[string]bool
}

func (s *modeBridgeState) completed(domain string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done != nil && s.done[domain]
}

func (s *modeBridgeState) markCompleted(domain string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		s.done = make(map[string]bool)
	}
	s.done[domain] = true
}

// runModeBridge performs the best-effort per-domain bridge for this Component.
// It never returns an error to the caller and never affects the compose result:
// failures are logged as a fixed classification only.
func (c *Component) runModeBridge(ctx context.Context) {
	if c == nil || c.host == nil {
		return
	}
	store := c.host.Store()
	kv, ok := store.(modeBridgeKV)
	if !ok || kv == nil {
		// Test stores and core-only embeddings without conditional writes: do
		// not risk an unconditional overwrite. Production *db.DB satisfies it.
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for _, domain := range []string{ModeBridgeDomainCompose, ModeBridgeDomainDoc} {
		c.runDomainModeBridge(ctx, kv, domain)
	}
}

// runDomainModeBridge migrates one neutral domain. It is separated so tests can
// exercise read/apply/retry semantics per domain without a full compose call.
func (c *Component) runDomainModeBridge(parent context.Context, kv modeBridgeKV, domain string) {
	if c == nil || kv == nil || c.bridge.completed(domain) {
		return
	}
	target, registered := modeBridgeTargetFor(domain)
	if !registered || strings.TrimSpace(target.purpose) == "" {
		// Trimmed/core-only builds compile out the builtin registration.
		// Recover the owner generically from the installed extension list and
		// its manifest-declared surface instead of skipping the migration.
		target, registered = c.discoverModeBridgeTarget(domain)
	}
	if !registered || strings.TrimSpace(target.purpose) == "" {
		// No extension target in this build (e.g. persona_core_only with no
		// outbound extension installed). Do not mark completion: registration
		// is process-static today, but leaving it open keeps the seam honest
		// and costs nothing without a target.
		return
	}
	// A runtime-switched-off owner module is treated as absent: read/write neither
	// its model slot nor its sentinel. Do not mark completion, so re-enabling the
	// module later migrates it normally. The predicate is read live per run.
	if !c.moduleEnabled(target.moduleID) {
		return
	}
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, modeBridgeTimeout)
	defer cancel()

	mode := c.bridgeDomainMode(ctx, domain)
	if !modeBridgeActive(mode.String()) {
		// Off/invalid: not complete, so a later switch to shadow/enforce runs.
		return
	}

	sentinelKey := modeBridgeSentinelKey(domain)
	targetKey := modeBridgeModelKey(target.purpose)

	var sentinel bool
	if found, err := kv.Setting(ctx, sentinelKey, &sentinel); err != nil {
		c.logHookClassification("mode_bridge", "sentinel_read_failed")
		return
	} else if found && sentinel {
		c.bridge.markCompleted(domain)
		return
	}

	snap := modeBridgeDomainSnapshot{
		Domain:      domain,
		Mode:        mode.String(),
		TargetKey:   targetKey,
		SentinelKey: sentinelKey,
		Sentinel:    sentinel,
	}
	if raw, found, err := readRawSetting(ctx, kv, legacyComposeModelKey); err != nil {
		c.logHookClassification("mode_bridge", "legacy_model_read_failed")
		return
	} else if found {
		snap.LegacyRaw = raw
	}
	if raw, found, err := readRawSetting(ctx, kv, targetKey); err != nil {
		c.logHookClassification("mode_bridge", "target_slot_read_failed")
		return
	} else {
		snap.TargetExists = found && len(raw) > 0
	}

	if _, err := applyModeBridgeDomain(ctx, kv, snap); err != nil {
		c.logHookClassification("mode_bridge", "apply_failed")
		return
	}
	// The domain migrated or was confirmed to have no explicit pin; avoid
	// repeating its IO for the rest of this process.
	c.bridge.markCompleted(domain)
}

// bridgeDomainMode resolves the effective mode for one neutral domain.
func (c *Component) bridgeDomainMode(ctx context.Context, domain string) outboundcompose.Mode {
	switch domain {
	case ModeBridgeDomainDoc:
		return c.docBriefMode(ctx)
	default:
		return c.host.ComposeMode(ctx)
	}
}

// readRawSetting reads one setting as raw JSON. A missing key returns
// found=false with no error.
func readRawSetting(ctx context.Context, kv modeBridgeKV, key string) (json.RawMessage, bool, error) {
	var raw json.RawMessage
	found, err := kv.Setting(ctx, key, &raw)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}
	// Some stores may hand back a quoted JSON string; Normalize via the
	// RawMessage unmarshal path already yields the raw value. Trim whitespace.
	return raw, true, nil
}
