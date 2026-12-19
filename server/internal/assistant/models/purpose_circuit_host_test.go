package models

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestPurposeCircuitTrippedFallbackRecoversAndStaleFallbackClears(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	)
	s.PurposeHealthState().Now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var backupFail atomic.Bool
	var backupHits atomic.Int32
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"primary down"}}`))
	}))
	defer primarySrv.Close()

	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		if backupFail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"backup down"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "backup-m", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "from-recovered-backup"}},
		})
	}))
	defer backupSrv.Close()

	kp, _ := s.SealKey("kp")
	kb, _ := s.SealKey("kb")
	putLaunchers(t, s,
		StoredLauncher{KeySealed: kp, ManagedLauncher: proto.ManagedLauncher{
			Name: "primary-a", Kind: "api", BaseURL: primarySrv.URL, Model: "primary-m",
		}},
		StoredLauncher{KeySealed: kb, ManagedLauncher: proto.ManagedLauncher{
			Name: "backup-b", Kind: "api", BaseURL: backupSrv.URL, Model: "backup-m",
		}},
	)
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.primary-a", Model: "primary-m"}); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, PurposeFallbacksKey, map[string][]assistantwire.PurposeFallbackBinding{
		"kb": {{Provider: "launcher.backup-b", Model: "backup-m"}},
	}); err != nil {
		t.Fatal(err)
	}

	client := s.PurposeModel("kb.project")
	// 1. Trip primary-a (10 failures).
	for range 10 {
		_, _ = client.Complete(ctx, "", "x", 16)
	}
	// 2. Route to backup-b (healthy) -> sets activeFallback.
	if got, err := client.Complete(ctx, "", "x", 16); err != nil || got != "from-recovered-backup" {
		t.Fatalf("initial fallback = %q, %v", got, err)
	}
	primaryKey := PurposeHealthKey{Purpose: "kb.project", Provider: "launcher.primary-a", Model: "primary-m"}
	if snap := s.PurposeHealthState().PurposeSnapshot(primaryKey.Purpose, primaryKey.Provider, primaryKey.Model); snap == nil || snap.ActiveFallback != "launcher.backup-b/backup-m" {
		t.Fatalf("expected activeFallback set, got %+v", snap)
	}

	// 3. Break backup-b and trip it too (10 failures -> backup-b circuit opens at T+1m).
	clockMu.Lock()
	now = now.Add(time.Minute)
	clockMu.Unlock()
	backupFail.Store(true)
	for range 10 {
		_, _ = client.Complete(ctx, "", "x", 16)
	}
	backupKey := PurposeHealthKey{Purpose: "kb.project", Provider: "launcher.backup-b", Model: "backup-m"}
	if !s.PurposeHealthState().IsTripped(backupKey) {
		t.Fatal("expected backup-b circuit to trip open")
	}

	// 4. Next call has NO healthy fallback -> degraded passthrough to primary AND clears stale activeFallback!
	backupBefore := backupHits.Load()
	_, _ = client.Complete(ctx, "", "x", 16)
	if backupHits.Load() != backupBefore {
		t.Fatalf("tripped backup-b called while cooling down: %d -> %d", backupBefore, backupHits.Load())
	}
	if snap := s.PurposeHealthState().PurposeSnapshot(primaryKey.Purpose, primaryKey.Provider, primaryKey.Model); snap == nil || snap.ActiveFallback != "" {
		t.Fatalf("stale activeFallback was not cleared on degradedPassthrough: %+v", snap)
	}

	// 5. Advance to T+15m (primary-a probe fails -> re-opens until T+30m), then T+16m (backup-b cooldown expired!)
	// with backup-b healthy again -> backup-b MUST half-open probe, recover, and serve traffic!
	backupFail.Store(false)
	clockMu.Lock()
	now = now.Add(14 * time.Minute) // T+15m: primary-a probes and fails (re-opens until T+30m)
	clockMu.Unlock()
	if _, err := client.Complete(ctx, "", "x", 16); err == nil {
		t.Fatal("expected primary-a probe at T+15m to fail")
	}
	clockMu.Lock()
	now = now.Add(2 * time.Minute) // T+17m: primary-a still open until T+30m, backup-b cooldown (T+16m) expired!
	clockMu.Unlock()

	got, err := client.Complete(ctx, "", "x", 16)
	if err != nil || got != "from-recovered-backup" {
		t.Fatalf("backup-b half-open recovery failed: got %q, %v", got, err)
	}
	if s.PurposeHealthState().IsTripped(backupKey) {
		t.Fatal("backup-b stayed tripped after successful half-open recovery probe")
	}
	if snap := s.PurposeHealthState().PurposeSnapshot(primaryKey.Purpose, primaryKey.Provider, primaryKey.Model); snap == nil || snap.ActiveFallback != "launcher.backup-b/backup-m" {
		t.Fatalf("expected activeFallback restored after backup-b recovery: %+v", snap)
	}
}

func TestPurposeCircuitDefersProbeWhenPrimaryIsAIHeld(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	var (
		clockMu sync.Mutex
		now     = time.Now().UTC()
	)
	s.PurposeHealthState().Now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var sendQuota atomic.Bool
	var primaryHits, backupHits atomic.Int32
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if sendQuota.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"account_quota_exhausted","message":"quota exhausted"}}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"synthetic 500"}}`))
	}))
	defer primarySrv.Close()

	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "backup-model", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "from-backup-while-held"}},
		})
	}))
	defer backupSrv.Close()

	kp, _ := s.SealKey("held-primary-key-" + t.Name())
	kb, _ := s.SealKey("held-backup-key-" + t.Name())
	putLaunchers(t, s,
		StoredLauncher{KeySealed: kp, ManagedLauncher: proto.ManagedLauncher{
			Name: "held-primary", Kind: "api", BaseURL: primarySrv.URL, Model: "m-held",
		}},
		StoredLauncher{KeySealed: kb, ManagedLauncher: proto.ManagedLauncher{
			Name: "held-backup", Kind: "api", BaseURL: backupSrv.URL, Model: "backup-model",
		}},
	)
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.held-primary", Model: "m-held"}); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, PurposeFallbacksKey, map[string][]assistantwire.PurposeFallbackBinding{
		"kb": {{Provider: "launcher.held-backup", Model: "backup-model"}},
	}); err != nil {
		t.Fatal(err)
	}

	client := s.PurposeModel("kb.project")
	// 1. 10 HTTP 500s on kb.project -> trips kb.project circuit open (openUntil = T+15m).
	for range 10 {
		_, _ = client.Complete(ctx, "", "x", 16)
	}
	// 2. Primary gateway ALSO receives an HTTP 429 account_quota_exhausted (e.g. via another purpose on the same
	// connection) -> places held-primary under a 30m ai.Held pause!
	sendQuota.Store(true)
	if err := s.SaveModelRecord(ctx, "inbox.triage", 0, assistantwire.ModelBinding{Provider: "launcher.held-primary", Model: "m-held"}); err != nil {
		t.Fatal(err)
	}
	_, _ = s.PurposeModel("agent.title").Complete(ctx, "", "x", 16)

	cfg, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.held-primary", Model: "m-held"})
	if err != nil || ai.Held(cfg) == nil {
		t.Fatalf("expected primary to be ai.Held after quota 429, err=%v held=%v", err, ai.Held(cfg))
	}

	// Advance circuit clock past 15m cooldown while primary is STILL ai.Held (30m pause).
	// Every call in T+15m..T+25m MUST defer the probe and route directly to held-backup!
	primaryBefore := primaryHits.Load()
	clockMu.Lock()
	now = now.Add(16 * time.Minute)
	clockMu.Unlock()
	for i := range 5 {
		got, err := client.Complete(ctx, "", "x", 16)
		if err != nil || got != "from-backup-while-held" {
			t.Fatalf("call #%d during ai.Held = %q, %v, want from-backup-while-held", i, got, err)
		}
	}
	if primaryHits.Load() != primaryBefore {
		t.Fatalf("primary was hit while ai.Held: %d -> %d", primaryBefore, primaryHits.Load())
	}
	if backupHits.Load() != 5 {
		t.Fatalf("backup hits = %d, want 5", backupHits.Load())
	}
}

func TestPurposeCircuitRoutesImmediatelyToFallbackWhilePrimaryAIHeld(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	var (
		clockMu sync.Mutex
		now     = time.Now().UTC()
	)
	s.PurposeHealthState().Now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var returnOK atomic.Bool
	var primaryHits, backupHits atomic.Int32
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if returnOK.Load() {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model": "m-held-closed", "stop_reason": "end_turn",
				"content": []map[string]string{{"type": "text", "text": "from-primary-recovered"}},
			})
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"account_quota_exhausted","message":"quota exhausted"}}`))
	}))
	defer primarySrv.Close()

	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "backup-model", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "from-backup-immediately"}},
		})
	}))
	defer backupSrv.Close()

	kp, _ := s.SealKey("closed-held-primary-" + t.Name())
	kb, _ := s.SealKey("closed-held-backup-" + t.Name())
	putLaunchers(t, s,
		StoredLauncher{KeySealed: kp, ManagedLauncher: proto.ManagedLauncher{
			Name: "held-closed-primary", Kind: "api", BaseURL: primarySrv.URL, Model: "m-held-closed",
		}},
		StoredLauncher{KeySealed: kb, ManagedLauncher: proto.ManagedLauncher{
			Name: "held-closed-backup", Kind: "api", BaseURL: backupSrv.URL, Model: "backup-model",
		}},
	)
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.held-closed-primary", Model: "m-held-closed"}); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, PurposeFallbacksKey, map[string][]assistantwire.PurposeFallbackBinding{
		"kb": {{Provider: "launcher.held-closed-backup", Model: "backup-model"}},
	}); err != nil {
		t.Fatal(err)
	}

	client := s.PurposeModel("kb")
	// Call #1 triggers HTTP 429 quota hold on primary while circuit is still closed (0 recorded failures).
	if _, err := client.Complete(ctx, "", "x", 16); !ai.IsPaused(err) {
		t.Fatalf("first call err = %v, want PausedError", err)
	}
	// Calls #2..#4 while hold is active MUST immediately route to healthy configured fallback without hitting primary.
	for i := range 3 {
		got, err := client.Complete(ctx, "", "x", 16)
		if err != nil || got != "from-backup-immediately" {
			t.Fatalf("fallback call #%d = %q, %v, want from-backup-immediately", i, got, err)
		}
	}
	if primaryHits.Load() != 1 || backupHits.Load() != 3 {
		t.Fatalf("hits primary=%d backup=%d, want 1 and 3", primaryHits.Load(), backupHits.Load())
	}
	findSnap := func(provider string) *assistantwire.PurposeModelHealth {
		for _, sn := range s.PurposeHealthState().Snapshots("kb") {
			if sn.Provider == provider {
				c := sn
				return &c
			}
		}
		return nil
	}
	if snap := findSnap("launcher.held-closed-primary"); snap == nil || snap.ActiveFallback != "launcher.held-closed-backup/backup-model" || snap.FallbackRoutes != 3 {
		t.Fatalf("unexpected primary health snapshot during hold: %+v", snap)
	}
	if snap := s.PurposeHealthState().PurposeSnapshot("kb", "launcher.held-closed-primary", "m-held-closed"); snap == nil || snap.ActiveFallback != "launcher.held-closed-backup/backup-model" {
		t.Fatalf("PurposeSnapshot missing route-only held fallback: %+v", snap)
	}

	// Once the hold expires, the next call probes primary directly instead of staying on fallback forever.
	cfg, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.held-closed-primary", Model: "m-held-closed"})
	if err != nil {
		t.Fatal(err)
	}
	ai.EndQuotaPauseForTest(t, cfg, 31*time.Minute)
	returnOK.Store(true)
	clockMu.Lock()
	now = now.Add(35 * time.Minute)
	clockMu.Unlock()
	got, err := client.Complete(ctx, "", "x", 16)
	if err != nil || got != "from-primary-recovered" {
		t.Fatalf("post-hold recovery call = %q, %v, want from-primary-recovered", got, err)
	}
	if primaryHits.Load() != 2 {
		t.Fatalf("primary hits after hold expiry = %d, want 2", primaryHits.Load())
	}
	if snap := findSnap("launcher.held-closed-primary"); snap == nil || snap.ActiveFallback != "" {
		t.Fatalf("expected activeFallback cleared after primary recovery: %+v", snap)
	}
}

func TestExpiredFallbackHoldBecomesEligibleAgain(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	var backupOK atomic.Bool
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"account_quota_exhausted","message":"quota exhausted"}}`))
	}))
	defer primarySrv.Close()

	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if !backupOK.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"account_quota_exhausted","message":"short quota hold"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m-fb-recover", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "backup-recovered-after-hold"}},
		})
	}))
	defer backupSrv.Close()

	kp, _ := s.SealKey("fb-exp-primary-" + t.Name())
	kb, _ := s.SealKey("fb-exp-backup-" + t.Name())
	putLaunchers(t, s,
		StoredLauncher{KeySealed: kp, ManagedLauncher: proto.ManagedLauncher{
			Name: "fb-exp-primary", Kind: "api", BaseURL: primarySrv.URL, Model: "m-prim",
		}},
		StoredLauncher{KeySealed: kb, ManagedLauncher: proto.ManagedLauncher{
			Name: "fb-exp-backup", Kind: "api", BaseURL: backupSrv.URL, Model: "m-fb-recover",
		}},
	)
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.fb-exp-primary", Model: "m-prim"}); err != nil {
		t.Fatal(err)
	}
	if err := s.host.Store().PutSetting(ctx, PurposeFallbacksKey, map[string][]assistantwire.PurposeFallbackBinding{
		"kb": {{Provider: "launcher.fb-exp-backup", Model: "m-fb-recover"}},
	}); err != nil {
		t.Fatal(err)
	}

	client := s.PurposeModel("kb")
	// 1. Primary gets 30m quota hold.
	if _, err := client.Complete(ctx, "", "x", 16); !ai.IsPaused(err) {
		t.Fatalf("primary hold = %v, want paused", err)
	}
	// 2. Fallback is tried and also gets a quota hold.
	if _, err := client.Complete(ctx, "", "x", 16); !ai.IsPaused(err) {
		t.Fatalf("fallback hold = %v, want paused", err)
	}
	// 3. Fallback's hold expires while primary is STILL held; fallback MUST become eligible again to probe and serve.
	fbCfg, err := s.ApiConfig(ctx, assistantwire.ModelBinding{Provider: "launcher.fb-exp-backup", Model: "m-fb-recover"})
	if err != nil {
		t.Fatal(err)
	}
	ai.EndQuotaPauseForTest(t, fbCfg, 31*time.Minute)
	backupOK.Store(true)
	got, err := client.Complete(ctx, "", "x", 16)
	if err != nil || got != "backup-recovered-after-hold" {
		t.Fatalf("call after fallback hold expiry = %q, %v, want backup-recovered-after-hold", got, err)
	}
}

func TestPurposeHealthMapCapAndFallbackValidationAndViaMachine(t *testing.T) {
	// Subtest A: bounded entries map evicts oldest Closed entries first while preserving Open entries.
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{
		Now:        func() time.Time { return now },
		MaxEntries: 4,
	}
	openKey := PurposeHealthKey{Purpose: "kb.project", Provider: "launcher.open", Model: "m0"}
	for range 10 {
		book.Record(openKey, errors.New("500"), false, 0, false, nil)
	}
	for i := 1; i <= 5; i++ {
		now = now.Add(time.Minute)
		k := PurposeHealthKey{Purpose: fmt.Sprintf("p.%d", i), Provider: "launcher.ok", Model: "m"}
		book.Record(k, nil, false, 0, false, nil)
	}
	if len(book.Entries) != 4 {
		t.Fatalf("entries len = %d, want 4 (capped)", len(book.Entries))
	}
	if !book.IsTripped(openKey) {
		t.Fatal("eviction dropped active open circuit instead of oldest closed entry")
	}
	if _, exists := book.Entries[PurposeHealthKey{Purpose: "p.1", Provider: "launcher.ok", Model: "m"}]; exists {
		t.Fatal("oldest closed entry p.1 was not evicted")
	}

	// Subtest B: validatePurposeFallbacks strict checks (untrimmed key, hidden launcher, bad effort, key cap, valid effort).
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "m-ok", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "ok-direct"}},
		})
	}))
	defer goodSrv.Close()
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer badSrv.Close()

	k1, _ := s.SealKey("k1")
	k2, _ := s.SealKey("k2")
	k3, _ := s.SealKey("k3")
	k4, _ := s.SealKey("k4")
	putLaunchers(t, s,
		StoredLauncher{KeySealed: k1, ManagedLauncher: proto.ManagedLauncher{
			Name: "primary-api", Kind: "api", BaseURL: badSrv.URL, Model: "m-bad",
		}},
		StoredLauncher{KeySealed: k2, ManagedLauncher: proto.ManagedLauncher{
			Name: "hidden-api", Kind: "api", BaseURL: goodSrv.URL, Model: "m-hid",
		}},
		StoredLauncher{KeySealed: k3, ViaMachine: "ghost-machine", ManagedLauncher: proto.ManagedLauncher{
			Name: "via-ghost-api", Kind: "api", BaseURL: goodSrv.URL, Model: "m-ghost",
		}},
		StoredLauncher{KeySealed: k4, ManagedLauncher: proto.ManagedLauncher{
			Name: "good-api", Kind: "api", BaseURL: goodSrv.URL, Model: "m-ok",
		}},
	)
	if err := s.host.Store().PutSetting(ctx, LaunchersHiddenKey, []string{"hidden-api"}); err != nil {
		t.Fatal(err)
	}

	putFallbacks := func(payload map[string][]assistantwire.PurposeFallbackBinding) int {
		raw, _ := json.Marshal(assistantwire.PurposeFallbacksRequest{Fallbacks: payload})
		w := httptest.NewRecorder()
		s.host.(*serviceHost).ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/model-config/purpose-fallbacks", bytes.NewReader(raw)))
		return w.Code
	}
	if code := putFallbacks(map[string][]assistantwire.PurposeFallbackBinding{
		" kb ": {{Provider: "launcher.good-api"}},
	}); code != http.StatusBadRequest {
		t.Fatalf("untrimmed key PUT = %d, want 400", code)
	}
	if code := putFallbacks(map[string][]assistantwire.PurposeFallbackBinding{
		"kb": {{Provider: "launcher.hidden-api"}},
	}); code != http.StatusBadRequest {
		t.Fatalf("hidden launcher PUT = %d, want 400", code)
	}
	if code := putFallbacks(map[string][]assistantwire.PurposeFallbackBinding{
		"kb": {{Provider: "launcher.good-api", Effort: "bogus\ninvalid"}},
	}); code != http.StatusBadRequest {
		t.Fatalf("invalid effort PUT = %d, want 400", code)
	}
	tooMany := map[string][]assistantwire.PurposeFallbackBinding{}
	for i := range MaxPurposeFallbackKeys + 1 {
		tooMany[fmt.Sprintf("k%d", i)] = nil
	}
	if code := putFallbacks(tooMany); code != http.StatusBadRequest {
		t.Fatalf("too many keys PUT = %d, want 400", code)
	}
	// Valid effort + unknown ViaMachine candidate ahead of good-api succeeds PUT,
	// and at runtime unknown ViaMachine MUST be skipped in favor of good-api!
	if code := putFallbacks(map[string][]assistantwire.PurposeFallbackBinding{
		"kb": {
			{Provider: "launcher.via-ghost-api", Model: "m-ghost", Effort: "low"},
			{Provider: "launcher.good-api", Model: "m-ok", Effort: "low"},
		},
	}); code != http.StatusOK {
		t.Fatalf("valid effort PUT = %d, want 200", code)
	}
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.primary-api", Model: "m-bad"}); err != nil {
		t.Fatal(err)
	}
	client := s.PurposeModel("kb.project")
	for range 10 {
		_, _ = client.Complete(ctx, "", "x", 16)
	}
	got, err := client.Complete(ctx, "", "x", 16)
	if err != nil || got != "ok-direct" {
		t.Fatalf("unknown ViaMachine was not skipped: got %q, %v", got, err)
	}
}

func TestPurposeCircuitRoutesToConfiguredHealthyFallbackAndNeverCLI(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	st := &usageStoreL3{memStoreL3: newMemStoreL3()}
	s := newServiceOn(t, f, st)

	var (
		clockMu sync.Mutex
		now     = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	)
	s.PurposeHealthState().Now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	var primaryFail atomic.Bool
	var primaryHits, backupHits atomic.Int32
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits.Add(1)
		if primaryFail.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"synthetic upstream error"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "primary-model", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "from-primary"}},
			"usage":   map[string]int{"input_tokens": 10, "output_tokens": 5},
		})
	}))
	defer primarySrv.Close()

	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" { // the provider list's catalog discovery (#25509) is not a model call
			backupHits.Add(1)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "backup-model", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "from-backup"}},
			"usage":   map[string]int{"input_tokens": 12, "output_tokens": 6},
		})
	}))
	defer backupSrv.Close()

	keyPrimary, err := s.SealKey("synthetic-primary-key")
	if err != nil {
		t.Fatal(err)
	}
	keyBackup, err := s.SealKey("synthetic-backup-key")
	if err != nil {
		t.Fatal(err)
	}
	putLaunchers(t, s,
		StoredLauncher{KeySealed: keyPrimary, ManagedLauncher: proto.ManagedLauncher{
			Name: "primary-api", Kind: "api", BaseURL: primarySrv.URL, Model: "primary-model",
		}},
		StoredLauncher{KeySealed: keyBackup, ManagedLauncher: proto.ManagedLauncher{
			Name: "backup-api", Kind: "api", BaseURL: backupSrv.URL, Model: "backup-model",
		}},
	)
	// Bind kb category to launcher.primary-api.
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{Provider: "launcher.primary-api", Model: "primary-model"}); err != nil {
		t.Fatal(err)
	}
	// Put a CLI launcher ("claude") in assistant.limit_fallbacks: background API purpose MUST NEVER fall back to CLI model.run.
	setSettings(t, s, func(v *rootSettings) { v.LimitFallbacks = []string{"claude"} })

	// Drive 15 successes + 5 failures (5/20 = 25%) on kb.project -> trips circuit open.
	client := s.PurposeModel("kb.project")
	for range 15 {
		got, err := client.Complete(ctx, "", "hello", 32)
		if err != nil || got != "from-primary" {
			t.Fatalf("healthy call = %q, %v", got, err)
		}
	}
	primaryFail.Store(true)
	for range 5 {
		if _, err := client.Complete(ctx, "", "hello", 32); err == nil {
			t.Fatal("expected primary 500 failure")
		}
	}

	// Circuit is now OPEN. With only CLI "claude" in limit_fallbacks (no direct API fallback),
	// a call must NOT call model.run and must NOT route to unconfigured backup-api.
	beforePrimary := primaryHits.Load()
	_, _ = client.Complete(ctx, "", "hello", 32)
	if backupHits.Load() != 0 {
		t.Fatalf("unconfigured backup-api received %d calls before explicit configuration", backupHits.Load())
	}
	if primaryHits.Load() != beforePrimary+1 {
		t.Fatalf("expected degraded passthrough to primary when no fallback configured, hits %d -> %d", beforePrimary, primaryHits.Load())
	}
	f.mu.Lock()
	for _, c := range f.calls {
		if c.Method == proto.MethodModelRun {
			f.mu.Unlock()
			t.Fatalf("background purpose silently fell back to CLI model.run: %+v", c)
		}
	}
	f.mu.Unlock()

	// Now explicitly configure backup-api via PUT /api/v1/model-config/purpose-fallbacks.
	reqBody, _ := json.Marshal(assistantwire.PurposeFallbacksRequest{
		Fallbacks: map[string][]assistantwire.PurposeFallbackBinding{
			"kb": {{Provider: "launcher.backup-api", Model: "backup-model"}},
		},
	})
	rec := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(rec, httptest.NewRequest("PUT", "/api/v1/model-config/purpose-fallbacks", bytes.NewReader(reqBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT purpose-fallbacks = %d: %s", rec.Code, rec.Body.String())
	}

	// Next call on tripped kb.project must automatically route to backup-api and succeed without hitting primary.
	primaryBeforeFallback := primaryHits.Load()
	got, err := client.Complete(ctx, "", "hello", 32)
	if err != nil || got != "from-backup" {
		t.Fatalf("fallback call = %q, %v, want from-backup", got, err)
	}
	if primaryHits.Load() != primaryBeforeFallback || backupHits.Load() != 1 {
		t.Fatalf("hits after fallback: primary=%d (was %d), backup=%d", primaryHits.Load(), primaryBeforeFallback, backupHits.Load())
	}

	// GET /api/v1/model-config must surface the tripped child circuit status on kb category.
	var mcBody struct {
		Purposes []ModelPurpose `json:"purposes"`
	}
	if err := json.Unmarshal(modelRequest(s, "GET", "", "").Body.Bytes(), &mcBody); err != nil {
		t.Fatal(err)
	}
	foundKB := false
	for _, p := range mcBody.Purposes {
		if p.ID == "kb" {
			foundKB = true
			if p.Circuit == nil || p.Circuit.State != assistantwire.PurposeCircuitOpen || p.Circuit.ActiveFallback != "launcher.backup-api/backup-model" {
				t.Fatalf("kb purpose circuit = %+v", p.Circuit)
			}
			if p.Status == ModelUnverified || p.Status == "" {
				t.Fatalf("kb purpose status did not reflect open circuit: %q", p.Status)
			}
		}
	}
	if !foundKB {
		t.Fatal("kb purpose missing from GET /api/v1/model-config")
	}

	// Verify distinct half-open status text (no stale "until" timestamp) while a probe is in flight.
	kbKey := PurposeHealthKey{Purpose: "kb.project", Provider: "launcher.primary-api", Model: "primary-model"}
	clockMu.Lock()
	now = now.Add(PurposeCircuitCooldown + time.Second)
	clockMu.Unlock()
	dec, tok := s.PurposeHealthState().Acquire(kbKey)
	if dec != PurposeRouteProbe {
		t.Fatalf("expected half-open probe, got %v", dec)
	}
	var mcHalfBody struct {
		Purposes []ModelPurpose `json:"purposes"`
	}
	if err := json.Unmarshal(modelRequest(s, "GET", "", "").Body.Bytes(), &mcHalfBody); err != nil {
		t.Fatal(err)
	}
	for _, p := range mcHalfBody.Purposes {
		if p.ID == "kb" {
			if p.Circuit == nil || p.Circuit.State != assistantwire.PurposeCircuitHalfOpen {
				t.Fatalf("expected half-open circuit in model-config, got %+v", p.Circuit)
			}
			if strings.Contains(p.Status, "12:15") || strings.Contains(p.Status, "until") || strings.Contains(p.Status, "至") {
				t.Fatalf("half-open status leaked stale open_until wording: %q", p.Status)
			}
		}
	}
	s.PurposeHealthState().ReleaseProbe(kbKey, tok)

	// Half-open probe with primary healthy again -> succeeds and restores primary!
	primaryFail.Store(false)
	got, err = client.Complete(ctx, "", "hello", 32)
	if err != nil || got != "from-primary" {
		t.Fatalf("half-open recovery probe = %q, %v, want from-primary", got, err)
	}
	// Subsequent call runs normally on primary without touching backup.
	got, err = client.Complete(ctx, "", "hello", 32)
	if err != nil || got != "from-primary" {
		t.Fatalf("post-recovery primary call = %q, %v, want from-primary", got, err)
	}
	if backupHits.Load() != 1 {
		t.Fatalf("backup hit again after primary recovered: %d", backupHits.Load())
	}

	// Verify purposeSnapshot scoping: tripping primary-api again does NOT leak onto kb after switching kb to backup-api.
	primaryFail.Store(true)
	for range 10 {
		_, _ = client.Complete(ctx, "", "hello", 32)
	}
	if err := s.SaveModelRecord(ctx, "kb", 1, assistantwire.ModelBinding{Provider: "launcher.backup-api", Model: "backup-model"}); err != nil {
		t.Fatal(err)
	}
	mcAfterSwitch := modelRequest(s, "GET", "", "")
	var mcBodyAfter struct {
		Purposes []ModelPurpose `json:"purposes"`
	}
	if err := json.Unmarshal(mcAfterSwitch.Body.Bytes(), &mcBodyAfter); err != nil {
		t.Fatal(err)
	}
	for _, p := range mcBodyAfter.Purposes {
		if p.ID == "kb" && p.Circuit != nil && p.Circuit.State == assistantwire.PurposeCircuitOpen {
			t.Fatalf("switched kb to healthy backup-api, yet stale open circuit leaked: %+v", p.Circuit)
		}
	}
}

func TestPurposeCircuitLimitFallbacksSkipsCLIUsesDirectAPI(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("bad gateway"))
	}))
	defer primarySrv.Close()
	backupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "direct-backup", "stop_reason": "end_turn",
			"content": []map[string]string{{"type": "text", "text": "via-limit-fallback"}},
		})
	}))
	defer backupSrv.Close()

	kp, _ := s.SealKey("k1")
	kt, _ := s.SealKey("k-tripped")
	kb, _ := s.SealKey("k2")
	putLaunchers(t, s,
		StoredLauncher{KeySealed: kp, ManagedLauncher: proto.ManagedLauncher{
			Name: "primary-gw", Kind: "api", BaseURL: primarySrv.URL, Model: "m1",
		}},
		StoredLauncher{KeySealed: kt, ManagedLauncher: proto.ManagedLauncher{
			Name: "tripped-gw", Kind: "api", BaseURL: primarySrv.URL, Model: "m-bad",
		}},
		StoredLauncher{KeySealed: kb, ManagedLauncher: proto.ManagedLauncher{
			Name: "backup-gw", Kind: "api", BaseURL: backupSrv.URL, Model: "direct-backup",
		}},
	)
	if err := s.SaveModelRecord(ctx, "inbox.triage", 0, assistantwire.ModelBinding{Provider: "launcher.primary-gw", Model: "m1"}); err != nil {
		t.Fatal(err)
	}
	// Pre-trip tripped-gw on info.tag so it must also be skipped when selecting a healthy fallback.
	trippedKey := PurposeHealthKey{Purpose: "info.tag", Provider: "launcher.tripped-gw", Model: "m-bad"}
	for range 10 {
		s.PurposeHealthState().Record(trippedKey, errors.New("upstream 500"), false, 0, false, nil)
	}
	// Put CLI launcher "claude" first, tripped API "tripped-gw" second, healthy direct API "backup-gw" third.
	// Must skip both "claude" (CLI) and "tripped-gw" (open circuit) and pick "backup-gw".
	setSettings(t, s, func(v *rootSettings) { v.LimitFallbacks = []string{"claude", "tripped-gw", "backup-gw"} })

	client := s.PurposeModel("info.tag")
	for range 10 {
		_, _ = client.Complete(ctx, "", "x", 16)
	}
	got, err := client.Complete(ctx, "", "x", 16)
	if err != nil || got != "via-limit-fallback" {
		t.Fatalf("limit_fallbacks direct API route = %q, %v, want via-limit-fallback", got, err)
	}
}

func TestPurposeHealthHTTPRoutesAndValidation(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())

	// Non-full role gets 403 on both GET health and PUT purpose-fallbacks.
	r := httptest.NewRequest("GET", "/api/v1/model-config/health", nil)
	r.Header.Set(assistantwire.RoleHeader, "guest")
	w := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("guest GET health = %d, want 403", w.Code)
	}

	// Reject CLI launcher in PUT purpose-fallbacks.
	badCLI, _ := json.Marshal(assistantwire.PurposeFallbacksRequest{
		Fallbacks: map[string][]assistantwire.PurposeFallbackBinding{"kb": {{Provider: "launcher.claude"}}},
	})
	w = httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/model-config/purpose-fallbacks", bytes.NewReader(badCLI)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("CLI launcher fallback PUT = %d, want 400: %s", w.Code, w.Body.String())
	}

	// Reject launcher-kind purpose ("assistant").
	badPurpose, _ := json.Marshal(assistantwire.PurposeFallbacksRequest{
		Fallbacks: map[string][]assistantwire.PurposeFallbackBinding{"assistant": {{Provider: "launcher.claude"}}},
	})
	w = httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, httptest.NewRequest("PUT", "/api/v1/model-config/purpose-fallbacks", bytes.NewReader(badPurpose)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("launcher purpose PUT = %d, want 400: %s", w.Code, w.Body.String())
	}

	// Full role GET /api/v1/model-config/health returns valid structured JSON.
	w = httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/model-config/health", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("GET health = %d: %s", w.Code, w.Body.String())
	}
	var resp assistantwire.PurposeHealthResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode health: %v (%s)", err, w.Body.String())
	}
	if resp.Records == nil || resp.Alerts == nil || resp.Fallbacks == nil {
		t.Fatalf("expected non-nil collections: %+v", resp)
	}
}
