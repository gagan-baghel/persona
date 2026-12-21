package xcall_test

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extmgr/xcall"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func registerBridgeCaller(t *testing.T, r *xcall.Router, ext wireids.ExtensionID, deps ...wireids.ExtensionID) xcall.Generation {
	t.Helper()
	decl := xcall.CallerDeclaration{Extension: ext, Version: "1.0.0", Runtime: extwire.XCallRuntimeHub}
	for _, dep := range deps {
		decl.Depends = append(decl.Depends, xcall.Dependency{Target: dep, VersionRange: ">=1.0.0 <2.0.0"})
	}
	gen, err := r.RegisterCaller(decl)
	if err != nil {
		t.Fatalf("RegisterCaller(%s) = %v", ext, err)
	}
	return gen
}

func registerBridgeTarget(t *testing.T, r *xcall.Router, ext, caller wireids.ExtensionID, dispatcher xcall.Dispatcher) {
	t.Helper()
	if _, err := r.RegisterTarget(echoService(ext, "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectNone, caller), dispatcher); err != nil {
		t.Fatalf("RegisterTarget(%s) = %v", ext, err)
	}
}

// TestBridgeCycleAcrossFreshContext proves that A -> B -> A is detected even
// when B calls back through a brand-new context, both with the host call_token
// and when the token is omitted (the sole in-flight dispatch is inherited).
func TestBridgeCycleAcrossFreshContext(t *testing.T) {
	for _, withToken := range []bool{true, false} {
		name := "without_token"
		if withToken {
			name = "with_token"
		}
		t.Run(name, func(t *testing.T) {
			r := newEnabledRouter(t)
			genA := registerBridgeCaller(t, r, "ext-a", "ext-b")
			genB := registerBridgeCaller(t, r, "ext-b", "ext-a")

			var aDispatches atomic.Int64
			registerBridgeTarget(t, r, "ext-a", "ext-b", xcall.DispatcherFunc(
				func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
					aDispatches.Add(1)
					return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-b","depth":2}`)}, nil
				},
			))
			registerBridgeTarget(t, r, "ext-b", "ext-a", xcall.DispatcherFunc(
				func(_ context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
					token := xcall.CallToken("")
					if withToken {
						token = params.CallToken
					}
					_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-b", extwire.XCallRuntimeHub, genB, "run-b"), xcall.InvokeParams{
						Target: "ext-a", Service: "records", Method: "get",
						Params:    xcall.Payload(`{"item_id":"loop"}`),
						CallToken: token,
					})
					return xcall.DispatchResult{}, err
				},
			))

			_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, genA, "run-a"), xcall.InvokeParams{
				Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"start"}`),
			})
			assertCallError(t, err, xcall.ErrCycleDetected, extwire.XCallErrCycleDetected)
			if aDispatches.Load() != 0 {
				t.Fatalf("cyclic target ext-a executed %d times, want 0", aDispatches.Load())
			}
		})
	}
}

// TestBridgeDepthAcrossFreshContext proves the 4-hop limit holds when every
// hop crosses a fresh process boundary via the host call_token.
func TestBridgeDepthAcrossFreshContext(t *testing.T) {
	chain := []wireids.ExtensionID{"ext-0", "ext-1", "ext-2", "ext-3", "ext-4", "ext-5"}
	for _, stopAt := range []int{4, 5} {
		stopAt := stopAt
		t.Run("stop_at_"+strconv.Itoa(stopAt), func(t *testing.T) {
			r := newEnabledRouter(t)
			gens := make(map[wireids.ExtensionID]xcall.Generation, len(chain))
			for i := 0; i < len(chain)-1; i++ {
				gens[chain[i]] = registerBridgeCaller(t, r, chain[i], chain[i+1])
			}
			var ext5Calls atomic.Int64
			for i := 1; i < len(chain); i++ {
				idx := i
				cur := chain[idx]
				prev := chain[idx-1]
				registerBridgeTarget(t, r, cur, prev, xcall.DispatcherFunc(
					func(_ context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
						if cur == "ext-5" {
							ext5Calls.Add(1)
						}
						if idx < stopAt && idx+1 < len(chain) {
							res, err := r.Invoke(context.Background(), xcall.NewCallerContext(cur, extwire.XCallRuntimeHub, gens[cur], "run-"+string(cur)), xcall.InvokeParams{
								Target: chain[idx+1], Service: "records", Method: "get",
								Params:    xcall.Payload(`{"item_id":"hop"}`),
								CallToken: params.CallToken,
							})
							if err != nil {
								return xcall.DispatchResult{}, err
							}
							return xcall.DispatchResult{Result: res.Result}, nil
						}
						body := xcall.Payload(`{"ok":true,"seen_caller":"` + string(cur) + `","depth":` + strconv.Itoa(params.Caller.Depth) + `}`)
						return xcall.DispatchResult{Result: body}, nil
					},
				))
			}

			_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-0", extwire.XCallRuntimeHub, gens["ext-0"], "run-0"), xcall.InvokeParams{
				Target: "ext-1", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"start"}`),
			})
			if stopAt == 4 {
				if err != nil {
					t.Fatalf("depth-4 chain failed: %v", err)
				}
				if ext5Calls.Load() != 0 {
					t.Fatalf("ext-5 executed %d times in a depth-4 chain, want 0", ext5Calls.Load())
				}
				return
			}
			assertCallError(t, err, xcall.ErrDepthExceeded, extwire.XCallErrDepthExceeded)
			if ext5Calls.Load() != 0 {
				t.Fatalf("hop-5 target ext-5 executed %d times, want 0", ext5Calls.Load())
			}
		})
	}
}

// TestBridgeRejectsForgedStolenAndEndedTokens covers every token binding rule.
func TestBridgeRejectsForgedStolenAndEndedTokens(t *testing.T) {
	t.Run("forged", func(t *testing.T) {
		r := newEnabledRouter(t)
		genA := registerBridgeCaller(t, r, "ext-a", "ext-b")
		genB := registerBridgeCaller(t, r, "ext-b", "ext-a")
		registerBridgeTarget(t, r, "ext-a", "ext-b", okDispatcher())
		registerBridgeTarget(t, r, "ext-b", "ext-a", xcall.DispatcherFunc(
			func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
				_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-b", extwire.XCallRuntimeHub, genB, "run-b"), xcall.InvokeParams{
					Target: "ext-a", Service: "records", Method: "get",
					Params: xcall.Payload(`{"item_id":"x"}`), CallToken: "forged_token_123",
				})
				return xcall.DispatchResult{}, err
			},
		))
		_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, genA, "run-a"), xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"start"}`),
		})
		assertCallError(t, err, xcall.ErrCallTokenInvalid, extwire.XCallErrCallTokenInvalid)
	})

	t.Run("stolen_by_other_extension", func(t *testing.T) {
		r := newEnabledRouter(t)
		genA := registerBridgeCaller(t, r, "ext-a", "ext-b")
		genC := registerBridgeCaller(t, r, "ext-c", "ext-a")
		// ext-a allows ext-b and ext-c, so only the token binding can reject.
		if _, err := r.RegisterTarget(echoService("ext-a", "1.0.0", "1.0.0", 2000, extwire.XCallSideEffectNone, "ext-b", "ext-c"), okDispatcher()); err != nil {
			t.Fatal(err)
		}
		registerBridgeTarget(t, r, "ext-b", "ext-a", xcall.DispatcherFunc(
			func(_ context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
				_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-c", extwire.XCallRuntimeHub, genC, "run-c"), xcall.InvokeParams{
					Target: "ext-a", Service: "records", Method: "get",
					Params: xcall.Payload(`{"item_id":"x"}`), CallToken: params.CallToken,
				})
				return xcall.DispatchResult{}, err
			},
		))
		_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, genA, "run-a"), xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"start"}`),
		})
		assertCallError(t, err, xcall.ErrCallTokenInvalid, extwire.XCallErrCallTokenInvalid)
	})

	t.Run("ended_replay", func(t *testing.T) {
		r := newEnabledRouter(t)
		genA := registerBridgeCaller(t, r, "ext-a", "ext-b")
		genB := registerBridgeCaller(t, r, "ext-b", "ext-a")
		var endedToken atomic.Value
		registerBridgeTarget(t, r, "ext-a", "ext-b", okDispatcher())
		registerBridgeTarget(t, r, "ext-b", "ext-a", xcall.DispatcherFunc(
			func(_ context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
				endedToken.Store(string(params.CallToken))
				return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-a","depth":1}`)}, nil
			},
		))
		if _, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, genA, "run-a"), xcall.InvokeParams{
			Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"start"}`),
		}); err != nil {
			t.Fatalf("initial call = %v", err)
		}
		token, _ := endedToken.Load().(string)
		if token == "" {
			t.Fatal("dispatcher observed an empty call_token")
		}
		_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-b", extwire.XCallRuntimeHub, genB, "run-b"), xcall.InvokeParams{
			Target: "ext-a", Service: "records", Method: "get",
			Params: xcall.Payload(`{"item_id":"replay"}`), CallToken: xcall.CallToken(token),
		})
		assertCallError(t, err, xcall.ErrCallTokenInvalid, extwire.XCallErrCallTokenInvalid)
	})
}

// TestBridgeAmbiguousOmissionRequiresToken proves that a caller with several
// concurrent in-flight dispatches cannot omit call_token to reset depth.
func TestBridgeAmbiguousOmissionRequiresToken(t *testing.T) {
	r := newEnabledRouter(t)
	genA := registerBridgeCaller(t, r, "ext-a", "ext-b")
	genB := registerBridgeCaller(t, r, "ext-b", "ext-a")
	registerBridgeTarget(t, r, "ext-a", "ext-b", okDispatcher())

	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	registerBridgeTarget(t, r, "ext-b", "ext-a", xcall.DispatcherFunc(
		func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
			entered <- struct{}{}
			<-release
			return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-a","depth":1}`)}, nil
		},
	))

	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, genA, "run-a"), xcall.InvokeParams{
				Target: "ext-b", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"start"}`),
			})
			errs <- err
		}()
	}
	<-entered
	<-entered

	_, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-b", extwire.XCallRuntimeHub, genB, "run-b"), xcall.InvokeParams{
		Target: "ext-a", Service: "records", Method: "get", Params: xcall.Payload(`{"item_id":"ambiguous"}`),
	})
	assertCallError(t, err, xcall.ErrCallTokenRequired, extwire.XCallErrCallTokenRequired)

	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent dispatch failed: %v", err)
		}
	}
}

// TestBridgeInheritsParentDeadline proves a nested call is bounded by the
// remaining deadline of the dispatch it continues.
func TestBridgeInheritsParentDeadline(t *testing.T) {
	r := newEnabledRouter(t, xcall.WithHostTimeoutCap(120*time.Millisecond))
	genA := registerBridgeCaller(t, r, "ext-a", "ext-b")
	genB := registerBridgeCaller(t, r, "ext-b", "ext-c")

	observed := make(chan time.Duration, 1)
	registerBridgeTarget(t, r, "ext-c", "ext-b", xcall.DispatcherFunc(
		func(ctx context.Context, _ wireids.ExtensionID, _ xcall.DispatchParams) (xcall.DispatchResult, error) {
			deadline, ok := ctx.Deadline()
			if !ok {
				t.Error("nested target context missing deadline")
				observed <- 0
				return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-b","depth":2}`)}, nil
			}
			observed <- time.Until(deadline)
			return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-b","depth":2}`)}, nil
		},
	))
	registerBridgeTarget(t, r, "ext-b", "ext-a", xcall.DispatcherFunc(
		func(_ context.Context, _ wireids.ExtensionID, params xcall.DispatchParams) (xcall.DispatchResult, error) {
			res, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-b", extwire.XCallRuntimeHub, genB, "run-b"), xcall.InvokeParams{
				Target: "ext-c", Service: "records", Method: "get", TimeoutMS: 5000,
				Params: xcall.Payload(`{"item_id":"nested"}`), CallToken: params.CallToken,
			})
			if err != nil {
				return xcall.DispatchResult{}, err
			}
			return xcall.DispatchResult{Result: res.Result}, nil
		},
	))

	if _, err := r.Invoke(context.Background(), xcall.NewCallerContext("ext-a", extwire.XCallRuntimeHub, genA, "run-a"), xcall.InvokeParams{
		Target: "ext-b", Service: "records", Method: "get", TimeoutMS: 5000, Params: xcall.Payload(`{"item_id":"start"}`),
	}); err != nil {
		t.Fatalf("parent call = %v", err)
	}
	remaining := <-observed
	if remaining <= 0 || remaining > 150*time.Millisecond {
		t.Fatalf("nested remaining deadline = %v, want within (0, 150ms] (parent host cap 120ms)", remaining)
	}
}

func okDispatcher() xcall.Dispatcher {
	return xcall.DispatcherFunc(func(context.Context, wireids.ExtensionID, xcall.DispatchParams) (xcall.DispatchResult, error) {
		return xcall.DispatchResult{Result: xcall.Payload(`{"ok":true,"seen_caller":"ext-a","depth":1}`)}, nil
	})
}
