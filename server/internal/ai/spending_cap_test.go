package ai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/spendcap"
)

func int64Ptr(v int64) *int64     { return &v }
func floatPtr(v float64) *float64 { return &v }

func TestClientSpendingCapHTTPResolvedAndCLI(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 7, 10, 14, 0, 0, 0, time.UTC)
	var httpHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":       "claude-sonnet-4-6",
			"stop_reason": "end_turn",
			"content":     []map[string]string{{"type": "text", "text": "ok"}},
			"usage": map[string]int{
				"input_tokens":  500,
				"output_tokens": 200,
			},
		})
	}))
	defer srv.Close()

	var notifyCount atomic.Int32
	lim := spendcap.New(
		spendcap.WithClock(func() time.Time { return now }),
		spendcap.WithPricer(func(model string) *proto.ModelPrice {
			return &proto.ModelPrice{Input: 3.0, Output: 15.0}
		}),
		spendcap.WithNotify(func(_ context.Context, _ assistantwire.SpendingCapNotice) {
			notifyCount.Add(1)
		}),
		spendcap.WithPolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Action:  assistantwire.SpendingCapActionStop,
			Daily:   assistantwire.SpendingCapWindowConfig{MaxCalls: int64Ptr(2)},
		}),
	)

	ctx := spendcap.WithLimiter(context.Background(), lim)

	// 1. Resolved client wrapping HTTP client must count ONCE (not twice) and carry spendSource.
	leaf := ai.New(ai.Config{
		API:     "messages",
		BaseURL: srv.URL,
		Model:   "claude-sonnet-4-6",
		APIKey:  "test-key",
	}).WithSpendSource("purpose:inbox.triage")
	resolved := ai.NewResolved(func(context.Context) (*ai.Client, error) { return leaf, nil })

	reply, err := resolved.Chat(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatalf("first resolved HTTP call failed: %v", err)
	}
	if reply.Text != "ok" {
		t.Fatalf("reply.Text = %q, want ok", reply.Text)
	}
	if httpHits.Load() != 1 {
		t.Fatalf("httpHits = %d, want 1", httpHits.Load())
	}

	// 2. CLI NewRun client also passes through the same spending cap seam.
	var runHits atomic.Int32
	cliClient := ai.NewRun(ai.Config{Model: "claude-sonnet-4-6"}, func(context.Context, ai.Request) (ai.Reply, error) {
		runHits.Add(1)
		return ai.Reply{
			Text:  "cli-ok",
			Model: "claude-sonnet-4-6",
			Usage: ai.Usage{InputTokens: 300, OutputTokens: 100},
		}, nil
	}).WithSpendSource("purpose:kb.compress")

	if _, err := cliClient.Chat(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}}}); err != nil {
		t.Fatalf("CLI call failed: %v", err)
	}
	if runHits.Load() != 1 {
		t.Fatalf("runHits = %d, want 1", runHits.Load())
	}

	// Cap (2 calls) is now reached; owner was notified once.
	if notifyCount.Load() != 1 {
		t.Fatalf("notifyCount = %d, want 1", notifyCount.Load())
	}

	// 3. Subsequent HTTP and CLI calls are rejected BEFORE touching network or CLI runner.
	if _, err := resolved.Chat(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "blocked"}}}); !spendcap.IsExceeded(err) {
		t.Fatalf("3rd HTTP call err = %v, want spending cap exceeded", err)
	}
	if _, err := cliClient.Chat(ctx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "blocked"}}}); !spendcap.IsExceeded(err) {
		t.Fatalf("3rd CLI call err = %v, want spending cap exceeded", err)
	}
	if httpHits.Load() != 1 || runHits.Load() != 1 {
		t.Fatalf("blocked calls leaked through: httpHits=%d runHits=%d", httpHits.Load(), runHits.Load())
	}
	if notifyCount.Load() != 1 {
		t.Fatalf("notifyCount after rejections = %d, want 1", notifyCount.Load())
	}

	snap := lim.Snapshot()
	if snap.Daily.Calls != 2 || snap.Daily.ModelCalls != 2 || snap.Daily.TotalTokens != 1100 {
		t.Fatalf("unexpected daily snapshot: %+v", snap.Daily)
	}
	if snap.BySource["purpose:inbox.triage"].Calls != 1 || snap.BySource["purpose:kb.compress"].Calls != 1 {
		t.Fatalf("unexpected source breakdown: %+v", snap.BySource)
	}
	if snap.Daily.EstimatedCostUSD <= 0 {
		t.Fatalf("expected positive USD estimate, got %v", snap.Daily.EstimatedCostUSD)
	}

	// 4. Token / USD cap also blocks calls before execution.
	limCost := spendcap.New(
		spendcap.WithClock(func() time.Time { return now }),
		spendcap.WithPricer(func(string) *proto.ModelPrice { return &proto.ModelPrice{Input: 1000, Output: 1000} }),
		spendcap.WithPolicy(assistantwire.SpendingCapPolicy{
			Enabled: true,
			Daily:   assistantwire.SpendingCapWindowConfig{MaxCostUSD: floatPtr(0.50)},
		}),
	)
	costCtx := spendcap.WithLimiter(context.Background(), limCost)
	if _, err := leaf.Chat(costCtx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "spend"}}}); err != nil {
		t.Fatalf("first cost call failed: %v", err)
	}
	if _, err := leaf.Chat(costCtx, ai.Request{Messages: []ai.Message{{Role: ai.RoleUser, Content: "blocked"}}}); !spendcap.IsExceeded(err) {
		t.Fatalf("second cost call err = %v, want spending cap exceeded", err)
	}
}
