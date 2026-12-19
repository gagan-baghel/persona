//go:build !assistant_shard || assistant_inbox

package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
)

// An upstream out of quota (docs/assistant/model-config.md "Upstream rate limits"): the first triage pass sends a few requests at most;
// every item stays untriaged (sorted by rule meanwhile); later passes in the pause send nothing. Once
// the quota is back every item is triaged, each asked once.
func TestInboxTriageWaitsOutAnExhaustedQuota(t *testing.T) {
	ctx := context.Background()
	var sent atomic.Int32
	var back atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			// Something else on the machine probing local ports (a node finding an agent's ports): not a model call.
			http.NotFound(w, r)
			return
		}
		sent.Add(1)
		if !back.Load() {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"type":"rate_limit_error","code":"account_quota_exhausted","message":"Account usage limit reached"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"content": []any{map[string]any{"type": "text",
			"text": `{"tier":"fyi","summary":"周五灰度","reason":"群里同步"}`}}})
	}))
	t.Cleanup(srv.Close)

	h := newInboxHub(t)
	if err := h.Service.inboxReady(ctx); err != nil {
		t.Fatal(err)
	}
	waitNeedsYouIdle(t, h.Service)
	h.in.model = ai.New(ai.Config{BaseURL: srv.URL, APIKey: "k", Model: "m"})
	const items = 20
	for i := range items {
		id := fmt.Sprintf("lark:g%d:1", i)
		h.Service.inbox.items[id] = &InboxItem{ID: id, Kind: KindGroup, Last: "1", Context: "张三：周五灰度", UpdatedAt: time.Now()}
	}
	pass := func() {
		h.Service.triageInbox(ctx)
		h.Service.inbox.triaging.Lock() // the pass runs in the background: wait for it
		h.Service.inbox.triaging.Unlock()
	}
	triaged := func() (n int) {
		h.Service.inbox.mu.Lock()
		defer h.Service.inbox.mu.Unlock()
		for _, it := range h.Service.inbox.items {
			if it.TriagedAt == it.Last && it.Summary == "周五灰度" {
				n++
			}
		}
		return n
	}

	pass()
	if n := sent.Load(); n < 1 || n > triageConcurrency {
		t.Fatalf("sent %d request(s) in the first pass", n)
	}
	h.Service.inbox.mu.Lock()
	for _, it := range h.Service.inbox.items {
		if it.TriagedAt != "" || it.Tier != TierFYI || it.Reason != "按规则" {
			t.Errorf("item %s: tier %q reason %q triaged %q", it.ID, it.Tier, it.Reason, it.TriagedAt)
		}
	}
	h.Service.inbox.mu.Unlock()
	first := sent.Load()
	pass()
	if sent.Load() != first {
		t.Fatalf("a pass during the pause sent %d request(s)", sent.Load()-first)
	}

	back.Store(true)
	pauseOver(t, h.in.model) // Retry-After: 1
	for range 3 {
		if pass(); triaged() == items {
			break
		}
	}
	if n := triaged(); n != items || sent.Load()-first != items {
		t.Fatalf("%d of %d triaged with %d request(s) after the pause", n, items, sent.Load()-first)
	}
}
