package xcall

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	hostcontract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	hostguard "github.com/nwverse/persona/server/internal/extmgr/hostmodule"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type routerConfig struct {
	audit          hostguard.Audit
	hostMaxTimeout time.Duration
	maxDepth       int
}

// Option customizes a Router at construction time.
type Option func(*routerConfig)

// WithAudit attaches a hostmodule admission audit sink to the router's internal guard.
func WithAudit(audit hostguard.Audit) Option {
	return func(cfg *routerConfig) { cfg.audit = audit }
}

// WithHostTimeoutCap bounds the host-enforced per-call deadline ceiling.
// Values above XCallMaxHostTimeout are clamped to XCallMaxHostTimeout.
func WithHostTimeoutCap(cap time.Duration) Option {
	return func(cfg *routerConfig) {
		if cap <= 0 {
			return
		}
		if cap > extwire.XCallMaxHostTimeout {
			cap = extwire.XCallMaxHostTimeout
		}
		cfg.hostMaxTimeout = cap
	}
}

// WithMaxDepth overrides the maximum call chain depth within [1, XCallMaxDepth].
func WithMaxDepth(depth int) Option {
	return func(cfg *routerConfig) {
		if depth < 1 {
			return
		}
		if depth > extwire.XCallMaxDepth {
			depth = extwire.XCallMaxDepth
		}
		cfg.maxDepth = depth
	}
}

type callStackKey struct{}

type callStack struct {
	extensions []wireids.ExtensionID
	current    wireids.ExtensionID
	depth      int
}

const (
	// maxInflightCalls bounds the host-side table of dispatched calls whose
	// call chain may be continued by a nested xcall.invoke.
	maxInflightCalls = 4096
	// callTokenBytes is the entropy of one host-issued opaque call token.
	callTokenBytes = 18
)

// inflightCall records one dispatched call so a nested xcall.invoke from its
// target inherits the real chain and parent deadline instead of restarting at
// depth 1 across the process boundary.
type inflightCall struct {
	target     wireids.ExtensionID
	generation Generation
	run        string
	frames     []wireids.ExtensionID
	depth      int
	deadline   time.Time
}

func (c *inflightCall) snapshot() *inflightCall {
	return &inflightCall{
		target:     c.target,
		generation: c.generation,
		run:        c.run,
		frames:     append([]wireids.ExtensionID(nil), c.frames...),
		depth:      c.depth,
		deadline:   c.deadline,
	}
}

// inflightTable is a bounded, mutex-guarded table of host-issued call tokens.
type inflightTable struct {
	mu    sync.Mutex
	calls map[CallToken]*inflightCall
}

func newInflightTable() *inflightTable {
	return &inflightTable{calls: make(map[CallToken]*inflightCall)}
}

func mintCallToken() (CallToken, error) {
	var raw [callTokenBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return CallToken(base64.RawURLEncoding.EncodeToString(raw[:])), nil
}

func (t *inflightTable) begin(target wireids.ExtensionID, generation Generation, frames []wireids.ExtensionID, depth int, deadline time.Time) (CallToken, error) {
	if t == nil {
		return "", ErrTargetUnavailable
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.calls == nil {
		t.calls = make(map[CallToken]*inflightCall)
	}
	if len(t.calls) >= maxInflightCalls {
		return "", ErrTargetUnavailable
	}
	token, err := mintCallToken()
	if err != nil {
		return "", err
	}
	t.calls[token] = &inflightCall{
		target:     target,
		generation: generation,
		frames:     append([]wireids.ExtensionID(nil), frames...),
		depth:      depth,
		deadline:   deadline,
	}
	return token, nil
}

func (t *inflightTable) end(token CallToken) {
	if t == nil || token == "" {
		return
	}
	t.mu.Lock()
	delete(t.calls, token)
	t.mu.Unlock()
}

func (t *inflightTable) clear() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.calls = make(map[CallToken]*inflightCall)
	t.mu.Unlock()
}

func (t *inflightTable) dropTarget(target wireids.ExtensionID) {
	if t == nil {
		return
	}
	t.mu.Lock()
	for token, call := range t.calls {
		if call.target == target {
			delete(t.calls, token)
		}
	}
	t.mu.Unlock()
}

// resolve validates an explicit call_token against the authenticated caller and
// binds its generation and run on first use.
func (t *inflightTable) resolve(token CallToken, caller CallerContext) (*inflightCall, error) {
	if t == nil {
		return nil, ErrCallTokenInvalid
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	call := t.calls[token]
	if call == nil {
		return nil, ErrCallTokenInvalid
	}
	if call.target != caller.extension {
		return nil, ErrCallTokenInvalid
	}
	if call.generation != 0 && call.generation != caller.generation {
		return nil, ErrCallTokenInvalid
	}
	if call.run != "" && call.run != caller.run {
		return nil, ErrCallTokenInvalid
	}
	if call.run == "" {
		call.run = caller.run
	}
	if call.generation == 0 {
		call.generation = caller.generation
	}
	return call.snapshot(), nil
}

// sole returns the caller's only active incoming dispatch, nil when there is
// none, and ErrCallTokenRequired when more than one is in flight.
func (t *inflightTable) sole(caller CallerContext) (*inflightCall, error) {
	if t == nil {
		return nil, nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var found *inflightCall
	for _, call := range t.calls {
		if call.target != caller.extension {
			continue
		}
		if call.generation != 0 && call.generation != caller.generation {
			continue
		}
		if call.run != "" && call.run != caller.run {
			continue
		}
		if found != nil {
			return nil, ErrCallTokenRequired
		}
		found = call
	}
	if found == nil {
		return nil, nil
	}
	if found.run == "" {
		found.run = caller.run
	}
	if found.generation == 0 {
		found.generation = caller.generation
	}
	return found.snapshot(), nil
}

type registeredCaller struct {
	extension  wireids.ExtensionID
	version    string
	runtime    RuntimeKind
	run        string
	generation Generation
	depends    map[wireids.ExtensionID]versionMatcher
}

type registeredTarget struct {
	extension        wireids.ExtensionID
	extensionVersion string
	generation       hostcontract.Generation
	services         map[ServiceName]*compiledService
	dispatcher       Dispatcher
}

// Router admits, authenticates, schema-validates and generation-fences
// cross-extension JSON-RPC calls. Its zero value and NewRouter start disabled.
// A Router starts no background goroutines, opens no storage, and never
// automatically retries dispatched requests.
type Router struct {
	mu             sync.RWMutex
	enabled        bool
	hostMaxTimeout time.Duration
	maxDepth       int
	guard          *hostguard.Guard
	callerSeq      uint64
	callers        map[wireids.ExtensionID]*registeredCaller
	targets        map[wireids.ExtensionID]*registeredTarget
	inflight       *inflightTable
	invocationSeq  atomic.Uint64
}

// NewRouter creates a disabled cross-extension RPC router.
func NewRouter(opts ...Option) *Router {
	cfg := routerConfig{
		hostMaxTimeout: extwire.XCallDefaultHostTimeout,
		maxDepth:       extwire.XCallMaxDepth,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &Router{
		hostMaxTimeout: cfg.hostMaxTimeout,
		maxDepth:       cfg.maxDepth,
		guard:          hostguard.NewGuard(cfg.audit),
		callers:        make(map[wireids.ExtensionID]*registeredCaller),
		targets:        make(map[wireids.ExtensionID]*registeredTarget),
		inflight:       newInflightTable(),
	}
}

// SetEnabled turns cross-extension RPC routing on or off.
// Disabling immediately cancels every in-flight call and withdraws active targets.
func (r *Router) SetEnabled(enabled bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	if r.guard == nil {
		r.guard = hostguard.NewGuard(nil)
	}
	if r.inflight == nil {
		r.inflight = newInflightTable()
	}
	if r.hostMaxTimeout <= 0 {
		r.hostMaxTimeout = extwire.XCallDefaultHostTimeout
	}
	if r.maxDepth <= 0 || r.maxDepth > extwire.XCallMaxDepth {
		r.maxDepth = extwire.XCallMaxDepth
	}
	r.enabled = enabled
	if !enabled {
		r.targets = make(map[wireids.ExtensionID]*registeredTarget)
		r.callers = make(map[wireids.ExtensionID]*registeredCaller)
	}
	inflight := r.inflight
	guard := r.guard
	r.mu.Unlock()
	if !enabled {
		inflight.clear()
	}
	guard.SetEnabled(enabled)
}

// Enabled reports whether cross-extension RPC routing is currently enabled.
func (r *Router) Enabled() bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.enabled
}

// RegisterCaller registers or updates an authenticated hub-hosted caller extension
// and its declared dependency constraints. Node callers are explicitly refused in v1.
func (r *Router) RegisterCaller(decl CallerDeclaration) (Generation, error) {
	if r == nil {
		return 0, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	if decl.Runtime == extwire.XCallRuntimeNode {
		return 0, newCallError(extwire.XCallErrNodeCallerRefused, ErrNodeCallerRefused, "node callers are refused in v1", false, nil)
	}
	if decl.Runtime != extwire.XCallRuntimeHub {
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "caller runtime must be hub", false, nil)
	}
	if !hostcontract.ModuleExtensionID(decl.Extension).Valid() {
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid caller extension ID", false, nil)
	}
	if decl.Version != "" {
		if _, err := extension.ParseVersion(decl.Version); err != nil {
			return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid caller version", false, err)
		}
	}
	if len(decl.Run) > maxRunLength {
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "caller run identifier exceeds limit", false, nil)
	}
	deps := make(map[wireids.ExtensionID]versionMatcher, len(decl.Depends))
	for _, dep := range decl.Depends {
		if !hostcontract.ModuleExtensionID(dep.Target).Valid() || dep.Target == decl.Extension {
			return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid caller dependency target", false, nil)
		}
		if _, dup := deps[dep.Target]; dup {
			return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "duplicate caller dependency target", false, nil)
		}
		matcher, err := parseVersionConstraint(dep.VersionRange)
		if err != nil {
			return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid dependency version_range", false, err)
		}
		deps[dep.Target] = matcher
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.enabled {
		return 0, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	r.callerSeq++
	gen := Generation(r.callerSeq)
	if r.callers == nil {
		r.callers = make(map[wireids.ExtensionID]*registeredCaller)
	}
	r.callers[decl.Extension] = &registeredCaller{
		extension:  decl.Extension,
		version:    decl.Version,
		runtime:    decl.Runtime,
		run:        decl.Run,
		generation: gen,
		depends:    deps,
	}
	return gen, nil
}

// UnregisterCaller removes a caller extension from active routing.
func (r *Router) UnregisterCaller(extensionID wireids.ExtensionID) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.callers, extensionID)
	r.mu.Unlock()
}

// RegisterTarget activates or upgrades a target extension with one declared service.
// Replacing an existing target mints a new hostmodule generation and immediately
// cancels in-flight calls targeting the previous generation.
func (r *Router) RegisterTarget(decl ServiceDeclaration, dispatcher Dispatcher) (Generation, error) {
	return r.RegisterTargetServices(decl.Extension, decl.ExtensionVersion, []ServiceDeclaration{decl}, dispatcher)
}

// RegisterTargetServices activates or upgrades a target extension with a bounded set of services.
func (r *Router) RegisterTargetServices(extensionID wireids.ExtensionID, extensionVersion string, decls []ServiceDeclaration, dispatcher Dispatcher) (Generation, error) {
	if r == nil {
		return 0, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	if dispatcher == nil {
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "target dispatcher is required", false, nil)
	}
	if !hostcontract.ModuleExtensionID(extensionID).Valid() {
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid target extension ID", false, nil)
	}
	if _, err := extension.ParseVersion(extensionVersion); err != nil {
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid target extension version", false, err)
	}
	if len(decls) == 0 || len(decls) > extwire.XCallMaxServicesPerTarget {
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "target must declare between 1 and 64 services", false, nil)
	}
	services := make(map[ServiceName]*compiledService, len(decls))
	perms := make([]hostcontract.Permission, 0, len(decls))
	for _, decl := range decls {
		if decl.Extension != extensionID || decl.ExtensionVersion != extensionVersion {
			return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "service declaration does not match target extension identity", false, nil)
		}
		compiled, err := compileServiceDeclaration(decl)
		if err != nil {
			return 0, err
		}
		if _, dup := services[compiled.name]; dup {
			return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "duplicate service name on target", false, nil)
		}
		services[compiled.name] = compiled
		perms = append(perms, servicePermission(compiled.name))
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.enabled || r.guard == nil {
		return 0, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	gen, err := r.guard.Enable(hostcontract.ModuleExtensionID(extensionID), perms...)
	if err != nil {
		if errors.Is(err, hostguard.ErrDisabled) {
			return 0, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, err)
		}
		return 0, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "failed to activate target generation", false, err)
	}
	if r.targets == nil {
		r.targets = make(map[wireids.ExtensionID]*registeredTarget)
	}
	// A new generation retires every call chain bound to the previous one.
	if r.inflight != nil {
		r.inflight.dropTarget(extensionID)
	}
	r.targets[extensionID] = &registeredTarget{
		extension:        extensionID,
		extensionVersion: extensionVersion,
		generation:       gen,
		services:         services,
		dispatcher:       dispatcher,
	}
	return Generation(gen), nil
}

// DisableTarget withdraws a target extension immediately, canceling all in-flight calls
// and rejecting new calls until a fresh generation is registered.
func (r *Router) DisableTarget(extensionID wireids.ExtensionID) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.targets, extensionID)
	if r.inflight != nil {
		r.inflight.dropTarget(extensionID)
	}
	guard := r.guard
	r.mu.Unlock()
	if guard != nil {
		guard.Disable(hostcontract.ModuleExtensionID(extensionID))
	}
}

// InvokeRaw strictly decodes caller JSON params (rejecting unknown or spoofed caller fields)
// and dispatches the call using only the host-attested CallerContext.
func (r *Router) InvokeRaw(ctx context.Context, caller CallerContext, rawParams json.RawMessage) (InvokeResult, error) {
	if r == nil || !r.Enabled() {
		return InvokeResult{}, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	if caller.runtime == extwire.XCallRuntimeNode {
		return InvokeResult{}, newCallError(extwire.XCallErrNodeCallerRefused, ErrNodeCallerRefused, "node callers are refused in v1", false, nil)
	}
	req, err := decodeInvokeEnvelope(rawParams)
	if err != nil {
		return InvokeResult{}, err
	}
	return r.Invoke(ctx, caller, req)
}

// Invoke authenticates, validates, bounds, fences and executes one cross-extension JSON-RPC call.
// Requests are executed at most once and never automatically retried.
func (r *Router) Invoke(ctx context.Context, caller CallerContext, req InvokeParams) (InvokeResult, error) {
	if ctx == nil {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "context is required", false, nil)
	}
	if r == nil {
		return InvokeResult{}, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	if !r.Enabled() {
		return InvokeResult{}, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	if caller.runtime == extwire.XCallRuntimeNode {
		return InvokeResult{}, newCallError(extwire.XCallErrNodeCallerRefused, ErrNodeCallerRefused, "node callers are refused in v1", false, nil)
	}
	if caller.runtime != extwire.XCallRuntimeHub {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "caller runtime must be hub", false, nil)
	}
	if !hostcontract.ModuleExtensionID(caller.extension).Valid() || !caller.generation.Valid() {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid host caller identity", false, nil)
	}
	if !hostcontract.ModuleExtensionID(req.Target).Valid() || !req.Service.Valid() || !req.Method.Valid() {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid target, service or method", false, nil)
	}
	if req.TimeoutMS < 0 {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "timeout_ms must be non-negative", false, nil)
	}
	if req.CallToken != "" && !req.CallToken.Valid() {
		return InvokeResult{}, newCallError(extwire.XCallErrCallTokenInvalid, ErrCallTokenInvalid, "invalid call_token", false, nil)
	}
	serviceConstraint, err := parseVersionConstraint(req.Version)
	if err != nil {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid service version constraint", false, err)
	}

	invocationID := req.InvocationID
	if invocationID == "" {
		invocationID = InvocationID("xcall-" + strconv.FormatUint(r.invocationSeq.Add(1), 10))
	} else if !invocationID.Valid() {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid invocation_id", false, nil)
	}

	r.mu.RLock()
	if !r.enabled || r.guard == nil {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrDisabled, ErrDisabled, "cross-extension RPC is disabled", false, nil)
	}
	hostCap := r.hostMaxTimeout
	if hostCap <= 0 || hostCap > extwire.XCallMaxHostTimeout {
		hostCap = extwire.XCallDefaultHostTimeout
	}
	maxDepth := r.maxDepth
	if maxDepth <= 0 || maxDepth > extwire.XCallMaxDepth {
		maxDepth = extwire.XCallMaxDepth
	}
	guard := r.guard

	regCaller := r.callers[caller.extension]
	if regCaller == nil || regCaller.runtime != extwire.XCallRuntimeHub {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrCallerNotAllowed, ErrCallerNotAllowed, "caller extension is not registered for hub xcall", false, nil)
	}
	if regCaller.generation != caller.generation || (regCaller.run != "" && regCaller.run != caller.run) {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrTargetFenced, ErrTargetFenced, "caller generation or run is stale", false, nil)
	}

	// Carry the real call chain across the extension process boundary. An
	// explicit call_token is validated against the authenticated caller; a
	// missing token is accepted only when the caller has exactly one in-flight
	// dispatch, so an extension cannot reset depth by omitting it. This runs
	// before dependency checks so a self-call is always a cycle, not a
	// dependency error.
	var inherited *inflightCall
	inflight := r.inflight
	_, hasStack := ctx.Value(callStackKey{}).(callStack)
	if req.CallToken != "" {
		inherited, err = inflight.resolve(req.CallToken, caller)
		if err != nil {
			r.mu.RUnlock()
			return InvokeResult{}, newCallError(extwire.XCallErrCallTokenInvalid, ErrCallTokenInvalid, "call_token is not an active host-issued call for this caller", false, err)
		}
	} else if !hasStack {
		inherited, err = inflight.sole(caller)
		if err != nil {
			r.mu.RUnlock()
			if errors.Is(err, ErrCallTokenRequired) {
				return InvokeResult{}, newCallError(extwire.XCallErrCallTokenRequired, ErrCallTokenRequired, "call_token is required: caller has multiple in-flight calls", false, err)
			}
			return InvokeResult{}, newCallError(extwire.XCallErrCallTokenInvalid, ErrCallTokenInvalid, "call_token is not an active host-issued call for this caller", false, err)
		}
	}
	stackCtx := ctx
	if inherited != nil {
		stackCtx = context.WithValue(ctx, callStackKey{}, callStack{
			extensions: inherited.frames,
			current:    inherited.frames[len(inherited.frames)-1],
			depth:      inherited.depth,
		})
	}
	activeChain, nextDepth, stackErr := nextCallStack(stackCtx, caller.extension, req.Target, maxDepth)
	if stackErr != nil {
		r.mu.RUnlock()
		return InvokeResult{}, stackErr
	}

	depConstraint, hasDep := regCaller.depends[req.Target]
	if !hasDep {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrDependencyRequired, ErrDependencyRequired, "caller does not declare dependency on target", false, nil)
	}

	regTarget := r.targets[req.Target]
	if regTarget == nil || regTarget.dispatcher == nil {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrTargetUnavailable, ErrTargetUnavailable, "target extension has no active xcall runtime", false, nil)
	}
	if !depConstraint.allows(regTarget.extensionVersion) {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrVersionMismatch, ErrVersionMismatch, "target extension version violates caller dependency range", false, nil)
	}
	svc := regTarget.services[req.Service]
	if svc == nil {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrServiceNotFound, ErrServiceNotFound, "declared service not found on target", false, nil)
	}
	if !serviceConstraint.allows(svc.version) {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrVersionMismatch, ErrVersionMismatch, "target service version violates requested version constraint", false, nil)
	}
	method := svc.methods[req.Method]
	if method == nil {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrMethodNotFound, ErrMethodNotFound, "declared method not found on service", false, nil)
	}
	if _, allowed := method.allowedCallers[caller.extension]; !allowed {
		r.mu.RUnlock()
		return InvokeResult{}, newCallError(extwire.XCallErrCallerNotAllowed, ErrCallerNotAllowed, "caller is not in method allowed_callers", false, nil)
	}

	targetGen := regTarget.generation
	serviceVersion := svc.version
	dispatcher := regTarget.dispatcher
	callerVersion := regCaller.version
	callerRun := caller.run
	if callerRun == "" {
		callerRun = regCaller.run
	}
	targetCallerGen := Generation(0)
	if tc := r.callers[req.Target]; tc != nil {
		targetCallerGen = tc.generation
	}
	r.mu.RUnlock()

	if err := method.requestSchema.validate(req.Params); err != nil {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, fmt.Sprintf("request payload failed schema validation: %v", err), false, err)
	}

	effectiveTimeout := effectiveCallTimeout(req.TimeoutMS, method.timeout, hostCap)
	if inherited != nil && !inherited.deadline.IsZero() {
		remaining := time.Until(inherited.deadline)
		if remaining <= 0 {
			return InvokeResult{}, newCallError(extwire.XCallErrTimeout, ErrTimeout, "parent cross-extension call deadline exceeded", false, nil)
		}
		if remaining < effectiveTimeout {
			effectiveTimeout = remaining
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, effectiveTimeout)
	defer cancel()
	callCtx = context.WithValue(callCtx, callStackKey{}, callStack{
		extensions: activeChain,
		current:    req.Target,
		depth:      nextDepth,
	})

	// Record the dispatch so a nested xcall.invoke from the target can inherit
	// this call's frames and deadline. The token is opaque and removed when the
	// dispatch returns, so a replay after completion is refused.
	var callToken CallToken
	if inflight != nil {
		deadline, _ := callCtx.Deadline()
		callToken, err = inflight.begin(req.Target, targetCallerGen, activeChain, nextDepth, deadline)
		if err != nil {
			return InvokeResult{}, newCallError(extwire.XCallErrTargetUnavailable, ErrTargetUnavailable, "too many in-flight cross-extension calls", false, err)
		}
		defer inflight.end(callToken)
	}

	effectiveMS := boundedTimeoutMS(callCtx, effectiveTimeout)
	dispatchParams := DispatchParams{
		Service:        req.Service,
		ServiceVersion: serviceVersion,
		Method:         req.Method,
		Caller: CallerIdentity{
			Extension:    caller.extension,
			Runtime:      extwire.XCallRuntimeHub,
			Generation:   caller.generation,
			Run:          callerRun,
			Version:      callerVersion,
			InvocationID: invocationID,
			Depth:        nextDepth,
		},
		TargetGeneration: Generation(targetGen),
		TimeoutMS:        effectiveMS,
		Params:           req.Params,
		CallToken:        callToken,
	}

	guardCtx, err := hostcontract.NewContext(
		hostcontract.ModuleExtensionID(req.Target),
		hostcontract.InvocationID(invocationID),
		hostcontract.Method("xcall."+string(req.Service)+"."+string(req.Method)),
		targetGen,
		servicePermission(req.Service),
	)
	if err != nil {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidRequest, ErrInvalidRequest, "invalid host invocation context", false, err)
	}

	retryableOnTransport := method.sideEffect == extwire.XCallSideEffectNone
	var dispatchRes DispatchResult
	var dispatchErr error

	// Execute strictly once inside the generation-fenced hostmodule guard. Never retry.
	guardErr := guard.Invoke(callCtx, guardCtx, func(fencedCtx context.Context) error {
		dispatchRes, dispatchErr = dispatcher.DispatchXCall(fencedCtx, req.Target, dispatchParams)
		return dispatchErr
	})

	if guardErr != nil {
		return InvokeResult{}, classifyExecutionError(ctx, callCtx, guardErr, dispatchErr, retryableOnTransport)
	}
	if !r.callerStillActive(caller.extension, caller.generation) {
		return InvokeResult{}, newCallError(extwire.XCallErrTargetFenced, ErrTargetFenced, "caller generation retired before reply completed", false, nil)
	}
	if err := method.responseSchema.validate(dispatchRes.Result); err != nil {
		return InvokeResult{}, newCallError(extwire.XCallErrInvalidResponse, ErrInvalidResponse, fmt.Sprintf("response payload failed schema validation: %v", err), false, err)
	}
	return InvokeResult{
		Target:           req.Target,
		Service:          req.Service,
		ServiceVersion:   serviceVersion,
		Method:           req.Method,
		TargetGeneration: Generation(targetGen),
		Result:           dispatchRes.Result,
	}, nil
}

func (r *Router) callerStillActive(extensionID wireids.ExtensionID, generation Generation) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if !r.enabled {
		return false
	}
	cur := r.callers[extensionID]
	return cur != nil && cur.generation == generation
}

func nextCallStack(ctx context.Context, caller, target wireids.ExtensionID, maxDepth int) ([]wireids.ExtensionID, int, error) {
	if caller == target {
		return nil, 0, newCallError(extwire.XCallErrCycleDetected, ErrCycleDetected, "extension cannot invoke itself via xcall", false, nil)
	}
	stack, hasStack := ctx.Value(callStackKey{}).(callStack)
	if !hasStack {
		if 1 > maxDepth {
			return nil, 0, newCallError(extwire.XCallErrDepthExceeded, ErrDepthExceeded, "call depth exceeds host limit", false, nil)
		}
		return []wireids.ExtensionID{caller, target}, 1, nil
	}
	if stack.current != caller {
		return nil, 0, newCallError(extwire.XCallErrCallerNotAllowed, ErrCallerNotAllowed, "caller does not match active call chain frame", false, nil)
	}
	if slices.Contains(stack.extensions, target) {
		return nil, 0, newCallError(extwire.XCallErrCycleDetected, ErrCycleDetected, "call chain cycle detected", false, nil)
	}
	nextDepth := stack.depth + 1
	if nextDepth > maxDepth {
		return nil, 0, newCallError(extwire.XCallErrDepthExceeded, ErrDepthExceeded, fmt.Sprintf("call depth %d exceeds limit %d", nextDepth, maxDepth), false, nil)
	}
	next := make([]wireids.ExtensionID, len(stack.extensions)+1)
	copy(next, stack.extensions)
	next[len(stack.extensions)] = target
	return next, nextDepth, nil
}

func effectiveCallTimeout(callerTimeoutMS int64, targetDeclared, hostCap time.Duration) time.Duration {
	effective := hostCap
	if targetDeclared > 0 && targetDeclared < effective {
		effective = targetDeclared
	}
	if callerTimeoutMS > 0 {
		callerTimeout := time.Duration(callerTimeoutMS) * time.Millisecond
		if callerTimeout < effective {
			effective = callerTimeout
		}
	}
	if effective <= 0 {
		effective = time.Millisecond
	}
	return effective
}

func boundedTimeoutMS(ctx context.Context, fallback time.Duration) int64 {
	d := fallback
	if deadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(deadline)
		if remaining < d {
			d = remaining
		}
	}
	ms := d.Milliseconds()
	if ms < 1 {
		return 1
	}
	return ms
}

func servicePermission(service ServiceName) hostcontract.Permission {
	return hostcontract.Permission("xcall.service:" + string(service))
}

func classifyExecutionError(parentCtx, callCtx context.Context, guardErr, dispatchErr error, retryableOnTransport bool) error {
	var callErr *CallError
	if errors.As(guardErr, &callErr) {
		return callErr
	}
	switch {
	case errors.Is(guardErr, ErrTargetFenced), errors.Is(dispatchErr, ErrTargetFenced),
		errors.Is(guardErr, hostguard.ErrRevoked), errors.Is(guardErr, hostguard.ErrStaleGeneration), errors.Is(guardErr, hostguard.ErrDisabled):
		return newCallError(extwire.XCallErrTargetFenced, ErrTargetFenced, "target generation fenced during call", false, guardErr)
	case errors.Is(callCtx.Err(), context.DeadlineExceeded), errors.Is(guardErr, context.DeadlineExceeded):
		return newCallError(extwire.XCallErrTimeout, ErrTimeout, "cross-extension RPC deadline exceeded", retryableOnTransport, guardErr)
	case errors.Is(guardErr, context.Canceled) && parentCtx.Err() == nil:
		return newCallError(extwire.XCallErrTargetFenced, ErrTargetFenced, "target runtime canceled call", false, guardErr)
	case errors.Is(guardErr, hostguard.ErrAudit):
		return newCallError(extwire.XCallErrTargetUnavailable, ErrTargetUnavailable, "admission audit rejected call", false, guardErr)
	default:
		cause := dispatchErr
		if cause == nil {
			cause = guardErr
		}
		return newCallError(extwire.XCallErrHandlerFailed, ErrHandlerFailed, "target handler returned an error", retryableOnTransport, cause)
	}
}
