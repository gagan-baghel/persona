package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extmgr/xcall"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

// XCallHost bridges opt-in cross-extension JSON-RPC routing to the manager's
// live hub extension registry and process host without altering legacy
// extensions.call:<id> HTTP forwarding. It starts disabled.
type XCallHost struct {
	mu      sync.RWMutex
	ps      *extensions
	router  *xcall.Router
	callers map[wireids.ExtensionID]xcall.Generation
}

// NewXCallHost constructs a disabled opt-in cross-extension RPC host attached
// to this manager's extension registry and process host.
func (h *Manager) NewXCallHost(opts ...xcall.Option) *XCallHost {
	var ps *extensions
	if h != nil {
		ps = h.extensions
	}
	return &XCallHost{
		ps:      ps,
		router:  xcall.NewRouter(opts...),
		callers: make(map[wireids.ExtensionID]xcall.Generation),
	}
}

// SetEnabled turns cross-extension RPC hosting on or off. Turning it off
// cancels every in-flight cross-extension call and withdraws registered state.
func (x *XCallHost) SetEnabled(enabled bool) {
	if x == nil {
		return
	}
	x.mu.Lock()
	if !enabled {
		x.callers = make(map[wireids.ExtensionID]xcall.Generation)
	}
	router := x.router
	x.mu.Unlock()
	router.SetEnabled(enabled)
}

// Enabled reports whether cross-extension RPC hosting is enabled.
func (x *XCallHost) Enabled() bool {
	return x != nil && x.router.Enabled()
}

// SyncCallerFromRegistry registers a hub-hosted caller extension from the live
// registry snapshot. Node-only extensions are explicitly refused in v1.
func (x *XCallHost) SyncCallerFromRegistry(id wireids.ExtensionID) (xcall.Generation, error) {
	if x == nil || !x.router.Enabled() {
		return 0, xcall.ErrDisabled
	}
	if x.ps == nil || x.ps.reg == nil {
		return 0, xcall.ErrTargetUnavailable
	}
	ext := x.ps.reg.SnapshotExact(string(id))
	if ext == nil || ext.Manifest == nil {
		return 0, xcall.ErrCallerNotAllowed
	}
	if ext.Manifest.Runtime == nil && ext.Manifest.Node != nil {
		return 0, xcall.ErrNodeCallerRefused
	}
	if !ext.Record.Enabled || ext.Problem != "" {
		return 0, xcall.ErrCallerNotAllowed
	}
	runtimeKind := extwire.XCallRuntimeHub
	deps := make([]extwire.XCallDependency, 0, len(ext.Manifest.Depends))
	for _, dep := range ext.Manifest.Depends {
		deps = append(deps, extwire.XCallDependency{
			Target:       wireids.ExtensionID(dep.ID),
			VersionRange: dep.Version,
		})
	}
	gen, err := x.router.RegisterCaller(extwire.XCallCallerDeclaration{
		Extension: id,
		Version:   ext.Manifest.Version,
		Runtime:   runtimeKind,
		Depends:   deps,
	})
	if err != nil {
		return 0, err
	}
	x.mu.Lock()
	x.callers[id] = gen
	x.mu.Unlock()
	return gen, nil
}

// RegisterCaller registers a caller declaration directly against the underlying router.
func (x *XCallHost) RegisterCaller(decl extwire.XCallCallerDeclaration) (xcall.Generation, error) {
	if x == nil {
		return 0, xcall.ErrDisabled
	}
	gen, err := x.router.RegisterCaller(decl)
	if err != nil {
		return 0, err
	}
	x.mu.Lock()
	x.callers[decl.Extension] = gen
	x.mu.Unlock()
	return gen, nil
}

// RegisterTarget binds a declared service to the currently active hub runtime of
// decl.Extension. Upgrading or disabling the target fences the bound runtime.
func (x *XCallHost) RegisterTarget(decl extwire.XCallServiceDeclaration) (xcall.Generation, error) {
	if x == nil || !x.router.Enabled() {
		return 0, xcall.ErrDisabled
	}
	if x.ps == nil || x.ps.reg == nil {
		return 0, xcall.ErrTargetUnavailable
	}
	id := string(decl.Extension)
	ext := x.ps.reg.SnapshotExact(id)
	hp := x.ps.runtimeAt(id)
	if ext == nil || ext.Manifest == nil || !ext.Record.Enabled || ext.Problem != "" || hp == nil || hp.proc == nil {
		return 0, xcall.ErrTargetUnavailable
	}
	if decl.ExtensionVersion == "" {
		decl.ExtensionVersion = ext.Manifest.Version
	}
	dispatcher := xcall.DispatcherFunc(func(ctx context.Context, target wireids.ExtensionID, params extwire.XCallDispatchParams) (extwire.XCallDispatchResult, error) {
		if string(target) != id || x.ps.runtimeAt(id) != hp || hp.proc == nil || !sameExtensionRevision(x.ps.reg.SnapshotExact(id), ext) {
			return extwire.XCallDispatchResult{}, xcall.ErrTargetFenced
		}
		reply, err := buswire.Call(ctx, hp.proc, extwire.XCallDispatchMethod, params)
		if err != nil {
			return extwire.XCallDispatchResult{}, err
		}
		if x.ps.runtimeAt(id) != hp || !sameExtensionRevision(x.ps.reg.SnapshotExact(id), ext) {
			return extwire.XCallDispatchResult{}, xcall.ErrTargetFenced
		}
		return reply, nil
	})
	return x.router.RegisterTarget(decl, dispatcher)
}

// RegisterTargetWithDispatcher activates a target service with an explicit dispatcher.
func (x *XCallHost) RegisterTargetWithDispatcher(decl extwire.XCallServiceDeclaration, dispatcher xcall.Dispatcher) (xcall.Generation, error) {
	if x == nil {
		return 0, xcall.ErrDisabled
	}
	return x.router.RegisterTarget(decl, dispatcher)
}

// DisableTarget withdraws a target extension and cancels all in-flight calls to it.
func (x *XCallHost) DisableTarget(id wireids.ExtensionID) {
	if x == nil {
		return
	}
	x.router.DisableTarget(id)
}

// HandleHubCall serves xcall.invoke for an authenticated hub extension process.
// Caller identity is injected exclusively from the verified runtime session,
// never from untrusted request parameters.
func (x *XCallHost) HandleHubCall(ctx context.Context, caller *extension.Extension, runtime *hubExtension, params json.RawMessage) (any, error) {
	if x == nil || !x.router.Enabled() {
		return nil, xcallRPCError(xcall.ErrDisabled)
	}
	if caller == nil || runtime == nil || runtime.proc == nil {
		return nil, xcallRPCError(xcall.ErrCallerNotAllowed)
	}
	id := caller.Record.ID
	if x.ps != nil {
		if x.ps.runtimeAt(id) != runtime || !sameExtensionRevision(x.ps.reg.SnapshotExact(id), caller) {
			return nil, xcallRPCError(xcall.ErrTargetFenced)
		}
	}
	if !runtime.proc.OwnsInvocation(ctx) {
		return nil, xcallRPCError(xcall.ErrTargetFenced)
	}
	run := host.InvocationRun(ctx)
	if run == "" {
		return nil, xcallRPCError(xcall.ErrCallerNotAllowed)
	}
	callerID := wireids.ExtensionID(id)
	x.mu.RLock()
	gen := x.callers[callerID]
	x.mu.RUnlock()
	if !gen.Valid() {
		return nil, xcallRPCError(xcall.ErrCallerNotAllowed)
	}
	callerCtx := xcall.NewCallerContext(callerID, extwire.XCallRuntimeHub, gen, run)
	res, err := x.router.InvokeRaw(ctx, callerCtx, params)
	if err != nil {
		return nil, xcallRPCError(err)
	}
	return res, nil
}

// HandleNodeCall explicitly refuses cross-extension RPC calls originating from a node runtime.
func (x *XCallHost) HandleNodeCall(ctx context.Context, callerID wireids.ExtensionID, params json.RawMessage) (any, error) {
	if x == nil {
		return nil, xcallRPCError(xcall.ErrDisabled)
	}
	callerCtx := xcall.NewCallerContext(callerID, extwire.XCallRuntimeNode, 1, "")
	_, err := x.router.InvokeRaw(ctx, callerCtx, params)
	if err == nil {
		err = xcall.ErrNodeCallerRefused
	}
	return nil, xcallRPCError(err)
}

func xcallRPCError(err error) error {
	if err == nil {
		return nil
	}
	var callErr *xcall.CallError
	if errors.As(err, &callErr) {
		return callErr.RPCError()
	}
	code := extwire.XCallErrHandlerFailed
	switch {
	case errors.Is(err, xcall.ErrDisabled):
		code = extwire.XCallErrDisabled
	case errors.Is(err, xcall.ErrNodeCallerRefused):
		code = extwire.XCallErrNodeCallerRefused
	case errors.Is(err, xcall.ErrCallerNotAllowed):
		code = extwire.XCallErrCallerNotAllowed
	case errors.Is(err, xcall.ErrTargetFenced):
		code = extwire.XCallErrTargetFenced
	case errors.Is(err, xcall.ErrTargetUnavailable):
		code = extwire.XCallErrTargetUnavailable
	case errors.Is(err, xcall.ErrCallTokenRequired):
		code = extwire.XCallErrCallTokenRequired
	case errors.Is(err, xcall.ErrCallTokenInvalid):
		code = extwire.XCallErrCallTokenInvalid
	}
	data, _ := json.Marshal(extwire.XCallError{Code: code, Message: err.Error(), Retryable: false})
	return &rpc.Error{Code: string(code), Message: err.Error(), Data: data}
}
