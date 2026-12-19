package spendcap_test

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/spendcap"
)

func floatPtr(v float64) *float64 { return &v }
func int64Ptr(v int64) *int64     { return &v }

func TestValidatePolicy(t *testing.T) {
	t.Parallel()

	t.Run("disabled default normalizes empty action to stop", func(t *testing.T) {
		got, err := spendcap.ValidatePolicy(assistantwire.SpendingCapPolicy{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Action != assistantwire.SpendingCapActionStop {
			t.Fatalf("action = %q, want %q", got.Action, assistantwire.SpendingCapActionStop)
		}
	})

	t.Run("enabled without any positive limit is rejected", func(t *testing.T) {
		_, err := spendcap.ValidatePolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(0)},
		})
		if err == nil {
			t.Fatal("expected error for enabled policy with no positive limits")
		}
	})

	t.Run("invalid action is rejected", func(t *testing.T) {
		_, err := spendcap.ValidatePolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Action:  "ignore",
			Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(10)},
		})
		if err == nil {
			t.Fatal("expected error for unknown action")
		}
	})

	t.Run("negative and non-finite limits are rejected", func(t *testing.T) {
		cases := []assistantwire.SpendingCapPolicy{
			{Enabled: true, Daily: assistantwire.SpendingCapWindowConfig{MaxCostUSD: floatPtr(-1)}},
			{Enabled: true, Daily: assistantwire.SpendingCapWindowConfig{MaxCostUSD: floatPtr(math.NaN())}},
			{Enabled: true, Monthly: assistantwire.SpendingCapWindowConfig{MaxCostUSD: floatPtr(math.Inf(1))}},
			{Enabled: true, Daily: assistantwire.SpendingCapWindowConfig{MaxTokens: int64Ptr(-5)}},
			{Enabled: true, Monthly: assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(-1)}},
		}
		for i, tc := range cases {
			if _, err := spendcap.ValidatePolicy(tc); err == nil {
				t.Errorf("case %d: expected error", i)
			}
		}
	})

	t.Run("zero pointers normalize to nil", func(t *testing.T) {
		got, err := spendcap.ValidatePolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Action:  assistantwire.SpendingCapActionAskOwner,
			Daily: assistantwire.SpendingCapWindowConfig{
				MaxCostUSD: floatPtr(0),
				MaxTokens:  int64Ptr(0),
				MaxCalls:   int64Ptr(5),
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Daily.MaxCostUSD != nil || got.Daily.MaxTokens != nil || got.Daily.MaxCalls == nil || *got.Daily.MaxCalls != 5 {
			t.Fatalf("unexpected normalized daily config: %+v", got.Daily)
		}
	})
}

func TestEstimateCostUSD(t *testing.T) {
	t.Parallel()

	if got := spendcap.EstimateCostUSD(nil, 1_000_000, 1_000_000, 0, 0, 0); got != 0 {
		t.Fatalf("nil price cost = %v, want 0", got)
	}
	cr := 0.30
	cw := 3.75
	cw1h := 6.00
	price := &proto.ModelPrice{
		Input:        3.00,
		Output:       15.00,
		CacheRead:    &cr,
		CacheWrite:   &cw,
		CacheWrite1h: &cw1h,
	}
	// 500k input ($1.50) + 100k output ($1.50) + 1M cache_read ($0.30)
	// + 200k 5m cache_write ($0.75) + 100k 1h cache_write ($0.60) = $4.65
	got := spendcap.EstimateCostUSD(price, 500_000, 100_000, 1_000_000, 300_000, 100_000)
	if math.Abs(got-4.65) > 1e-9 {
		t.Fatalf("EstimateCostUSD = %.6f, want 4.65", got)
	}
}

func TestP0ExemptionAndActionModes(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	var notices []assistantwire.SpendingCapNotice
	lim := spendcap.New(
		spendcap.WithClock(func() time.Time { return now }),
		spendcap.WithNotify(func(_ context.Context, n assistantwire.SpendingCapNotice) {
			notices = append(notices, n)
		}),
		spendcap.WithPolicy(assistantwire.SpendingCapPolicy{
			Enabled:  true,
			Action:   assistantwire.SpendingCapActionStop,
			ExemptP0: true,
			Daily:    assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(1)},
		}),
	)

	ctx := spendcap.WithCaller(context.Background(), assistantwire.SpendingCapCallerBackground, "purpose:inbox.triage")
	finish, err := lim.BeginModelCall(ctx, "gpt-5", "model_api")
	if err != nil {
		t.Fatalf("first call unexpectedly blocked: %v", err)
	}
	finish("gpt-5", aiwire.Usage{InputTokens: 100, OutputTokens: 50}, true, false)

	// Normal caller is now blocked; owner was already notified once on the threshold crossing.
	if _, err := lim.BeginModelCall(ctx, "gpt-5", "model_api"); !spendcap.IsExceeded(err) {
		t.Fatalf("second normal call err = %v, want ExceededError", err)
	}
	if len(notices) != 1 {
		t.Fatalf("notices = %d, want 1", len(notices))
	}

	// P0 caller bypasses blocking when ExemptP0 is true, and is still counted in totals.
	p0Ctx := spendcap.WithPriority(ctx, assistantwire.SpendingCapPriorityP0)
	finishP0, err := lim.BeginModelCall(p0Ctx, "gpt-5", "model_api")
	if err != nil {
		t.Fatalf("P0 call unexpectedly blocked: %v", err)
	}
	finishP0("gpt-5", aiwire.Usage{InputTokens: 20, OutputTokens: 10}, true, false)
	if snap := lim.Snapshot(); snap.Daily.Calls != 2 || snap.Daily.TotalTokens != 180 {
		t.Fatalf("unexpected P0-accounted snapshot: %+v", snap.Daily)
	}

	// warn_only mode allows normal callers while still notifying at most once per window.
	if err := lim.SetPolicy(assistantwire.SpendingCapPolicy{
		Enabled: true,
		Action:  assistantwire.SpendingCapActionWarnOnly,
		Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(1)},
	}); err != nil {
		t.Fatalf("SetPolicy warn_only: %v", err)
	}
	finishWarn, err := lim.BeginModelCall(ctx, "gpt-5", "model_api")
	if err != nil {
		t.Fatalf("warn_only call unexpectedly blocked: %v", err)
	}
	finishWarn("gpt-5", aiwire.Usage{InputTokens: 10, OutputTokens: 5}, true, false)
	if len(notices) != 1 {
		t.Fatalf("warn_only should not duplicate owner notice in same window: got %d", len(notices))
	}

	// ask_owner mode reports Action == ask_owner on the ExceededError.
	if err := lim.SetPolicy(assistantwire.SpendingCapPolicy{
		Enabled: true,
		Action:  assistantwire.SpendingCapActionAskOwner,
		Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(1)},
	}); err != nil {
		t.Fatalf("SetPolicy ask_owner: %v", err)
	}
	_, err = lim.BeginModelCall(ctx, "gpt-5", "model_api")
	se, ok := spendcap.AsExceeded(err)
	if !ok {
		t.Fatalf("ask_owner err = %v, want *ExceededError", err)
	}
	if se.Action() != assistantwire.SpendingCapActionAskOwner {
		t.Fatalf("action = %q, want %q", se.Action(), assistantwire.SpendingCapActionAskOwner)
	}
	if re := se.RPCError(); re.Code != assistantwire.CodeSpendingCapExceeded {
		t.Fatalf("rpc code = %q, want %q", re.Code, assistantwire.CodeSpendingCapExceeded)
	}

	// Raising the limit clears breached without erasing recorded usage.
	if err := lim.SetPolicy(assistantwire.SpendingCapPolicy{
		Enabled: true,
		Action:  assistantwire.SpendingCapActionStop,
		Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(10)},
	}); err != nil {
		t.Fatalf("SetPolicy raise: %v", err)
	}
	snap := lim.Snapshot()
	if snap.Daily.Breached || snap.Daily.Calls != 3 {
		t.Fatalf("after raising limit: breached=%v calls=%d, want false / 3", snap.Daily.Breached, snap.Daily.Calls)
	}
}

type memSettingsStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memSettingsStore) Setting(_ context.Context, key string, out any) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, ok := m.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(raw, out)
}

func (m *memSettingsStore) PutSetting(_ context.Context, key string, v any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.data == nil {
		m.data = map[string][]byte{}
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	m.data[key] = raw
	return nil
}

func TestHTTPRoutesAndPersistence(t *testing.T) {
	t.Parallel()

	st := &memSettingsStore{}
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	lim := spendcap.New(spendcap.WithClock(func() time.Time { return now }))

	mux := http.NewServeMux()
	full := true
	spendcap.Routes(
		func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, h) },
		func() spendcap.Store { return st },
		lim,
		func(*http.Request) bool { return full },
		func(*http.Request) i18n.Lang { return i18n.En },
	)

	// Non-full access is forbidden.
	full = false
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/spending-cap", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-full GET status = %d, want 403", rec.Code)
	}

	// Full access PUT validates and persists policy.
	full = true
	badBody := `{"enabled":true}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/spending-cap", strings.NewReader(badBody))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid PUT status = %d, want 400", rec.Code)
	}

	goodBody := `{"enabled":true,"action":"stop","exempt_p0":true,"daily":{"max_cost_usd":2.5,"max_calls":5},"monthly":{"max_cost_usd":50}}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/spending-cap", strings.NewReader(goodBody))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid PUT status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var snap assistantwire.SpendingCapSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if !snap.Policy.Enabled || !snap.Policy.ExemptP0 || snap.Policy.Daily.MaxCalls == nil || *snap.Policy.Daily.MaxCalls != 5 {
		t.Fatalf("unexpected PUT snapshot policy: %+v", snap.Policy)
	}

	// Reload into a brand-new Limiter from store verifies persistence contract.
	reloaded := spendcap.New(spendcap.WithClock(func() time.Time { return now }))
	if err := spendcap.LoadPolicy(context.Background(), st, reloaded); err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}
	if rp := reloaded.Policy(); !rp.Enabled || rp.Daily.MaxCostUSD == nil || *rp.Daily.MaxCostUSD != 2.5 {
		t.Fatalf("reloaded policy = %+v", rp)
	}

	// Record a call, then POST /reset clears counters.
	lim.RecordModelCall(context.Background(), "gpt-5", "model_api", aiwire.Usage{InputTokens: 400, OutputTokens: 100}, false)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/spending-cap/reset", bytes.NewBufferString(`{"window":"daily"}`))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST reset status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode reset response: %v", err)
	}
	if snap.Daily.Calls != 0 || snap.Daily.TotalTokens != 0 {
		t.Fatalf("daily counters not reset: %+v", snap.Daily)
	}
	if snap.Monthly.Calls != 1 {
		t.Fatalf("monthly counters should remain intact on daily reset: %+v", snap.Monthly)
	}
}
