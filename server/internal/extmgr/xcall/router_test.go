package xcall_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/buswire"
	hostcontract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/xcall"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	echoRequestSchema = `{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"item_id": {"type": "string", "minLength": 1, "maxLength": 64},
			"count": {"type": "integer", "minimum": 1, "maximum": 10},
			"claimed_caller": {"type": "string", "maxLength": 64}
		},
		"required": ["item_id"]
	}`
	echoResponseSchema = `{
		"type": "object",
		"additionalProperties": false,
		"properties": {
			"ok": {"type": "boolean"},
			"seen_caller": {"type": "string", "minLength": 1},
			"depth": {"type": "integer", "minimum": 1, "maximum": 4}
		},
		"required": ["ok", "seen_caller", "depth"]
	}`
)

type auditRecorder struct {
	mu     sync.Mutex
	events []hostcontract.Event
	err    error
}

func (a *auditRecorder) RecordHostModuleCall(_ context.Context, event hostcontract.Event) error {
	a.mu.Lock()
	a.events = append(a.events, event)
	a.mu.Unlock()
	return a.err
}

func (a *auditRecorder) snapshot() []hostcontract.Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]hostcontract.Event(nil), a.events...)
}

func newEnabledRouter(t *testing.T, opts ...xcall.Option) *xcall.Router {
	t.Helper()
	r := xcall.NewRouter(opts...)
	r.SetEnabled(true)
	t.Cleanup(func() { r.SetEnabled(false) })
	return r
}

func echoService(ext wireids.ExtensionID, extVersion, svcVersion string, timeoutMS int64, sideEffect xcall.SideEffect, callers ...wireids.ExtensionID) xcall.ServiceDeclaration {
	return xcall.ServiceDeclaration{
		Extension:        ext,
		ExtensionVersion: extVersion,
		Service:          "records",
		ServiceVersion:   svcVersion,
		Methods: []xcall.MethodDeclaration{{
			Name:           "get",
			RequestSchema:  xcall.SchemaDocument(echoRequestSchema),
			ResponseSchema: xcall.SchemaDocument(echoResponseSchema),
			AllowedCallers: callers,
			TimeoutMS:      timeoutMS,
			SideEffect:     sideEffect,
		}},
	}
}

func assertCallError(t *testing.T, err error, wantSentinel error, wantCode xcall.ErrorCode) *xcall.CallError {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil error, want %v (%s)", wantSentinel, wantCode)
	}
	if !errors.Is(err, wantSentinel) {
		t.Fatalf("error = %v, want errors.Is(_, %v)", err, wantSentinel)
	}
	var ce *xcall.CallError
	if !errors.As(err, &ce) {
		t.Fatalf("error = %T (%v), want *xcall.CallError", err, err)
	}
	if ce.Code() != wantCode {
		t.Fatalf("error code = %q, want %q", ce.Code(), wantCode)
	}
	return ce
}

func TestXCallDomainRules(t *testing.T) { domainrules.Check(t) }

func TestXCallRequiresDependencyAndVersion(t *testing.T) {
	// Zero-value and NewRouter both start disabled (default-off).
	var zero xcall.Router
	if _, err := zero.Invoke(t.Context(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, 1, "run-1"), xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"1"}`),
	}); !errors.Is(err, xcall.ErrDisabled) {
		t.Fatalf("zero Router.Invoke() = %v, want ErrDisabled", err)
	}
	off := xcall.NewRouter()
	if _, err := off.RegisterCaller(xcall.CallerDeclaration{Extension: "ext-a", Version: "1.0.0", Runtime: extwire.XCallRuntimeHub}); !errors.Is(err, xcall.ErrDisabled) {
		t.Fatalf("disabled RegisterCaller() = %v, want ErrDisabled", err)
	}

	audit := &auditRecorder{}
	r := newEnabledRouter(t, xcall.WithAudit(audit))

	var dispatches atomic.Int64
	dispatcher := xcall.DispatcherFunc(func(_ context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
		dispatches.Add(1)
		body, _ := json.Marshal(struct {
			OK         bool   `json:"ok"`
			SeenCaller string `json:"seen_caller"`
			Depth      int    `json:"depth"`
		}{OK: true, SeenCaller: string(params.Caller.Extension), Depth: params.Caller.Depth})
		return xcall.DispatchResult{Result: xcall.Payload(body)}, nil
	})

	targetGen, err := r.RegisterTarget(echoService("ext-b", "1.5.0", "1.2.0", 2000, extwire.XCallSideEffectNone, "ext-a", "ext-c"), dispatcher)
	if err != nil || !targetGen.Valid() {
		t.Fatalf("RegisterTarget() = (%d, %v), want valid generation", targetGen, err)
	}

	// 1. Caller without declared dependency on ext-b is refused before dispatch.
	noDepGen, err := r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-a",
		Version:   "1.0.0",
		Runtime:   extwire.XCallRuntimeHub,
		Run:       "run-a-1",
	})
	if err != nil {
		t.Fatalf("RegisterCaller(noDep) error = %v", err)
	}
	_, err = r.Invoke(t.Context(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, noDepGen, "run-a-1"), xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"x"}`),
	})
	assertCallError(t, err, xcall.ErrDependencyRequired, extwire.XCallErrDependencyRequired)

	// 2. Caller with incompatible extension dependency range (>=2.0.0 <3.0.0 vs 1.5.0) is refused.
	badVerGen, err := r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-a",
		Version:   "1.0.0",
		Runtime:   extwire.XCallRuntimeHub,
		Run:       "run-a-2",
		Depends:   []xcall.Dependency{{Target: "ext-b", VersionRange: ">=2.0.0 <3.0.0"}},
	})
	if err != nil {
		t.Fatalf("RegisterCaller(badVer) error = %v", err)
	}
	_, err = r.Invoke(t.Context(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, badVerGen, "run-a-2"), xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"x"}`),
	})
	assertCallError(t, err, xcall.ErrVersionMismatch, extwire.XCallErrVersionMismatch)

	// 3. Caller with valid dependency range, checking undeclared service, undeclared method, service version mismatch, and unlisted caller.
	okGen, err := r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-a",
		Version:   "1.0.0",
		Runtime:   extwire.XCallRuntimeHub,
		Run:       "run-a-3",
		Depends:   []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
	})
	if err != nil {
		t.Fatalf("RegisterCaller(ok) error = %v", err)
	}
	callerCtx := xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, okGen, "run-a-3")

	_, err = r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
		Target: "ext-b", Service: "undeclared", Method: "get", Params: xcall.Payload(`{"item_id":"x"}`),
	})
	assertCallError(t, err, xcall.ErrServiceNotFound, extwire.XCallErrServiceNotFound)

	_, err = r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "delete", Params: xcall.Payload(`{"item_id":"x"}`),
	})
	assertCallError(t, err, xcall.ErrMethodNotFound, extwire.XCallErrMethodNotFound)

	_, err = r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
		Target: "ext-b", Service: "records", Version: ">=2.0.0", Method: "get", Params: xcall.Payload(`{"item_id":"x"}`),
	})
	assertCallError(t, err, xcall.ErrVersionMismatch, extwire.XCallErrVersionMismatch)

	unlistedGen, err := r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-unlisted",
		Version:   "1.0.0",
		Runtime:   extwire.XCallRuntimeHub,
		Run:       "run-u-1",
		Depends:   []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
	})
	if err != nil {
		t.Fatalf("RegisterCaller(unlisted) error = %v", err)
	}
	_, err = r.Invoke(t.Context(), xcall.NewCallerContext("ext-unlisted", extwire.XCallRuntimeHub, unlistedGen, "run-u-1"), xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"x"}`),
	})
	assertCallError(t, err, xcall.ErrCallerNotAllowed, extwire.XCallErrCallerNotAllowed)

	if dispatches.Load() != 0 {
		t.Fatalf("refused calls dispatched %d times, want 0", dispatches.Load())
	}

	// 4. Fully authorized call with matching extension dependency range and service version constraint succeeds.
	res, err := r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
		Target: "ext-b", Service: "records", Version: ">=1.0.0 <2.0.0", Method: "get", Params: xcall.Payload(`{"item_id":"x","count":2}`),
	})
	if err != nil {
		t.Fatalf("authorized Invoke() error = %v", err)
	}
	if res.Target != "ext-b" || res.Service != "records" || res.ServiceVersion != "1.2.0" || res.TargetGeneration != targetGen {
		t.Fatalf("unexpected InvokeResult metadata: %+v", res)
	}
	if dispatches.Load() != 1 {
		t.Fatalf("dispatches = %d, want 1", dispatches.Load())
	}
	events := audit.snapshot()
	if len(events) != 1 || events[0].Decision != hostcontract.DecisionAllowed {
		t.Fatalf("audit events = %+v, want one allowed event", events)
	}
}

func TestCallerIdentityCannotBeSpoofed(t *testing.T) {
	r := newEnabledRouter(t)
	var seen xcall.DispatchParams
	var dispatches atomic.Int64
	_, err := r.RegisterTarget(echoService("ext-b", "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectNone, "ext-a"), xcall.DispatcherFunc(
		func(_ context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
			dispatches.Add(1)
			seen = params
			body, _ := json.Marshal(struct {
				OK         bool   `json:"ok"`
				SeenCaller string `json:"seen_caller"`
				Depth      int    `json:"depth"`
			}{OK: true, SeenCaller: string(params.Caller.Extension), Depth: params.Caller.Depth})
			return xcall.DispatchResult{Result: xcall.Payload(body)}, nil
		},
	))
	if err != nil {
		t.Fatal(err)
	}
	callerGen, err := r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-a",
		Version:   "1.4.2",
		Runtime:   extwire.XCallRuntimeHub,
		Run:       "host-run-attested-42",
		Depends:   []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	hostCaller := xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, callerGen, "host-run-attested-42")

	// 1. Raw envelope attempting to inject forged caller/runtime/generation fields is rejected strictly.
	for _, forged := range []string{
		`{"target":"ext-b","service":"records","method":"get","caller":{"extension":"ext-admin","runtime":"hub"},"params":{"item_id":"1"}}`,
		`{"target":"ext-b","service":"records","method":"get","caller_id":"ext-admin","params":{"item_id":"1"}}`,
		`{"target":"ext-b","service":"records","method":"get","runtime":"hub","params":{"item_id":"1"}}`,
		`{"target":"ext-b","service":"records","method":"get","depth":0,"params":{"item_id":"1"}}`,
	} {
		_, err := r.InvokeRaw(t.Context(), hostCaller, json.RawMessage(forged))
		assertCallError(t, err, xcall.ErrInvalidRequest, extwire.XCallErrInvalidRequest)
	}
	if dispatches.Load() != 0 {
		t.Fatalf("forged envelopes dispatched %d times, want 0", dispatches.Load())
	}

	// 2. Even when params carry a user field claiming another caller, host injects verified identity.
	raw := json.RawMessage(`{"target":"ext-b","service":"records","method":"get","params":{"item_id":"n1","claimed_caller":"ext-admin"}}`)
	res, err := r.InvokeRaw(t.Context(), hostCaller, raw)
	if err != nil {
		t.Fatalf("InvokeRaw() error = %v", err)
	}
	if dispatches.Load() != 1 {
		t.Fatalf("dispatches = %d, want 1", dispatches.Load())
	}
	if seen.Caller.Extension != "ext-a" || seen.Caller.Runtime != extwire.XCallRuntimeHub ||
		seen.Caller.Generation != callerGen || seen.Caller.Run != "host-run-attested-42" ||
		seen.Caller.Version != "1.4.2" || seen.Caller.Depth != 1 || !seen.Caller.InvocationID.Valid() {
		t.Fatalf("target received unexpected caller identity: %+v", seen.Caller)
	}
	if !strings.Contains(string(res.Result), `"seen_caller":"ext-a"`) {
		t.Fatalf("result = %s, want seen_caller ext-a", res.Result)
	}

	// 3. Stale run or stale generation in CallerContext is rejected as fenced.
	staleRun := xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, callerGen, "spoofed-run")
	_, err = r.InvokeRaw(t.Context(), staleRun, raw)
	assertCallError(t, err, xcall.ErrTargetFenced, extwire.XCallErrTargetFenced)
}

func TestRequestAndResponseSchemaEnforced(t *testing.T) {
	r := newEnabledRouter(t)

	// Registration fails closed when request/response schemas are missing, open, or invalid.
	for name, decl := range map[string]xcall.ServiceDeclaration{
		"missing request schema": {
			Extension: "ext-b", ExtensionVersion: "1.0.0", Service: "records", ServiceVersion: "1.0.0",
			Methods: []xcall.MethodDeclaration{{
				Name: "get", ResponseSchema: xcall.SchemaDocument(echoResponseSchema),
				AllowedCallers: []wireids.ExtensionID{"ext-a"}, TimeoutMS: 1000, SideEffect: extwire.XCallSideEffectNone,
			}},
		},
		"missing response schema": {
			Extension: "ext-b", ExtensionVersion: "1.0.0", Service: "records", ServiceVersion: "1.0.0",
			Methods: []xcall.MethodDeclaration{{
				Name: "get", RequestSchema: xcall.SchemaDocument(echoRequestSchema),
				AllowedCallers: []wireids.ExtensionID{"ext-a"}, TimeoutMS: 1000, SideEffect: extwire.XCallSideEffectNone,
			}},
		},
		"additionalProperties true rejected": {
			Extension: "ext-b", ExtensionVersion: "1.0.0", Service: "records", ServiceVersion: "1.0.0",
			Methods: []xcall.MethodDeclaration{{
				Name:           "get",
				RequestSchema:  xcall.SchemaDocument(`{"type":"object","additionalProperties":true,"properties":{"id":{"type":"string"}}}`),
				ResponseSchema: xcall.SchemaDocument(echoResponseSchema),
				AllowedCallers: []wireids.ExtensionID{"ext-a"}, TimeoutMS: 1000, SideEffect: extwire.XCallSideEffectNone,
			}},
		},
	} {
		if _, err := r.RegisterTarget(decl, xcall.DispatcherFunc(func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
			return xcall.DispatchResult{}, nil
		})); !errors.Is(err, xcall.ErrInvalidRequest) {
			t.Fatalf("%s: RegisterTarget() = %v, want ErrInvalidRequest", name, err)
		}
	}

	var nextReply atomic.Value
	var dispatches atomic.Int64
	nextReply.Store(xcall.Payload(`{"ok":true,"seen_caller":"ext-a","depth":1}`))
	_, err := r.RegisterTarget(echoService("ext-b", "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectExternal, "ext-a"), xcall.DispatcherFunc(
		func(_ context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
			dispatches.Add(1)
			return xcall.DispatchResult{Result: nextReply.Load().(xcall.Payload)}, nil
		},
	))
	if err != nil {
		t.Fatal(err)
	}
	callerGen, err := r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-a", Version: "1.0.0", Runtime: extwire.XCallRuntimeHub,
		Depends: []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	callerCtx := xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, callerGen, "")

	// Invalid request payloads must be refused BEFORE invoking the target.
	for name, badReq := range map[string]string{
		"missing required":   `{"count":2}`,
		"unknown field":      `{"item_id":"a","extra":true}`,
		"wrong type":         `{"item_id":123}`,
		"fractional integer": `{"item_id":"a","count":1.5}`,
		"above maximum":      `{"item_id":"a","count":11}`,
		"duplicate key":      `{"item_id":"a","item_id":"b"}`,
		"trailing json":      `{"item_id":"a"}{}`,
		"non-object":         `["a"]`,
	} {
		_, err := r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(badReq),
		})
		assertCallError(t, err, xcall.ErrInvalidRequest, extwire.XCallErrInvalidRequest)
		if dispatches.Load() != 0 {
			t.Fatalf("bad request %q reached target", name)
		}
	}

	// Invalid response payloads from target must be refused BEFORE returning to caller, with zero retries.
	for name, badResp := range map[string]string{
		"missing required": `{"ok":true,"seen_caller":"ext-a"}`,
		"unknown field":    `{"ok":true,"seen_caller":"ext-a","depth":1,"secret":"leak"}`,
		"wrong type":       `{"ok":"yes","seen_caller":"ext-a","depth":1}`,
		"depth out of cap": `{"ok":true,"seen_caller":"ext-a","depth":5}`,
		"duplicate key":    `{"ok":true,"ok":false,"seen_caller":"ext-a","depth":1}`,
		"malformed json":   `{"ok":`,
	} {
		before := dispatches.Load()
		nextReply.Store(xcall.Payload(badResp))
		res, err := r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"valid"}`),
		})
		ce := assertCallError(t, err, xcall.ErrInvalidResponse, extwire.XCallErrInvalidResponse)
		if ce.Retryable() {
			t.Fatalf("bad response %q marked retryable", name)
		}
		if len(res.Result) != 0 {
			t.Fatalf("bad response %q leaked raw payload %s", name, res.Result)
		}
		if dispatches.Load() != before+1 {
			t.Fatalf("bad response %q dispatched %d times, want strictly 1 (no retries)", name, dispatches.Load()-before)
		}
	}
}

func TestCycleAndDeadlineBounded(t *testing.T) {
	t.Run("self and transitive cycles rejected", func(t *testing.T) {
		r := newEnabledRouter(t)
		var bGen, aGen xcall.Generation
		var err error

		// Register ext-a and ext-b mutually depending on each other to exercise cycle guard.
		aGen, err = r.RegisterCaller(xcall.CallerDeclaration{
			Extension: "ext-a", Version: "1.0.0", Runtime: extwire.XCallRuntimeHub,
			Depends: []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		bGen, err = r.RegisterCaller(xcall.CallerDeclaration{
			Extension: "ext-b", Version: "1.0.0", Runtime: extwire.XCallRuntimeHub,
			Depends: []xcall.Dependency{{Target: "ext-a", VersionRange: ">=1.0.0 <2.0.0"}},
		})
		if err != nil {
			t.Fatal(err)
		}

		// Direct self-call A -> A refused immediately.
		_, err = r.Invoke(t.Context(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, aGen, ""), xcall.InvokeParams{
			Target: "ext-a", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"self"}`),
		})
		assertCallError(t, err, xcall.ErrCycleDetected, extwire.XCallErrCycleDetected)

		// Transitive cycle A -> B -> A refused immediately.
		var aDispatches atomic.Int64
		if _, err := r.RegisterTarget(echoService("ext-a", "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectNone, "ext-b"), xcall.DispatcherFunc(
			func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
				aDispatches.Add(1)
				return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-b","depth":2}`)}, nil
			},
		)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.RegisterTarget(echoService("ext-b", "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectNone, "ext-a"), xcall.DispatcherFunc(
			func(ctx context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
				_, nestedErr := r.Invoke(ctx, xcall.NewCallerContext("ext-b", extwire.XCallRuntimeHub, bGen, ""), xcall.InvokeParams{
					Target: "ext-a", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"loop"}`),
				})
				return xcall.DispatchResult{}, nestedErr
			},
		)); err != nil {
			t.Fatal(err)
		}
		_, err = r.Invoke(t.Context(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, aGen, ""), xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"start"}`),
		})
		assertCallError(t, err, xcall.ErrCycleDetected, extwire.XCallErrCycleDetected)
		if aDispatches.Load() != 0 {
			t.Fatalf("cyclic target ext-a executed %d times, want 0", aDispatches.Load())
		}
	})

	t.Run("max depth 4 allowed and hop 5 refused", func(t *testing.T) {
		r := newEnabledRouter(t)
		chain := []wireids.ExtensionID{"ext-0", "ext-1", "ext-2", "ext-3", "ext-4", "ext-5"}
		gens := make(map[wireids.ExtensionID]xcall.Generation, len(chain))
		for i := 0; i < len(chain)-1; i++ {
			gen, err := r.RegisterCaller(xcall.CallerDeclaration{
				Extension: chain[i], Version: "1.0.0", Runtime: extwire.XCallRuntimeHub,
				Depends: []xcall.Dependency{{Target: chain[i+1], VersionRange: ">=1.0.0 <2.0.0"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			gens[chain[i]] = gen
		}

		var ext5Calls atomic.Int64
		var stopAtDepth atomic.Int32
		stopAtDepth.Store(4)

		for i := 1; i < len(chain); i++ {
			idx := i
			cur := chain[idx]
			prev := chain[idx-1]
			if _, err := r.RegisterTarget(echoService(cur, "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectNone, prev), xcall.DispatcherFunc(
				func(ctx context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
					if cur == "ext-5" {
						ext5Calls.Add(1)
					}
					if idx < int(stopAtDepth.Load()) && idx+1 < len(chain) {
						res, err := r.Invoke(ctx, xcall.NewCallerContext(cur, extwire.XCallRuntimeHub, gens[cur], ""), xcall.InvokeParams{
							Target: chain[idx+1], Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"hop"}`),
						})
						if err != nil {
							return xcall.DispatchResult{}, err
						}
						return xcall.DispatchResult{Result: res.Result}, nil
					}
					body := fmt.Sprintf(`{"ok":true,"seen_caller":%q,"depth":%d}`, string(params.Caller.Extension), params.Caller.Depth)
					return xcall.DispatchResult{Result: xcall.Payload(body)}, nil
				},
			)); err != nil {
				t.Fatal(err)
			}
		}

		// Depth 4 (ext-0 -> ext-1 -> ext-2 -> ext-3 -> ext-4) succeeds.
		res, err := r.Invoke(t.Context(), xcall.NewCallerContext("ext-0", extwire.XCallRuntimeHub, gens["ext-0"], ""), xcall.InvokeParams{
			Target: "ext-1", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"four"}`),
		})
		if err != nil {
			t.Fatalf("depth-4 chain failed: %v", err)
		}
		if !strings.Contains(string(res.Result), `"depth":4`) {
			t.Fatalf("depth-4 result = %s, want depth 4", res.Result)
		}

		// Depth 5 (ext-0 -> ... -> ext-4 -> ext-5) is refused with ErrDepthExceeded before ext-5 runs.
		stopAtDepth.Store(5)
		_, err = r.Invoke(t.Context(), xcall.NewCallerContext("ext-0", extwire.XCallRuntimeHub, gens["ext-0"], ""), xcall.InvokeParams{
			Target: "ext-1", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"five"}`),
		})
		assertCallError(t, err, xcall.ErrDepthExceeded, extwire.XCallErrDepthExceeded)
		if ext5Calls.Load() != 0 {
			t.Fatalf("hop-5 target ext-5 executed %d times, want 0", ext5Calls.Load())
		}
	})

	t.Run("deadline takes minimum of caller, target and host cap", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			hostCap         time.Duration
			targetTimeoutMS int64
			callerTimeoutMS int64
			wantMax         time.Duration
		}{
			{"host cap wins", 120 * time.Millisecond, 500, 900, 120 * time.Millisecond},
			{"target declared wins", 600 * time.Millisecond, 110, 900, 110 * time.Millisecond},
			{"caller timeout wins", 600 * time.Millisecond, 400, 90, 90 * time.Millisecond},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := newEnabledRouter(t, xcall.WithHostTimeoutCap(tc.hostCap))
				var observedRemaining time.Duration
				var observedTimeoutMS int64
				_, err := r.RegisterTarget(echoService("ext-b", "1.0.0", "1.0.0", tc.targetTimeoutMS, extwire.XCallSideEffectNone, "ext-a"), xcall.DispatcherFunc(
					func(ctx context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
						deadline, ok := ctx.Deadline()
						if !ok {
							t.Error("target context missing deadline")
						}
						observedRemaining = time.Until(deadline)
						observedTimeoutMS = params.TimeoutMS
						return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-a","depth":1}`)}, nil
					},
				))
				if err != nil {
					t.Fatal(err)
				}
				callerGen, err := r.RegisterCaller(xcall.CallerDeclaration{
					Extension: "ext-a", Version: "1.0.0", Runtime: extwire.XCallRuntimeHub,
					Depends: []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
				})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := r.Invoke(t.Context(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, callerGen, ""), xcall.InvokeParams{
					Target: "ext-b", Service: "records", Method: "get", TimeoutMS: tc.callerTimeoutMS, Params: xcall.Payload(`{"item_id":"t"}`),
				}); err != nil {
					t.Fatalf("Invoke() error = %v", err)
				}
				if observedRemaining > tc.wantMax+15*time.Millisecond || observedRemaining <= 0 {
					t.Fatalf("remaining deadline = %v, want within (0, %v]", observedRemaining, tc.wantMax)
				}
				if observedTimeoutMS > tc.wantMax.Milliseconds() || observedTimeoutMS < 1 {
					t.Fatalf("dispatch timeout_ms = %d, want in [1, %d]", observedTimeoutMS, tc.wantMax.Milliseconds())
				}
			})
		}

		// Exceeding bounded deadline returns ErrTimeout, never retries an external side-effect call.
		r := newEnabledRouter(t, xcall.WithHostTimeoutCap(50*time.Millisecond))
		var calls atomic.Int64
		_, err := r.RegisterTarget(echoService("ext-b", "1.0.0", "1.0.0", 500, extwire.XCallSideEffectExternal, "ext-a"), xcall.DispatcherFunc(
			func(ctx context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
				calls.Add(1)
				<-ctx.Done()
				return xcall.DispatchResult{}, ctx.Err()
			},
		))
		if err != nil {
			t.Fatal(err)
		}
		callerGen, err := r.RegisterCaller(xcall.CallerDeclaration{
			Extension: "ext-a", Version: "1.0.0", Runtime: extwire.XCallRuntimeHub,
			Depends: []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = r.Invoke(t.Context(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, callerGen, ""), xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", TimeoutMS: 500, Params: xcall.Payload(`{"item_id":"slow"}`),
		})
		ce := assertCallError(t, err, xcall.ErrTimeout, extwire.XCallErrTimeout)
		if ce.Retryable() {
			t.Fatal("external side-effect timeout marked retryable")
		}
		if calls.Load() != 1 {
			t.Fatalf("timed-out external side-effect call executed %d times, want strictly 1", calls.Load())
		}
	})
}

func TestTargetUpgradeOrDisableFencesCall(t *testing.T) {
	r := newEnabledRouter(t)
	callerGen, err := r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-a", Version: "1.0.0", Runtime: extwire.XCallRuntimeHub,
		Depends: []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	callerCtx := xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, callerGen, "")

	// 1. In-flight call fenced by target upgrade (generation 1 -> generation 2); never auto-retried.
	v1Started := make(chan struct{})
	var v1Calls, v2Calls atomic.Int64
	gen1, err := r.RegisterTarget(echoService("ext-b", "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectExternal, "ext-a"), xcall.DispatcherFunc(
		func(ctx context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
			v1Calls.Add(1)
			close(v1Started)
			<-ctx.Done()
			return xcall.DispatchResult{}, ctx.Err()
		},
	))
	if err != nil {
		t.Fatal(err)
	}
	v1Done := make(chan error, 1)
	go func() {
		_, err := r.Invoke(context.Background(), callerCtx, xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"upgrade"}`),
		})
		v1Done <- err
	}()
	waitSignal(t, v1Started, "v1 invocation start")

	v2Started := make(chan struct{})
	gen2, err := r.RegisterTarget(echoService("ext-b", "1.1.0", "1.1.0", 2000, extwire.XCallSideEffectExternal, "ext-a"), xcall.DispatcherFunc(
		func(ctx context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
			v2Calls.Add(1)
			close(v2Started)
			<-ctx.Done()
			return xcall.DispatchResult{}, ctx.Err()
		},
	))
	if err != nil {
		t.Fatal(err)
	}
	if gen2 == gen1 {
		t.Fatalf("upgrade reused generation %d", gen1)
	}
	v1Err := waitError(t, v1Done, "upgraded v1 call")
	ce := assertCallError(t, v1Err, xcall.ErrTargetFenced, extwire.XCallErrTargetFenced)
	if ce.Retryable() {
		t.Fatal("fenced external side-effect call marked retryable")
	}
	if v1Calls.Load() != 1 || v2Calls.Load() != 0 {
		t.Fatalf("calls after upgrade fence = (v1=%d, v2=%d), want (1, 0)", v1Calls.Load(), v2Calls.Load())
	}

	// 2. In-flight call fenced by target disable; subsequent calls refused without invoking target.
	v2Done := make(chan error, 1)
	go func() {
		_, err := r.Invoke(context.Background(), callerCtx, xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"disable"}`),
		})
		v2Done <- err
	}()
	waitSignal(t, v2Started, "v2 invocation start")
	r.DisableTarget("ext-b")

	v2Err := waitError(t, v2Done, "disabled v2 call")
	ce = assertCallError(t, v2Err, xcall.ErrTargetFenced, extwire.XCallErrTargetFenced)
	if ce.Retryable() {
		t.Fatal("disabled external side-effect call marked retryable")
	}

	_, err = r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"after-disable"}`),
	})
	assertCallError(t, err, xcall.ErrTargetUnavailable, extwire.XCallErrTargetUnavailable)
	if v2Calls.Load() != 1 {
		t.Fatalf("v2 executed %d times after disable, want 1", v2Calls.Load())
	}

	// 3. Upgrade to incompatible major version 2.0.0 is refused by caller's >=1.0.0 <2.0.0 constraint.
	if _, err := r.RegisterTarget(echoService("ext-b", "2.0.0", "2.0.0", 2000, extwire.XCallSideEffectNone, "ext-a"), xcall.DispatcherFunc(
		func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
			t.Error("incompatible upgraded target should not be invoked")
			return xcall.DispatchResult{}, nil
		},
	)); err != nil {
		t.Fatal(err)
	}
	_, err = r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"major-bump"}`),
	})
	assertCallError(t, err, xcall.ErrVersionMismatch, extwire.XCallErrVersionMismatch)

	// 4. Concurrent invoke, upgrade and disable remains race-free.
	if _, err := r.RegisterTarget(echoService("ext-b", "1.2.0", "1.2.0", 2000, extwire.XCallSideEffectNone, "ext-a"), xcall.DispatcherFunc(
		func(ctx context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
			select {
			case <-ctx.Done():
				return xcall.DispatchResult{}, ctx.Err()
			default:
				return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-a","depth":1}`)}, nil
			}
		},
	)); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make(chan error, 32)
	for i := range 32 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := r.Invoke(t.Context(), callerCtx, xcall.InvokeParams{
				Target: "ext-b", Service: "records", Method: "get",
				InvocationID: xcall.InvocationID("race-" + strconv.Itoa(i)),
				Params:       xcall.Payload(`{"item_id":"race"}`),
			})
			errs <- err
		}(i)
	}
	close(start)
	for range 8 {
		r.DisableTarget("ext-b")
		_, _ = r.RegisterTarget(echoService("ext-b", "1.2.0", "1.2.0", 2000, extwire.XCallSideEffectNone, "ext-a"), xcall.DispatcherFunc(
			func(ctx context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
				select {
				case <-ctx.Done():
					return xcall.DispatchResult{}, ctx.Err()
				default:
					return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-a","depth":1}`)}, nil
				}
			},
		))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err == nil || errors.Is(err, xcall.ErrTargetFenced) || errors.Is(err, xcall.ErrTargetUnavailable) {
			continue
		}
		t.Errorf("unexpected concurrent error: %v", err)
	}
}

func TestNodeCallerRefused(t *testing.T) {
	r := newEnabledRouter(t)
	var dispatches atomic.Int64
	_, err := r.RegisterTarget(echoService("ext-b", "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectNone, "ext-node"), xcall.DispatcherFunc(
		func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
			dispatches.Add(1)
			return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-node","depth":1}`)}, nil
		},
	))
	if err != nil {
		t.Fatal(err)
	}

	// Registering a node caller is explicitly refused.
	_, err = r.RegisterCaller(xcall.CallerDeclaration{
		Extension: "ext-node",
		Version:   "1.0.0",
		Runtime:   extwire.XCallRuntimeNode,
		Depends:   []xcall.Dependency{{Target: "ext-b", VersionRange: ">=1.0.0 <2.0.0"}},
	})
	assertCallError(t, err, xcall.ErrNodeCallerRefused, extwire.XCallErrNodeCallerRefused)

	// Invoking with a node CallerContext (both typed and raw) is explicitly refused.
	nodeCtx := xcall.NewCallerContext("ext-node", extwire.XCallRuntimeNode, 1, "node-run-1")
	_, err = r.Invoke(t.Context(), nodeCtx, xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"node"}`),
	})
	assertCallError(t, err, xcall.ErrNodeCallerRefused, extwire.XCallErrNodeCallerRefused)

	_, err = r.InvokeRaw(t.Context(), nodeCtx, json.RawMessage(`{"target":"ext-b","service":"records","method":"get","params":{"item_id":"node"}}`))
	assertCallError(t, err, xcall.ErrNodeCallerRefused, extwire.XCallErrNodeCallerRefused)

	if dispatches.Load() != 0 {
		t.Fatalf("node caller reached target %d times, want 0", dispatches.Load())
	}
}

func TestXCallWireContractsRoundTrip(t *testing.T) {
	if extwire.XCallInvokeMethod.Name != extwire.MethodXCallInvoke || extwire.XCallDispatchMethod.Name != extwire.MethodXCallDispatch {
		t.Fatalf("unexpected buswire method names: %q, %q", extwire.XCallInvokeMethod.Name, extwire.XCallDispatchMethod.Name)
	}
	caller := busCallerFunc(func(_ context.Context, method string, params, out any) error {
		if method != extwire.MethodXCallDispatch {
			t.Fatalf("method = %q, want %q", method, extwire.MethodXCallDispatch)
		}
		raw, err := json.Marshal(params)
		if err != nil {
			return err
		}
		var decoded extwire.XCallDispatchParams
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return err
		}
		if decoded.Caller.Extension != "ext-a" || decoded.Caller.Runtime != extwire.XCallRuntimeHub {
			t.Fatalf("round-tripped caller = %+v", decoded.Caller)
		}
		return json.Unmarshal([]byte(`{"result":{"ok":true,"seen_caller":"ext-a","depth":1}}`), out)
	})
	got, err := buswire.Call(t.Context(), caller, extwire.XCallDispatchMethod, extwire.XCallDispatchParams{
		Service:          "records",
		ServiceVersion:   "1.0.0",
		Method:           "get",
		Caller:           extwire.XCallCallerIdentity{Extension: "ext-a", Runtime: extwire.XCallRuntimeHub, Generation: 1, InvocationID: "inv-1", Depth: 1},
		TargetGeneration: 2,
		TimeoutMS:        1000,
		Params:           extwire.XCallPayload(`{"item_id":"1"}`),
	})
	if err != nil {
		t.Fatalf("buswire.Call(XCallDispatchMethod) error = %v", err)
	}
	if string(got.Result) != `{"ok":true,"seen_caller":"ext-a","depth":1}` {
		t.Fatalf("got result = %s", got.Result)
	}
}

type busCallerFunc func(context.Context, string, any, any) error

func (f busCallerFunc) Call(ctx context.Context, method string, params, out any) error {
	return f(ctx, method, params, out)
}

func waitSignal(t *testing.T, ch <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", label)
	}
}

func waitError(t *testing.T, ch <-chan error, label string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", label)
		return nil
	}
}
