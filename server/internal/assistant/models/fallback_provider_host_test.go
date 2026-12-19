package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/spendcap"
)

func TestFallbackProviderCRUDCycleAndNodeExclusion(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	lim := spendcap.New()
	spendcap.SwapDefaultForTest(t, lim)
	s := newServiceOn(t, f, newMemStoreL3())

	k1, _ := s.SealKey("k-fb-1")
	k2, _ := s.SealKey("k-fb-2")
	putLaunchers(t, s,
		StoredLauncher{KeySealed: k1, ManagedLauncher: proto.ManagedLauncher{
			Name: "gw-one", Kind: "api", BaseURL: "https://gw-one.example", Model: "m1",
		}},
		StoredLauncher{KeySealed: k2, ManagedLauncher: proto.ManagedLauncher{
			Name: "gw-two", Kind: "api", BaseURL: "https://gw-two.example", Model: "m2",
		}},
	)

	// Reject unsupported base_url on fallback provider.
	rec := doJSON(t, f.mux, http.MethodPost, "/api/v1/launchers", map[string]any{
		"name":      "bad-fb",
		"kind":      proto.KindFallback,
		"base_url":  "https://should-reject.example",
		"fallbacks": []map[string]string{{"provider": "gw-one", "model": "m1"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported field status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}

	// Create valid fallback provider fb-a -> [gw-one, gw-two].
	rec = doJSON(t, f.mux, http.MethodPost, "/api/v1/launchers", map[string]any{
		"name":         "fb-a",
		"display_name": "Auto Fast",
		"kind":         proto.KindFallback,
		"fallbacks": []map[string]string{
			{"provider": "gw-one", "model": "m1", "effort": "off"},
			{"provider": "launcher.gw-two", "model": "m2", "effort": "low"},
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create fb-a status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}

	// Node push and machine launcher lists must exclude virtual fallback providers.
	stored := s.StoredLaunchers(ctx)
	nodeList, err := s.NodeLaunchers(stored)
	if err != nil {
		t.Fatalf("NodeLaunchers: %v", err)
	}
	if slices.ContainsFunc(nodeList, func(l proto.ManagedLauncher) bool { return l.Name == "fb-a" }) {
		t.Fatal("NodeLaunchers must exclude kind: fallback provider")
	}
	cat, leg, err := s.NodeLaunchersFor(ctx, stored, nil, "m1")
	if err != nil {
		t.Fatalf("NodeLaunchersFor: %v", err)
	}
	if slices.ContainsFunc(cat, func(l proto.ManagedLauncher) bool { return l.Name == "fb-a" }) ||
		slices.ContainsFunc(leg, func(l proto.ManagedLauncher) bool { return l.Name == "fb-a" }) {
		t.Fatal("NodeLaunchersFor must exclude kind: fallback provider")
	}
	machineList, _ := s.MachineLaunchersFrom(ctx, "m1", MachineLauncherListing{}, false)
	if slices.ContainsFunc(machineList, func(l proto.Launcher) bool { return l.Name == "fb-a" }) {
		t.Fatal("MachineLaunchersFrom must exclude kind: fallback provider")
	}

	// Deleting a target referenced by fb-a must fail with 409 In Use.
	rec = doJSON(t, f.mux, http.MethodDelete, "/api/v1/launchers/gw-one", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("delete referenced target status = %d body=%s, want 409", rec.Code, rec.Body.String())
	}

	// Create fb-b -> [fb-a], then reject cyclic update fb-a -> [fb-b].
	rec = doJSON(t, f.mux, http.MethodPost, "/api/v1/launchers", map[string]any{
		"name":      "fb-b",
		"kind":      proto.KindFallback,
		"fallbacks": []map[string]string{{"provider": "fb-a"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create fb-b status = %d body=%s, want 200", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, f.mux, http.MethodPut, "/api/v1/launchers/fb-a", map[string]any{
		"kind":      proto.KindFallback,
		"fallbacks": []map[string]string{{"provider": "fb-b"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cyclic update status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}

	// Reject converting existing api provider into kind: fallback.
	rec = doJSON(t, f.mux, http.MethodPut, "/api/v1/launchers/gw-one", map[string]any{
		"kind":      proto.KindFallback,
		"fallbacks": []map[string]string{{"provider": "gw-two"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("kind conversion status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
}

func TestFallbackProviderDirectAPISingleRequestDegradationAndChainProbe(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	lim := spendcap.New()
	spendcap.SwapDefaultForTest(t, lim)
	s := newServiceOn(t, f, newMemStoreL3())

	var gw1Hits, gw2Hits atomic.Int32
	var gw1Mode atomic.Int32 // 0 = 429 quota, 1 = 400 model_not_found
	gw1Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gw1Hits.Add(1)
		if gw1Mode.Load() == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","code":"model_not_found","message":"model not found"}}`))
			return
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"busy"}}`))
	}))
	defer gw1Srv.Close()

	gw2Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gw2Hits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m2", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "ok-from-gw2"}},
		})
	}))
	defer gw2Srv.Close()

	k1, _ := s.SealKey("key-gw1-unique")
	k2, _ := s.SealKey("key-gw2-unique")
	putLaunchers(t, s,
		StoredLauncher{KeySealed: k1, ManagedLauncher: proto.ManagedLauncher{
			Name: "gw1", Kind: "api", BaseURL: gw1Srv.URL, Model: "m1",
		}},
		StoredLauncher{KeySealed: k2, ManagedLauncher: proto.ManagedLauncher{
			Name: "gw2", Kind: "api", BaseURL: gw2Srv.URL, Model: "m2",
		}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "auto-bg", Kind: proto.KindFallback,
			Fallbacks: []proto.FallbackTarget{
				{Provider: "launcher.gw1", Model: "m1"},
				{Provider: "launcher.gw2", Model: "m2"},
			},
		}},
	)

	// Verify POST /api/v1/launchers/test probes the chain and reports both target outcomes.
	rec := doJSON(t, f.mux, http.MethodPost, "/api/v1/launchers/test", map[string]any{"name": "auto-bg"})
	if rec.Code != http.StatusOK {
		t.Fatalf("chain test HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var probeResp struct {
		OK           bool             `json:"ok"`
		ActiveTarget string           `json:"active_target"`
		Targets      []map[string]any `json:"targets"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probeResp); err != nil {
		t.Fatalf("decode chain test: %v", err)
	}
	if !probeResp.OK || probeResp.ActiveTarget != "launcher.gw2" || len(probeResp.Targets) != 2 {
		t.Fatalf("unexpected chain probe: %+v", probeResp)
	}
	if probeResp.Targets[0]["ok"] != false || probeResp.Targets[1]["ok"] != true {
		t.Fatalf("unexpected per-target probe results: %+v", probeResp.Targets)
	}

	// Reset hit counters and bind kb to the composite fallback provider.
	gw1Hits.Store(0)
	gw2Hits.Store(0)
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.auto-bg"}); err != nil {
		t.Fatalf("SaveModelRecord kb: %v", err)
	}

	client := s.PurposeModel("kb.project")
	// Call 1: gw1 returns 429 (sets per-model ai gate hold), same request degrades straight to gw2.
	got, err := client.Complete(ctx, "", "hello", 32)
	if err != nil || got != "ok-from-gw2" {
		t.Fatalf("call 1 = %q, err = %v; want ok-from-gw2", got, err)
	}
	if gw1Hits.Load() != 1 || gw2Hits.Load() != 1 {
		t.Fatalf("call 1 hits: gw1=%d gw2=%d, want 1/1", gw1Hits.Load(), gw2Hits.Load())
	}

	// Call 2: while gw1/m1 is actively held, request skips gw1 completely and hits gw2 directly.
	got, err = client.Complete(ctx, "", "second", 32)
	if err != nil || got != "ok-from-gw2" {
		t.Fatalf("call 2 = %q, err = %v; want ok-from-gw2", got, err)
	}
	if gw1Hits.Load() != 1 || gw2Hits.Load() != 2 {
		t.Fatalf("call 2 hits: gw1=%d gw2=%d, want 1/2 (gw1 skipped while held)", gw1Hits.Load(), gw2Hits.Load())
	}

	// Verify model_unavailable on a fresh target trips terminal cooldown and still degrades same request.
	gw1Mode.Store(1)
	k3, _ := s.SealKey("key-gw3-unique")
	putLaunchers(t, s,
		StoredLauncher{KeySealed: k3, ManagedLauncher: proto.ManagedLauncher{
			Name: "gw3", Kind: "api", BaseURL: gw1Srv.URL, Model: "missing-model",
		}},
		StoredLauncher{KeySealed: k2, ManagedLauncher: proto.ManagedLauncher{
			Name: "gw2", Kind: "api", BaseURL: gw2Srv.URL, Model: "m2",
		}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "auto-bg", Kind: proto.KindFallback,
			Fallbacks: []proto.FallbackTarget{
				{Provider: "launcher.gw3", Model: "missing-model"},
				{Provider: "launcher.gw2", Model: "m2"},
			},
		}},
	)
	got, err = client.Complete(ctx, "", "third", 32)
	if err != nil || got != "ok-from-gw2" {
		t.Fatalf("call 3 (model_not_found degrade) = %q, err = %v", got, err)
	}
	if !s.terminalCooldown.CoolingDown(terminalCooldownKey{Provider: "launcher.gw3", Model: "missing-model"}) {
		t.Fatal("expected gw3/missing-model to enter terminal cooldown")
	}
	_ = ai.HeldActive(ai.Config{})
}

func TestFallbackProviderLauncherResolutionAndLimitHandoff(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	mid := "server"
	f.launcherList = []proto.Launcher{
		{Name: "primary-cli", Agent: "codex", Model: "m-prim"},
		{Name: "backup-cli", Agent: "codex", Model: "m-back"},
	}
	lim := spendcap.New()
	spendcap.SwapDefaultForTest(t, lim)
	s := newServiceOn(t, f, newMemStoreL3())
	putLaunchers(t, s, StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
		Name: "auto-code", Kind: proto.KindFallback,
		Fallbacks: []proto.FallbackTarget{
			{Provider: "launcher.primary-cli", Model: "m-prim", Effort: "high"},
			{Provider: "launcher.backup-cli", Model: "m-back", Effort: "medium"},
		},
	}})
	if err := s.SaveModelRecord(ctx, "assistant", 0, assistantwire.ModelBinding{Provider: "launcher.auto-code"}); err != nil {
		t.Fatalf("SaveModelRecord assistant: %v", err)
	}

	// Mark primary-cli failing so ApplyModel resolves straight to backup-cli.
	resets := time.Now().Add(time.Hour)
	s.RecordHealth(ctx, mid, "primary-cli", HealthResult{
		Ok: false, Kind: ErrKindUsageLimit, Err: "usage limit reached", ResetsAt: &resets,
	})
	params := map[string]any{"machine_id": mid}
	if err := s.ApplyModel(ctx, "assistant", params); err != nil {
		t.Fatalf("ApplyModel: %v", err)
	}
	if params["launcher"] != "backup-cli" || params["model"] != "m-back" || params["effort"] != "medium" {
		t.Fatalf("resolved params = %+v, want backup-cli / m-back / medium", params)
	}

	// LimitFallbackOrder expands fallback providers into underlying concrete launcher names.
	order := s.LimitFallbackOrder(ctx, ConversationExecution{Machine: mid, Launcher: "primary-cli"}, []string{"auto-code"}, true, false, 8, nil)
	if !slices.Contains(order, "backup-cli") {
		t.Fatalf("LimitFallbackOrder = %v, want backup-cli included", order)
	}
	// Strictly forward: from backup-cli, primary-cli must NOT be offered backwards.
	backOrder := s.LimitFallbackOrder(ctx, ConversationExecution{Machine: mid, Launcher: "backup-cli"}, []string{"auto-code"}, true, false, 8, nil)
	if slices.Contains(backOrder, "primary-cli") {
		t.Fatalf("LimitFallbackOrder(backup-cli) = %v, must not include earlier primary-cli", backOrder)
	}
	// Explicit disablement (no configured limitFallbacks, automatic=false) must NOT reauthorize a backup.
	allowed, known := s.LimitFallbackStillAllowed(ctx,
		ConversationExecution{Machine: mid, Launcher: "primary-cli"},
		ConversationExecution{Machine: mid, Launcher: "backup-cli"},
		proto.Session{},
	)
	if !known || allowed {
		t.Fatalf("LimitFallbackStillAllowed(disabled) = (%v,%v), want (false,true)", allowed, known)
	}

	// ExecDeclOf must exclude kind: fallback from channels and machine readiness.
	decl := s.ExecDeclOf(ctx, true, "", nil)
	if _, leaked := decl.Channels["auto-code"]; leaked {
		t.Fatalf("ExecDeclOf leaked fallback provider auto-code into Channels")
	}
}

func TestFallbackProviderGuardsSpendCapReviewPlanAndPutImpact(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	f.launcherList = []proto.Launcher{{Name: "codex-cli", Agent: "codex", Model: "m-cli"}}

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"claude-test","stop_reason":"end_turn","content":[{"type":"text","text":"once"}],"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer okSrv.Close()

	lim := spendcap.New()
	spendcap.SwapDefaultForTest(t, lim)
	s := newServiceOn(t, f, newMemStoreL3())
	k1, _ := s.SealKey("k-guard-1")
	putLaunchers(t, s,
		StoredLauncher{KeySealed: k1, ManagedLauncher: proto.ManagedLauncher{
			Name: "paid-gw", Kind: "api", BaseURL: okSrv.URL, Model: "claude-test",
		}},
		StoredLauncher{ManagedLauncher: proto.ManagedLauncher{
			Name: "cli-only", Kind: "launcher", Agent: "codex", Model: "m-cli",
		}},
	)

	// Reject unknown target and unknown legacy.* on POST.
	rec := doJSON(t, f.mux, http.MethodPost, "/api/v1/launchers", map[string]any{
		"name":      "bad-missing",
		"kind":      proto.KindFallback,
		"fallbacks": []map[string]string{{"provider": "does-not-exist"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown target status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, f.mux, http.MethodPost, "/api/v1/launchers", map[string]any{
		"name":      "bad-legacy",
		"kind":      proto.KindFallback,
		"fallbacks": []map[string]string{{"provider": "legacy.typo"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown legacy status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}

	// Create valid fallback provider auto-paid -> [paid-gw].
	rec = doJSON(t, f.mux, http.MethodPost, "/api/v1/launchers", map[string]any{
		"name":      "auto-paid",
		"kind":      proto.KindFallback,
		"fallbacks": []map[string]string{{"provider": "paid-gw", "model": "claude-test"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("create auto-paid status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Metered classification and Claude API warning propagate through kind: fallback.
	if !s.IsAPILauncher(ctx, "auto-paid") || !s.IsAPIProvider(ctx, "launcher.auto-paid") {
		t.Fatal("expected IsAPILauncher / IsAPIProvider true for composite reaching paid-gw")
	}
	if w := s.BindingAPIWarning(ctx, "api", assistantwire.ModelBinding{Provider: "launcher.auto-paid"}); w == "" {
		t.Fatal("expected BindingAPIWarning to propagate Claude API warning through fallback")
	}

	// review.plan must NOT accept kind: fallback.
	providers := s.ModelProviders(ctx)
	rp, err := s.ModelPurpose(ctx, PurposeReviewPlan, providers)
	if err != nil {
		t.Fatalf("ModelPurpose(review.plan): %v", err)
	}
	if slices.Contains(rp.ProviderIDs, "launcher.auto-paid") {
		t.Fatalf("review.plan must reject kind: fallback, got ProviderIDs=%v", rp.ProviderIDs)
	}

	// Bind kb to auto-paid, then verify PUT replacing paid-gw with cli-only is rejected (400).
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.auto-paid"}); err != nil {
		t.Fatalf("SaveModelRecord kb: %v", err)
	}
	rec = doJSON(t, f.mux, http.MethodPut, "/api/v1/launchers/auto-paid", map[string]any{
		"kind":      proto.KindFallback,
		"fallbacks": []map[string]string{{"provider": "cli-only"}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalidating bound kb status = %d body=%s, want 400", rec.Code, rec.Body.String())
	}

	// Spending cap with MaxCalls=1 must allow 1 call through ai.NewDelegate (no double counting) and block the 2nd.
	rec = doJSON(t, f.mux, http.MethodPut, "/api/v1/settings/spending-cap", map[string]any{
		"enabled": true, "action": "stop", "daily": map[string]any{"max_calls": 1},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT spending-cap status=%d body=%s", rec.Code, rec.Body.String())
	}
	capCtx := spendcap.WithLimiter(ctx, lim)
	client, _, err := s.ResolveDirectPurposeClient(capCtx, "kb", "guard_test")
	if err != nil || client == nil {
		t.Fatalf("ResolveDirectPurposeClient: client=%v err=%v", client, err)
	}
	if got, err := client.Complete(capCtx, "", "ping", 16); err != nil || got != "once" {
		t.Fatalf("Complete under MaxCalls=1: got=%q err=%v", got, err)
	}
	if _, err := client.Complete(capCtx, "", "second", 16); !spendcap.IsExceeded(err) {
		t.Fatalf("2nd Complete under MaxCalls=1 err = %v, want spendcap exceeded", err)
	}

	// FailFast must return ErrPurposeCircuitOpen when every target in the chain is cooling down / unavailable.
	s.terminalCooldown.Trip(terminalCooldownKey{Provider: "launcher.paid-gw", Model: "claude-test"})
	if _, _, err := s.ResolveDirectPurposeClientFailFast(ctx, "kb", "ff_test"); !errors.Is(err, ErrPurposeCircuitOpen) {
		t.Fatalf("ResolveDirectPurposeClientFailFast(all cooling down) err = %v, want ErrPurposeCircuitOpen", err)
	}
}

func doJSON(t *testing.T, mux http.Handler, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r = httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	if strings.TrimSpace(rec.Body.String()) == "" && rec.Code >= 500 {
		t.Fatalf("%s %s returned empty %d", method, path, rec.Code)
	}
	return rec
}
