package models

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/spendcap"
)

func TestModelsSpendingCapRoutesPushAndCircuitIsolation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC)
	lim := spendcap.New(spendcap.WithClock(func() time.Time { return now }))
	spendcap.SwapDefaultForTest(t, lim)

	f := newFakeHub().withMachine()
	f.ownModels = true
	st := newMemStoreL3()
	s := newServiceOn(t, f, st)

	var srvHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		srvHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":       "claude-sonnet-4-6",
			"stop_reason": "end_turn",
			"content":     []map[string]string{{"type": "text", "text": "hello"}},
			"usage":       map[string]int{"input_tokens": 1000, "output_tokens": 500},
		})
	}))
	defer srv.Close()

	key, _ := s.SealKey("secret-k")
	putLaunchers(t, s, StoredLauncher{
		KeySealed: key,
		ManagedLauncher: proto.ManagedLauncher{
			Name:    "gw-main",
			Kind:    "api",
			BaseURL: srv.URL,
			Model:   "claude-sonnet-4-6",
		},
	})
	if err := s.SaveModelRecord(ctx, "kb", 0, assistantwire.ModelBinding{
		Provider: "launcher.gw-main",
		Model:    "claude-sonnet-4-6",
	}); err != nil {
		t.Fatal(err)
	}

	// Configure a 1-call daily spending cap through the real HTTP settings contract.
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/spending-cap",
		strings.NewReader(`{"enabled":true,"action":"stop","daily":{"max_calls":1}}`))
	putRec := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/settings/spending-cap status=%d body=%s", putRec.Code, putRec.Body.String())
	}

	// Verify policy persisted in settings store.
	var stored assistantwire.SpendingCapPolicy
	ok, err := st.Setting(ctx, assistantwire.SpendingCapSettingKey, &stored)
	if err != nil || !ok || !stored.Enabled {
		t.Fatalf("persisted policy ok=%v err=%v stored=%+v", ok, err, stored)
	}

	// Execute 1st purpose call via CountedClient -> succeeds, records tokens + catalog USD estimate, notifies owner once.
	callCtx := spendcap.WithLimiter(ctx, lim)
	client := s.PurposeModel("kb.compress")
	if _, err := client.Chat(callCtx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}); err != nil {
		t.Fatalf("1st purpose call failed: %v", err)
	}
	if srvHits.Load() != 1 {
		t.Fatalf("srvHits = %d, want 1", srvHits.Load())
	}

	// Execute 2nd through 15th calls -> all rejected by spending cap WITHOUT hitting server or tripping purposeHealth circuit breaker!
	for i := 0; i < 14; i++ {
		_, err := client.Chat(callCtx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "blocked"}}})
		if !spendcap.IsExceeded(err) {
			t.Fatalf("call %d err = %v, want spending cap exceeded", i+2, err)
		}
		rpcErr := ModelCallError(callCtx, i18n.En, err)
		var re *rpc.Error
		if !errors.As(rpcErr, &re) || re.Code != assistantwire.CodeSpendingCapExceeded {
			t.Fatalf("ModelCallError = %v, want code %q", rpcErr, assistantwire.CodeSpendingCapExceeded)
		}
	}
	if srvHits.Load() != 1 {
		t.Fatalf("blocked calls reached upstream: srvHits=%d, want 1", srvHits.Load())
	}

	// Purpose circuit breaker must remain healthy (not tripped by local cap rejections).
	for _, rec := range s.PurposeHealthState().Snapshots("kb.compress") {
		if rec.State == "open" {
			t.Fatalf("local spending cap rejection must not open purpose circuit breaker: %+v", rec)
		}
	}

	// Owner push notification delivered exactly once for the daily window.
	pushes := s.host.(*serviceHost).Pushes()
	var capPushes int
	for _, p := range pushes {
		if strings.HasPrefix(p.ID, "spending_cap:") {
			capPushes++
			if p.Level != assistantwire.LevelP0 {
				t.Fatalf("spending cap push level = %q, want P0", p.Level)
			}
		}
	}
	if capPushes != 1 {
		t.Fatalf("spending cap owner pushes = %d, want exactly 1", capPushes)
	}

	// GET /api/v1/settings/spending-cap returns live snapshot with breached=true and owner_notified=true.
	getReq := httptest.NewRequest(http.MethodGet, "/api/v1/settings/spending-cap", nil)
	getRec := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(getRec, getReq)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/settings/spending-cap status=%d body=%s", getRec.Code, getRec.Body.String())
	}
	var snap assistantwire.SpendingCapSnapshot
	if err := json.Unmarshal(getRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("decode GET snapshot: %v", err)
	}
	if !snap.Daily.Breached || !snap.Daily.OwnerNotified || snap.Daily.Calls != 1 {
		t.Fatalf("unexpected GET snapshot: %+v", snap.Daily)
	}
}

type cardSourceCaptureHost struct {
	Host
	sources []string
}

func (h *cardSourceCaptureHost) Push(ctx context.Context, n assistantwire.Notification) {
	h.sources = append(h.sources, platform.CardSource(ctx))
	h.Host.Push(ctx, n)
}

func TestNotifySpendingCapTagsCardSourceContext(t *testing.T) {
	f := newFakeHub().withMachine()
	f.ownModels = true
	s := newServiceOn(t, f, newMemStoreL3())
	rec := &cardSourceCaptureHost{Host: s.host}
	s.host = rec

	now := time.Date(2026, 7, 12, 10, 0, 0, 0, time.UTC)
	s.notifySpendingCap(context.Background(), assistantwire.SpendingCapNotice{
		Window:      assistantwire.SpendingCapWindowDaily,
		PeriodStart: now,
		ResetsAt:    now.Add(24 * time.Hour),
		Metric:      assistantwire.SpendingCapMetricCalls,
		Action:      assistantwire.SpendingCapActionStop,
		UsedCalls:   1,
		LimitCalls:  1,
	})
	if len(rec.sources) != 1 || rec.sources[0] != platform.CardSourceSpendingCap {
		t.Fatalf("push card sources = %v, want [%q]", rec.sources, platform.CardSourceSpendingCap)
	}
}
