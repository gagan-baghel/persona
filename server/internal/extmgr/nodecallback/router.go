package nodecallback

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"strconv"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/hostmodule"
	"github.com/nwverse/persona/server/internal/rpc"
)

var (
	// ErrBindingIncomplete means host-derived machine, installation, revision, or process run binding is missing.
	ErrBindingIncomplete = errors.New("nodecallback: incomplete host binding")
	// ErrStorageDisabled means the default-off v1 node storage callback switch is off.
	ErrStorageDisabled = errors.New("nodecallback: node storage callbacks are disabled")
)

// Binding carries host-verified identity, lifecycle, lease, and permission state
// for one node callback. All fields are populated by the host, never from guest params.
type Binding struct {
	machineID         string
	extensionID       string
	storageKey        string
	installedAt       time.Time
	effectiveRevision int64
	revisionActive    bool
	enabled           bool
	runsOnMachine     bool
	processRun        string
	leaseKnown        bool
	leaseUntil        time.Time
	leaseExpired      bool
	publicRuntime     bool
	hasStorageGrant   bool
	hubScopeAllowed   func(scope string) bool
	generation        contract.Generation
	invocationID      contract.InvocationID
}

// NewBinding creates a host-verified callback binding. Callers refine optional
// attributes through the value-returning With* methods.
func NewBinding(machineID, extensionID, storageKey string, installedAt time.Time, effectiveRevision int64, revisionActive bool) Binding {
	return Binding{
		machineID:         machineID,
		extensionID:       extensionID,
		storageKey:        storageKey,
		installedAt:       installedAt,
		effectiveRevision: effectiveRevision,
		revisionActive:    revisionActive,
	}
}

// WithEnabled sets whether the extension installation is currently enabled.
func (b Binding) WithEnabled(enabled bool) Binding {
	b.enabled = enabled
	return b
}

// WithRunsOnMachine sets whether the extension is configured and ready to run on this machine.
func (b Binding) WithRunsOnMachine(runsOn bool) Binding {
	b.runsOnMachine = runsOn
	return b
}

// WithProcessRun sets the node host's process-attempt identifier (never guest-supplied).
func (b Binding) WithProcessRun(run string) Binding {
	b.processRun = run
	return b
}

// WithLease records the host-tracked lease deadline for this machine and extension.
func (b Binding) WithLease(until time.Time) Binding {
	b.leaseKnown = true
	b.leaseUntil = until
	return b
}

// WithLeaseExpired marks the host-tracked node lease state as explicitly expired.
func (b Binding) WithLeaseExpired() Binding {
	b.leaseKnown = true
	b.leaseExpired = true
	return b
}

// WithStorageGrant records whether the extension uses the public runtime and holds a storage grant.
func (b Binding) WithStorageGrant(publicRuntime, granted bool) Binding {
	b.publicRuntime = publicRuntime
	b.hasStorageGrant = granted
	return b
}

// WithHubScopeChecker attaches the hub scope predicate evaluated before parameter decoding.
func (b Binding) WithHubScopeChecker(fn func(scope string) bool) Binding {
	b.hubScopeAllowed = fn
	return b
}

// WithGuard records the P3-P1 hostmodule generation and optional invocation ID for guard checks.
func (b Binding) WithGuard(generation contract.Generation, invocation contract.InvocationID) Binding {
	b.generation = generation
	b.invocationID = invocation
	return b
}

// ResolvedCall is the host-bound context passed to a callback executor after
// policy, lifecycle, lease, and scope checks succeed.
type ResolvedCall struct {
	machineID   string
	extensionID string
	storageKey  string
	policy      MethodPolicy
	boundRun    string
	params      json.RawMessage
}

// MachineID returns the authenticated machine ID from the node connection.
func (c ResolvedCall) MachineID() string { return c.machineID }

// ExtensionID returns the verified extension identifier.
func (c ResolvedCall) ExtensionID() string { return c.extensionID }

// StorageKey returns the verified installation storage slot identifier.
func (c ResolvedCall) StorageKey() string { return c.storageKey }

// Method returns the approved RPC method name.
func (c ResolvedCall) Method() string { return c.policy.Method() }

// Policy returns the matched shared MethodPolicy.
func (c ResolvedCall) Policy() MethodPolicy { return c.policy }

// BoundRun returns the host-derived machine-bound storage run token (empty for legacy KB calls).
func (c ResolvedCall) BoundRun() string { return c.boundRun }

// Params returns the normalized raw JSON parameters for execution.
func (c ResolvedCall) Params() json.RawMessage { return c.params }

// MachineBoundRun derives a deterministic, host-bound storage run token from the
// authenticated machine connection, installation slot, installation epoch, active
// revision timestamp, and node host process run. Guest params are never inputs.
func MachineBoundRun(machineID, storageKey string, installedAt time.Time, effectiveRevision int64, processRun string) (string, error) {
	if machineID == "" || storageKey == "" || installedAt.IsZero() || effectiveRevision <= 0 || processRun == "" {
		return "", ErrBindingIncomplete
	}
	h := sha256.New()
	writeLenPrefixed(h, "node-storage-run-v1")
	writeLenPrefixed(h, machineID)
	writeLenPrefixed(h, storageKey)
	writeLenPrefixed(h, strconv.FormatInt(installedAt.UTC().Truncate(time.Microsecond).UnixNano(), 10))
	writeLenPrefixed(h, strconv.FormatInt(effectiveRevision, 10))
	writeLenPrefixed(h, processRun)
	return "node:" + hex.EncodeToString(h.Sum(nil)[:20]), nil
}

func writeLenPrefixed(h hash.Hash, s string) {
	_, _ = h.Write([]byte(strconv.Itoa(len(s))))
	_, _ = h.Write([]byte{':'})
	_, _ = h.Write([]byte(s))
	_, _ = h.Write([]byte{0})
}

// Router applies the shared closed-set callback policy, host lifecycle/lease
// bindings, scope-before-params ordering, and optional hostmodule.Guard fencing.
// Its zero value is valid and leaves non-legacy callbacks disabled by default.
// A Router must not be copied after first use.
type Router struct {
	mu             sync.Mutex
	storageEnabled bool
	guard          *hostmodule.Guard
	now            func() time.Time
	seq            uint64
}

// NewRouter creates a default-off callback router with an optional hostmodule
// guard and clock (nil clock defaults to time.Now).
func NewRouter(guard *hostmodule.Guard, now func() time.Time) *Router {
	return &Router{guard: guard, now: now}
}

// SetStorageEnabled toggles the v1 opt-in NodeSafe storage methods (storage.get,
// storage.list, storage.transaction). Legacy KB methods remain unchanged.
func (r *Router) SetStorageEnabled(enabled bool) {
	r.mu.Lock()
	r.storageEnabled = enabled
	r.mu.Unlock()
}

// StorageEnabled reports whether the v1 opt-in NodeSafe storage methods are enabled.
func (r *Router) StorageEnabled() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.storageEnabled
}

// SetGuard attaches or replaces the optional P3-P1 hostmodule.Guard fence.
func (r *Router) SetGuard(guard *hostmodule.Guard) {
	r.mu.Lock()
	r.guard = guard
	r.mu.Unlock()
}

// CallbackMethods returns the optional PluginNodeStart.CallbackMethods allowlist
// for the current toggle state (nil when off so start wire JSON stays unchanged).
func (r *Router) CallbackMethods() []string {
	if !r.StorageEnabled() {
		return nil
	}
	return OptInStorageMethods()
}

// Route enforces policy, host binding, revision, lease, and scope checks before
// invoking exec. Parameter decoding and validation happen strictly inside exec.
func (r *Router) Route(ctx context.Context, binding Binding, method string, params json.RawMessage, exec func(context.Context, ResolvedCall) (any, error)) (any, error) {
	if ctx == nil || exec == nil {
		return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: method + ": invalid callback invocation"}
	}
	r.mu.Lock()
	storageOn := r.storageEnabled
	guard := r.guard
	clock := r.now
	r.seq++
	seq := r.seq
	r.mu.Unlock()
	if clock == nil {
		clock = time.Now
	}

	// 1. Closed-set NodeSafe policy check (default-off for non-legacy methods).
	policy, ok := AllowedOnNode(method, storageOn)
	if !ok {
		return nil, &rpc.Error{
			Code:    extension.CodeUnknownMethod,
			Message: "unknown method " + method + " (not one a program on a computer may call)",
		}
	}

	denied := func(why string) (any, error) {
		return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: method + ": " + why}
	}

	// 2. Host-bound machine, installation, revision, and selection checks.
	if binding.machineID == "" {
		return denied("not from a computer of this hub")
	}
	if binding.extensionID == "" || !binding.enabled || !binding.revisionActive {
		return denied("no such extension program")
	}
	if !binding.runsOnMachine {
		return denied("the extension is not switched on for this computer")
	}

	// 3. Host-bound lease check.
	now := clock()
	if binding.leaseExpired || (binding.leaseKnown && now.After(binding.leaseUntil)) {
		return denied("lease expired")
	}
	if !policy.LegacyKB() && !binding.leaseKnown {
		return denied("no active host lease")
	}

	// 4. Scope check strictly BEFORE any parameter decoding or validation.
	var boundRun string
	switch policy.Category() {
	case CategoryKB:
		if binding.hubScopeAllowed == nil || !binding.hubScopeAllowed(policy.Scope()) {
			data, _ := json.Marshal(map[string]string{"scope": policy.Scope()})
			return nil, &rpc.Error{
				Code:    extension.CodePermissionDenied,
				Message: method + ": requires " + policy.Scope(),
				Data:    data,
			}
		}
	case CategoryStorage:
		if !binding.publicRuntime || !binding.hasStorageGrant {
			return denied("requires " + policy.Scope())
		}
		var err error
		boundRun, err = MachineBoundRun(binding.machineID, binding.storageKey, binding.installedAt, binding.effectiveRevision, binding.processRun)
		if err != nil {
			return denied("host process run binding required")
		}
	default:
		return denied("unsupported callback category")
	}

	// Normalize empty params only after policy, lifecycle, lease, and scope checks pass.
	normalized := params
	if len(normalized) == 0 {
		normalized = json.RawMessage(`{}`)
	}
	resolved := ResolvedCall{
		machineID:   binding.machineID,
		extensionID: binding.extensionID,
		storageKey:  binding.storageKey,
		policy:      policy,
		boundRun:    boundRun,
		params:      normalized,
	}

	if guard == nil {
		return exec(ctx, resolved)
	}

	invID := binding.invocationID
	if invID == "" {
		invID = contract.InvocationID("node-" + strconv.FormatUint(seq, 10))
	}
	invCtx, err := contract.NewContext(
		contract.ModuleExtensionID(binding.extensionID),
		invID,
		contract.Method(policy.Method()),
		binding.generation,
		policy.Permission(),
	)
	if err != nil {
		return denied("invalid host module context")
	}

	var out any
	var execErr error
	guardErr := guard.Invoke(ctx, invCtx, func(callCtx context.Context) error {
		out, execErr = exec(callCtx, resolved)
		return nil
	})
	if guardErr != nil {
		return denied(guardErr.Error())
	}
	return out, execErr
}
