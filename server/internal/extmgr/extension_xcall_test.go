package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/extmgr/xcall"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

// TestLegacyHTTPCallUnchanged verifies that legacy extensions.call:<id> HTTP
// forwarding, scope checks, and X-Persona-* caller header rewriting behave
// identically whether the opt-in XCallHost is off (default) or enabled.
func TestLegacyHTTPCallUnchanged(t *testing.T) {
	h, _ := callerTestManager(t)
	mux := h.routes()
	xhost := h.NewXCallHost()
	if xhost.Enabled() {
		t.Fatal("NewXCallHost() started enabled, want default-off")
	}

	extToken := h.extTokens.issue("caller", "Caller", []string{extension.ScopeCallPrefix + "callee"})
	otherToken := h.extTokens.issue("other", "Other", []string{extension.ScopeCallPrefix + "elsewhere"})
	watchToken := deviceToken("dev_watch", roleAnswer)

	checkLegacyHTTP := func(phase string) {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/v1/extensions/callee/echo", nil)
		req.Header.Set("Authorization", "Bearer "+extToken)
		req.Header.Set("Accept-Language", "en-US")
		req.Header.Set("X-Persona-Device", "forged-device")
		req.Header.Set("X-Persona-Role", "full")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: extensions.call:callee status = %d, want 200 (%s)", phase, w.Code, w.Body.String())
		}
		var headers map[string]string
		if err := json.Unmarshal(w.Body.Bytes(), &headers); err != nil {
			t.Fatalf("%s: decode headers: %v", phase, err)
		}
		if headers[extwire.HeaderDevice] != "extension:caller" || headers[extwire.HeaderRole] != roleExtension || headers[extwire.HeaderLang] != "en" {
			t.Fatalf("%s: unexpected legacy forwarded headers: %+v", phase, headers)
		}

		for label, tok := range map[string]string{
			"missing extensions.call:callee scope": otherToken,
			"answer-only device":                   watchToken,
		} {
			denied := httptest.NewRequest("GET", "/api/v1/extensions/callee/echo", nil)
			denied.Header.Set("Authorization", "Bearer "+tok)
			dw := httptest.NewRecorder()
			mux.ServeHTTP(dw, denied)
			if dw.Code != http.StatusForbidden {
				t.Fatalf("%s (%s): status = %d, want 403", phase, label, dw.Code)
			}
		}
	}

	// Default-off: legacy HTTP forwarding is unchanged.
	checkLegacyHTTP("xcall-default-off")

	// Opt-in enabled with an active xcall target registered: legacy HTTP remains 100% unchanged.
	xhost.SetEnabled(true)
	t.Cleanup(func() { xhost.SetEnabled(false) })
	_, err := xhost.RegisterTargetWithDispatcher(extwire.XCallServiceDeclaration{
		Extension:        "callee",
		ExtensionVersion: "1.0.0",
		Service:          "echo",
		ServiceVersion:   "1.0.0",
		Methods: []extwire.XCallMethodDeclaration{{
			Name:           "ping",
			RequestSchema:  extwire.XCallSchemaDocument(`{"type":"object","additionalProperties":false,"properties":{"msg":{"type":"string"}},"required":["msg"]}`),
			ResponseSchema: extwire.XCallSchemaDocument(`{"type":"object","additionalProperties":false,"properties":{"reply":{"type":"string"}},"required":["reply"]}`),
			AllowedCallers: []wireids.ExtensionID{"caller"},
			TimeoutMS:      1000,
			SideEffect:     extwire.XCallSideEffectNone,
		}},
	}, xcall.DispatcherFunc(func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
		return xcall.DispatchResult{Result: extwire.XCallPayload(`{"reply":"pong"}`)}, nil
	}))
	if err != nil {
		t.Fatalf("RegisterTargetWithDispatcher() error = %v", err)
	}
	checkLegacyHTTP("xcall-enabled")
}

func TestExtensionXCallHostRefusesNodeAndDisabledCallers(t *testing.T) {
	h, base := extensionTestHub(t)
	at := time.Now().UTC().Truncate(time.Microsecond)
	nodeManifest := `{"manifest_version":1,"id":"node-only","name":"Node Only","version":"1.0.0","node":{"command":"bin/node-only"}}`
	if err := base.PutExtension(t.Context(), extension.Record{
		ID: "node-only", Source: extension.SourceInstalled, Version: "1.0.0",
		Manifest: json.RawMessage(nodeManifest), Enabled: true, InstalledAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
	if err := h.extensions.reg.Load(t.Context()); err != nil {
		t.Fatal(err)
	}

	xhost := h.NewXCallHost()

	// Disabled host refuses HandleNodeCall and SyncCallerFromRegistry.
	_, err := xhost.HandleNodeCall(t.Context(), "node-only", json.RawMessage(`{"target":"callee","service":"echo","method":"ping","params":{}}`))
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != string(extwire.XCallErrDisabled) {
		t.Fatalf("disabled HandleNodeCall() = %v, want xcall_disabled rpc.Error", err)
	}

	xhost.SetEnabled(true)
	t.Cleanup(func() { xhost.SetEnabled(false) })

	// Node-only manifest cannot register as an xcall caller.
	if _, err := xhost.SyncCallerFromRegistry("node-only"); !errors.Is(err, xcall.ErrNodeCallerRefused) {
		t.Fatalf("SyncCallerFromRegistry(node-only) = %v, want ErrNodeCallerRefused", err)
	}

	// Enabled host explicitly refuses HandleNodeCall with node_caller_refused.
	_, err = xhost.HandleNodeCall(t.Context(), "node-only", json.RawMessage(`{"target":"callee","service":"echo","method":"ping","params":{}}`))
	if !errors.As(err, &rpcErr) || rpcErr.Code != string(extwire.XCallErrNodeCallerRefused) {
		t.Fatalf("enabled HandleNodeCall() = %v, want node_caller_refused rpc.Error", err)
	}
}

func TestExtensionXCallHostEndToEndOverHostProc(t *testing.T) {
	h, base := extensionTestHub(t)
	at := time.Now().UTC().Truncate(time.Microsecond)
	targetSock := filepath.Join(t.TempDir(), "target.sock")
	callerSock := filepath.Join(t.TempDir(), "caller.sock")
	targetManifest := `{"manifest_version":1,"id":"svc-target","name":"Target","version":"1.2.0","engines":{"extension_protocol":1},"runtime":{"command":"bin/target"},"contributes":{"ui":[{"id":"main","title":"Target","placement":"nav_page"}]}}`
	callerManifest := `{"manifest_version":1,"id":"svc-caller","name":"Caller","version":"1.0.0","engines":{"extension_protocol":1},"runtime":{"command":"bin/caller"},"depends":[{"id":"svc-target","version":">=1.0.0 <2.0.0"}],"contributes":{"ui":[{"id":"main","title":"Caller","placement":"nav_page"}]}}`
	for _, row := range []extension.Record{
		{ID: "svc-target", Source: extension.SourceInstalled, Version: "1.2.0", Manifest: json.RawMessage(targetManifest), Remote: &extension.Remote{RPCSocket: targetSock}, Enabled: true, InstalledAt: at, UpdatedAt: at},
		{ID: "svc-caller", Source: extension.SourceInstalled, Version: "1.0.0", Manifest: json.RawMessage(callerManifest), Remote: &extension.Remote{RPCSocket: callerSock}, Enabled: true, InstalledAt: at, UpdatedAt: at},
	} {
		if err := base.PutExtension(t.Context(), row); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.extensions.reg.Load(t.Context()); err != nil {
		t.Fatal(err)
	}

	xhost := h.NewXCallHost()
	xhost.SetEnabled(true)
	t.Cleanup(func() { xhost.SetEnabled(false) })

	// Start a live target extension RPC peer answering xcall.dispatch.
	targetLn, err := net.Listen("unix", targetSock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = targetLn.Close() })
	var seenCaller extwire.XCallCallerIdentity
	go func() {
		for {
			c, err := targetLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = serve.Serve(context.Background(), conn, conn, serve.Program{
					ID: "svc-target", Version: "1.2.0", Manifest: json.RawMessage(targetManifest),
					Namespaces: map[string]serve.Handler{
						"xcall": func(_ context.Context, method string, raw json.RawMessage) (any, error) {
							if method != "dispatch" {
								return nil, &rpc.Error{Code: extension.CodeUnknownMethod, Message: method}
							}
							var in extwire.XCallDispatchParams
							if err := json.Unmarshal(raw, &in); err != nil {
								return nil, err
							}
							seenCaller = in.Caller
							return extwire.XCallDispatchResult{
								Result: extwire.XCallPayload(`{"echo_caller":"` + string(in.Caller.Extension) + `","ok":true}`),
							}, nil
						},
					},
				})
			}(c)
		}
	}()

	targetProc := host.Start(t.Context(), host.Spec{
		ID: "svc-target", Name: "Target", RPC: true, RPCSocket: targetSock, Attached: true, Startup: true, Version: "1.2.0",
		Init: func(context.Context) (extension.InitializeParams, error) {
			return extension.InitializeParams{Protocol: extension.Protocol, Extension: extension.ExtensionInfo{ID: "svc-target"}}, nil
		},
	})
	t.Cleanup(targetProc.Stop)
	if err := targetProc.Wait(t.Context()); err != nil {
		t.Fatalf("targetProc.Wait() = %v", err)
	}
	targetRuntime := &hubExtension{id: "svc-target", proc: targetProc}

	// Start a live caller extension RPC peer invoking xcall.invoke back into the host.
	callerLn, err := net.Listen("unix", callerSock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = callerLn.Close() })
	callerHubReady := make(chan *serve.Hub, 1)
	go func() {
		for {
			c, err := callerLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				_ = serve.Serve(context.Background(), conn, conn, serve.Program{
					ID: "svc-caller", Version: "1.0.0", Manifest: json.RawMessage(callerManifest),
					Init: func(_ context.Context, _ extension.InitializeParams, hub *serve.Hub) (map[string]any, error) {
						select {
						case callerHubReady <- hub:
						default:
						}
						return nil, nil
					},
				})
			}(c)
		}
	}()

	callerExt := h.extensions.reg.SnapshotExact("svc-caller")
	callerRuntime := &hubExtension{id: "svc-caller"}
	callerProc := host.Start(t.Context(), host.Spec{
		ID: "svc-caller", Name: "Caller", RPC: true, RPCSocket: callerSock, Attached: true, Startup: true, Version: "1.0.0",
		Init: func(context.Context) (extension.InitializeParams, error) {
			return extension.InitializeParams{Protocol: extension.Protocol, Extension: extension.ExtensionInfo{ID: "svc-caller"}}, nil
		},
		Handle: func(ctx context.Context, method string, params json.RawMessage) (any, error) {
			if method == extwire.MethodXCallInvoke {
				return xhost.HandleHubCall(ctx, callerExt, callerRuntime, params)
			}
			return nil, &rpc.Error{Code: extension.CodeUnknownMethod, Message: method}
		},
	})
	t.Cleanup(callerProc.Stop)
	callerRuntime.proc = callerProc

	h.extensions.mu.Lock()
	h.extensions.byID["svc-target"] = targetRuntime
	h.extensions.byID["svc-caller"] = callerRuntime
	h.extensions.mu.Unlock()

	if err := callerProc.Wait(t.Context()); err != nil {
		t.Fatalf("callerProc.Wait() = %v", err)
	}
	var callerHub *serve.Hub
	select {
	case callerHub = <-callerHubReady:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for caller hub connection")
	}

	if _, err := xhost.SyncCallerFromRegistry("svc-caller"); err != nil {
		t.Fatalf("SyncCallerFromRegistry() = %v", err)
	}
	if _, err := xhost.RegisterTarget(extwire.XCallServiceDeclaration{
		Extension:      "svc-target",
		Service:        "items",
		ServiceVersion: "1.0.0",
		Methods: []extwire.XCallMethodDeclaration{{
			Name:           "read",
			RequestSchema:  extwire.XCallSchemaDocument(`{"type":"object","additionalProperties":false,"properties":{"id":{"type":"string"}},"required":["id"]}`),
			ResponseSchema: extwire.XCallSchemaDocument(`{"type":"object","additionalProperties":false,"properties":{"echo_caller":{"type":"string"},"ok":{"type":"boolean"}},"required":["echo_caller","ok"]}`),
			AllowedCallers: []wireids.ExtensionID{"svc-caller"},
			TimeoutMS:      2000,
			SideEffect:     extwire.XCallSideEffectNone,
		}},
	}); err != nil {
		t.Fatalf("RegisterTarget() = %v", err)
	}

	var out extwire.XCallInvokeResult
	err = callerHub.Call(t.Context(), extwire.MethodXCallInvoke, extwire.XCallInvokeParams{
		Target:  "svc-target",
		Service: "items",
		Version: ">=1.0.0 <2.0.0",
		Method:  "read",
		Params:  extwire.XCallPayload(`{"id":"item-1"}`),
	}, &out)
	if err != nil {
		t.Fatalf("live xcall.invoke error = %v", err)
	}
	if seenCaller.Extension != "svc-caller" || seenCaller.Runtime != extwire.XCallRuntimeHub || seenCaller.Run == "" || seenCaller.Depth != 1 {
		t.Fatalf("target observed unexpected host-injected caller identity: %+v", seenCaller)
	}
	if string(out.Result) != `{"echo_caller":"svc-caller","ok":true}` {
		t.Fatalf("invoke result = %s", out.Result)
	}

	// Disabling the target immediately rejects further calls.
	xhost.DisableTarget("svc-target")
	err = callerHub.Call(t.Context(), extwire.MethodXCallInvoke, extwire.XCallInvokeParams{
		Target:  "svc-target",
		Service: "items",
		Method:  "read",
		Params:  extwire.XCallPayload(`{"id":"item-2"}`),
	}, &out)
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != string(extwire.XCallErrTargetUnavailable) {
		t.Fatalf("post-disable call error = %v, want target_unavailable", err)
	}
}
