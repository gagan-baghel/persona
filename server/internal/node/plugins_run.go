package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/node/runtimerelay"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// specSum is what makes two starts the same: everything in it, Init (configuration, secrets) included.
func specSum(s proto.PluginNodeStart) string {
	s.LeaseSeconds = 0 // a renewal, not another start
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func (ph *pluginHost) lease(s proto.PluginNodeStart, relay *runtimerelay.Relay) time.Time {
	d := time.Duration(s.LeaseSeconds) * time.Second
	if d <= 0 {
		d = pluginLeaseDefault
	}
	return relay.RenewDeadline(ph.now().Add(d)) // nil relay: no-op, deadline unchanged
}

// start runs s: nothing changes when it already runs as s says (lease renewed); another version/settings stop the
// running one first. A new version not ready within ReadyWithin is stopped and the previous version is started again.
func (ph *pluginHost) start(ctx context.Context, s proto.PluginNodeStart) (proto.PluginNodeState, error) {
	ph.lifecycle.Lock()
	defer ph.lifecycle.Unlock()
	state := proto.PluginNodeState{ID: s.ID, Version: s.Version, Revision: s.Revision}
	id := s.ID.String()
	if err := ph.checkIdentity(id, s.StorageKey(), s.Revision); err != nil {
		return state, err
	}
	if err := checkProgram(proto.PluginNodeProgram{ID: s.ID, Version: s.Version}); err != nil {
		return state, err
	}
	if slices.Contains(builtinProgramIDs, id) && !builtinHandoffs[id] { // never a package: it is this process (builtin.go); a hand-off id may be replaced by an installed package (#16271)
		return state, fmt.Errorf("plugin %s is built into personad", s.ID)
	}
	if s.Keep != extension.KeepLease && s.Keep != extension.KeepAlways {
		return state, fmt.Errorf("plugin %s: keep %q", s.ID, s.Keep)
	}
	dir := ph.versionDir(s.StorageKey(), s.Version)
	if _, err := os.Stat(filepath.Join(dir, ".persona-digest")); err != nil {
		state.State = pluginStateMissing
		return state, nil
	}
	sum := specSum(s)
	ph.mu.Lock()
	cur := ph.running[id]
	if cur != nil && cur.sum == sum && !cur.expired {
		cur.leaseUntil = ph.lease(s, cur.runtimeRelay)
		st, why := cur.proc.Status()
		ph.mu.Unlock()
		state.State, state.Error = st, why
		return state, nil
	}
	ph.mu.Unlock()
	var before *proto.PluginNodeStart
	if cur != nil {
		if cur.spec.Version != s.Version {
			prev := cur.spec
			before = &prev
		}
		ph.stop(id)
	}
	run, err := ph.run(s, sum)
	if err != nil {
		state.State, state.Error = host.StateError, err.Error()
		return state, nil
	}
	wctx, cancel := context.WithTimeout(ctx, host.ReadyWithin)
	err = run.proc.Wait(wctx)
	cancel()
	st, why := run.proc.Status()
	state.State, state.Error = st, why
	if err != nil && before != nil {
		// The new version did not come up: back to the one that ran (its package is still here).
		ph.stop(id)
		if _, rerr := ph.run(*before, specSum(*before)); rerr == nil {
			ph.logf("plugin %s: %s did not come up (%v); running %s again", s.ID, s.Version, err, before.Version)
			return state, fmt.Errorf("%s 没有起来，退回了 %s：%v", s.Version, before.Version, err)
		}
	}
	return state, nil
}

// run starts s's program (nothing of the id is running).
func (ph *pluginHost) run(s proto.PluginNodeStart, sum string) (*pluginRun, error) {
	dir := ph.versionDir(s.StorageKey(), s.Version)
	rel := filepath.FromSlash(s.Command)
	if s.Command == "" || filepath.IsAbs(rel) || strings.HasPrefix(filepath.Clean(rel), "..") {
		return nil, fmt.Errorf("plugin %s: command %q", s.ID, s.Command)
	}
	if err := ph.own(s.StorageKey()); err != nil {
		return nil, err
	}
	data := ph.dataDir(s.StorageKey())
	if err := os.MkdirAll(data, 0o700); err != nil {
		return nil, err
	}
	var params extension.InitializeParams
	if len(s.Init) > 0 {
		if err := json.Unmarshal(s.Init, &params); err != nil {
			return nil, fmt.Errorf("plugin %s: initialize: %w", s.ID, err)
		}
	}
	id := s.ID.String()
	params.Extension.ID, params.Extension.Version = id, s.Version
	params.Extension.Dir, params.Extension.DataDir = dir, data
	spec := host.Spec{ID: id, Name: s.Name, Command: filepath.Join(dir, rel), Args: s.Args, Dir: dir, CleanEnv: true,
		RPC: s.RPC, HTTP: s.HTTP, Startup: true, Logf: ph.logf,
		Env: []string{"PERSONA_PLUGIN_ID=" + id, "PERSONA_PLUGIN_DIR=" + dir, "PERSONA_PLUGIN_DATA=" + data,
			"PERSONA_EXTENSION_ID=" + id, "PERSONA_EXTENSION_DIR=" + dir, "PERSONA_EXTENSION_DATA=" + data}}
	if spec.Name == "" {
		spec.Name = id
	}
	for k, v := range s.Env {
		if compat.ReservedEnv(k) {
			continue // the hub checked the manifest; this only keeps a node from being told otherwise
		}
		spec.Env = append(spec.Env, k+"="+v)
	}
	// macOS privacy attribution the node runs under, so a package taking over a built-in (#16271) names the same Full
	// Disk Access program in its denial guide; empty off darwin/unknown. PERSONA_* names are reserved (compat.ReservedEnv).
	privacy := nodePrivacyValues()
	spec.Env = append(spec.Env, nodePrivacyEnv(runtime.GOOS, privacy.via, privacy.program)...)
	if s.HTTP {
		spec.Socket = filepath.Join(ph.dir, s.StorageKey(), "run.sock")
		spec.Env = append(spec.Env, "PERSONA_PLUGIN_SOCKET="+spec.Socket, "PERSONA_EXTENSION_SOCKET="+spec.Socket)
	}
	var rtRelay *runtimerelay.Relay
	if s.AgentRuntimes {
		if ph.runtimeRelayTarget == nil {
			return nil, errors.New("plugin runtime relay target is unavailable")
		}
		relay, env, rerr := runtimerelay.StartForPlugin(id, s.StorageKey(), s.Revision, filepath.Join(ph.dir, s.StorageKey()), ph.runtimeRelayTarget(id))
		if rerr != nil {
			return nil, fmt.Errorf("plugin %s: runtime relay: %w", id, rerr)
		}
		rtRelay = relay
		spec.Env = append(spec.Env, env...)
	}
	spec.Init = func(context.Context) (extension.InitializeParams, error) { return params, nil }
	r := &pluginRun{spec: s, sum: sum, leaseUntil: ph.lease(s, rtRelay), runtimeRelay: rtRelay}
	spec.Handle = ph.programCalls(r)
	spec.OnEvent = func(event string, params json.RawMessage) {
		ph.sendRun(r, "plugin.node.event", proto.PluginNodeEvent{ID: s.ID, Revision: s.Revision, Event: event, Params: proto.PluginNodeEventParams(params)})
	}
	spec.OnUp = func() {
		ph.sendRun(r, "plugin.node.state", proto.PluginNodeState{ID: s.ID, Version: s.Version, Revision: s.Revision, State: host.StateRunning})
	}
	r.proc = host.Start(context.Background(), spec) // the process's, not this call's
	ph.mu.Lock()
	ph.running[id] = r
	ph.mu.Unlock()
	return r, nil
}

func (ph *pluginHost) sendRun(r *pluginRun, event string, params any) {
	ph.mu.Lock()
	active := ph.running[r.spec.ID.String()] == r && !r.expired
	notify := ph.notify
	ph.mu.Unlock()
	if active && notify != nil {
		notify(event, params)
	}
}

// programCalls relays closed-set NodeSafe methods to the hub and rejects the rest as unknown.
func (ph *pluginHost) programCalls(r *pluginRun) func(context.Context, string, json.RawMessage) (any, error) {
	return func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		if !proto.PluginNodeRelayAllowed(method, r.spec.CallbackMethods) {
			return nil, &rpc.Error{Code: extension.CodeUnknownMethod, Message: "unknown method " + method + " (not one a program on a computer may call)"}
		}
		req, ok := proto.NewPluginNodeHubCall(r.spec.ID, r.spec.Revision, method, params, host.InvocationRun(ctx))
		if !ok {
			return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: method + ": missing host process run"}
		}
		return ph.hubCall(ctx, r, req)
	}
}

func (ph *pluginHost) hubCall(ctx context.Context, r *pluginRun, p proto.PluginNodeHubCall) (any, error) {
	ph.mu.Lock()
	active := ph.running[r.spec.ID.String()] == r && !r.expired && (r.spec.Keep == extension.KeepAlways || r.leaseUntil.IsZero() || ph.now == nil || !ph.now().After(r.leaseUntil))
	call := ph.hubCaller
	ph.mu.Unlock()
	if !active {
		return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: p.Method + ": the program is not the one running here"}
	}
	if call == nil {
		return nil, &rpc.Error{Code: extension.CodeUnsupported, Message: p.Method + ": not connected to the hub"}
	}
	var out json.RawMessage
	if err := call(ctx, proto.MethodPluginNodeHubCall, p, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (ph *pluginHost) send(event string, params any) {
	ph.mu.Lock()
	notify := ph.notify
	ph.mu.Unlock()
	if notify != nil {
		notify(event, params)
	}
}

func (ph *pluginHost) stop(id string) {
	ph.mu.Lock()
	r := ph.running[id]
	delete(ph.running, id)
	ph.mu.Unlock()
	if r != nil {
		_ = r.runtimeRelay.Close() // nil-safe: no relay unless agent_runtimes
		r.proc.Stop()
	}
}

func (ph *pluginHost) renew(p proto.PluginNodeRenew) {
	ph.mu.Lock()
	defer ph.mu.Unlock()
	for _, id := range p.IDs {
		if r := ph.running[id.String()]; r != nil && !r.expired {
			r.spec.LeaseSeconds = p.LeaseSeconds
			r.leaseUntil = ph.lease(r.spec, r.runtimeRelay)
		}
	}
}

func (ph *pluginHost) status() proto.PluginNodeStates {
	ph.mu.Lock()
	defer ph.mu.Unlock()
	out := proto.PluginNodeStates{Programs: []proto.PluginNodeState{}}
	for id, r := range ph.running {
		st := proto.PluginNodeState{ID: proto.PluginNodeExtensionID(id), Version: r.spec.Version, Revision: r.spec.Revision}
		if r.expired {
			st.State = pluginLeaseExpired
		} else {
			st.State, st.Error = r.proc.Status()
		}
		out.Programs = append(out.Programs, st)
	}
	slices.SortFunc(out.Programs, func(a, b proto.PluginNodeState) int { return strings.Compare(a.ID.String(), b.ID.String()) })
	return out
}

// pluginCallRevisionCurrent enforces the optional release fence on plugin.node.call: the Hub sends Version/Revision
// only for a method whose behavior changed across releases (op.authorize); empty fields keep old calls/hubs working.
// A mismatch fails explicitly so the old program cannot silently answer with old behavior to a new Hub.
func pluginCallRevisionCurrent(r *pluginRun, p proto.PluginNodeCall) error {
	if r == nil || p.ProgramMatches(r.spec.Version, r.spec.Revision) {
		return nil
	}
	return &rpc.Error{
		Code:    proto.CodeExtensionUpdateRequired,
		Message: "extension update required: the extension program on this computer is not the release the Hub requested; wait for its update to finish and try again",
	}
}

// callHandoff asks an installed package that took over a built-in program id (#16271). ok is false when no package of
// that id is running with a live lease, so the caller falls back to built-in; a running package's raw answer/error and
// RPC codes are returned exactly as the ordinary package path does.
func (ph *pluginHost) callHandoff(ctx context.Context, p proto.PluginNodeCall) (json.RawMessage, bool, error) {
	id := p.ID.String()
	ph.mu.Lock()
	r := ph.running[id]
	// Snapshot expired under the same lock expireLeases writes it under; reading after unlock races and could call a
	// package being stopped instead of falling back (#22643, Refs #16271).
	expired := r == nil || r.expired
	ph.mu.Unlock()
	if expired {
		return nil, false, nil
	}
	if err := pluginCallRevisionCurrent(r, p); err != nil {
		return nil, true, err
	}
	var out json.RawMessage
	var callParams any
	if len(p.Params) > 0 {
		callParams = json.RawMessage(p.Params)
	}
	if err := r.proc.Call(ctx, p.Method, callParams, &out); err != nil {
		return nil, true, err
	}
	return out, true, nil
}

func (ph *pluginHost) call(ctx context.Context, p proto.PluginNodeCall) (json.RawMessage, error) {
	id := p.ID.String()
	if builtinHandoffs[id] { // an installed package may take over this built-in id while it runs (#16271)
		if out, ok, err := ph.callHandoff(ctx, p); ok {
			return out, err
		}
	}
	if slices.Contains(builtinProgramIDs, id) { // cua, ego, imessage, iphone: in this process, always there (builtin.go)
		ph.mu.Lock()
		lcu := ph.lcu
		ph.mu.Unlock()
		return callBuiltin(ctx, id, p.Method, json.RawMessage(p.Params), lcu)
	}
	ph.mu.Lock()
	r := ph.running[id]
	ph.mu.Unlock()
	if r == nil || r.expired {
		return nil, &rpc.Error{Code: pluginNotRunning, Message: "plugin " + id + " is not running on this computer"}
	}
	if err := pluginCallRevisionCurrent(r, p); err != nil {
		return nil, err
	}
	var out json.RawMessage
	var params any
	if len(p.Params) > 0 {
		params = p.Params
	}
	if err := r.proc.Call(ctx, p.Method, params, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// watchLeases stops the programs kept on a lease once it runs out (the hub has not been there for that long);
// "always" ones go on. A hub that comes back starts them again (plugin.node.start).
func (ph *pluginHost) watchLeases() {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for range t.C {
		ph.expireLeases()
	}
}

func (ph *pluginHost) expireLeases() {
	now := ph.now()
	ph.mu.Lock()
	var due []*pluginRun
	for _, r := range ph.running {
		if r.spec.Keep != extension.KeepAlways && !r.expired && now.After(r.leaseUntil) {
			r.expired = true
			due = append(due, r)
		}
	}
	ph.mu.Unlock()
	for _, r := range due {
		ph.logf("plugin %s: the hub did not renew its lease; stopped until it is back", r.spec.ID)
		_ = r.runtimeRelay.Close() // nil-safe: withdraw the relay grant before stopping
		r.proc.Stop()
		ph.send("plugin.node.state", proto.PluginNodeState{ID: r.spec.ID, Version: r.spec.Version, Revision: r.spec.Revision, State: pluginLeaseExpired})
	}
}

// dialPlugin connects stream id to plugin's HTTP socket (a program running here with http): the hub relays the app's
// requests to it, WebSockets included (extmgr/extension_nodes.go, /api/v1/plugins/{id}/-/machines/{mid}/…).
func (n *Node) dialPlugin(ctx context.Context, ph *pluginHost, id, plugin string) error {
	ph.mu.Lock()
	r := ph.running[plugin]
	ph.mu.Unlock()
	if r == nil || r.expired || !r.spec.HTTP {
		return &rpc.Error{Code: pluginNotRunning, Message: "plugin " + plugin + " serves no HTTP on this computer"}
	}
	if n.streams == nil {
		return errors.New("plugin.node.dial: no streams on this connection")
	}
	var d net.Dialer
	dctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	c, err := d.DialContext(dctx, "unix", r.proc.Spec().Socket)
	if err != nil {
		return &rpc.Error{Code: pluginNotRunning, Message: "plugin " + plugin + " is not answering on this computer"}
	}
	if err := n.streams.Open(id); err != nil {
		_ = c.Close()
		return err
	}
	n.streams.Start(id, c)
	return nil
}
