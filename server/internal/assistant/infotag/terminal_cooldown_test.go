package infotag

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The exact 2026-12 incident answer: a free ChatGPT account cannot use codex/gpt-6.1-sol.
const infoTagUnsupportedBody = `{"type":"invalid_request_error","error":{"type":"invalid_request_error","code":"invalid_request_error","message":"Codex: The 'gpt-6.1-sol' model is not supported when using Codex with a ChatGPT account."}}`

// infoCoolModelsHost is the narrow models.Host the info.tag resolution path reaches for the legacy triage baseline:
// the platform fake supplies the store/hello (the httptest model endpoint) and the language/log seams. The rest of
// the large models.Host interface stays nil behind the embedded interface and is never called on this path.
type infoCoolModelsHost struct {
	models.Host
	base *platformtest.FakeBase
}

func (h *infoCoolModelsHost) Store() platform.Store                         { return h.base.Store() }
func (h *infoCoolModelsHost) Hello(ctx context.Context) assistantwire.Hello { return h.base.Hello(ctx) }
func (h *infoCoolModelsHost) Lang(ctx context.Context) i18n.Lang            { return h.base.Lang(ctx) }
func (h *infoCoolModelsHost) Logf(format string, args ...any)               { h.base.Logf(format, args...) }
func (h *infoCoolModelsHost) Push(ctx context.Context, n assistantwire.Notification) {
	h.base.Push(ctx, n)
}
func (h *infoCoolModelsHost) Settings(context.Context) models.SettingsView {
	return models.SettingsView{} // no configured fallback candidates: the cooldown must fail fast
}

// A deterministic "model is not supported" 400 trips the shared (provider, model) terminal cooldown on the first
// tagging attempt. Later Latest runs skip the HTTP call while it is cooling down and do not inflate that
// conversation's own failure streak: the global model condition must not burn each sid's cap, and the turn stays
// waiting for the half-open recovery probe (the same backoff shape as inbox_triage's rule retry).
func TestTerminalCooldownSkipsWithoutPerSidCap(t *testing.T) {
	c, h := newFake(t)
	base := h.FakeBase
	sid := "qa-main"
	machine := "qa-machine"
	base.SetSessions(machine, proto.Session{SessionID: sid, Assistant: true, Status: proto.StatusIdle})
	base.HandleCalls(func(_ context.Context, _ string, method string, _ any) (any, error) {
		if method == assistantwire.DeviceSessionItems {
			return map[string]any{"items": []proto.Item{
				{ID: "u1", Role: "user", Kind: proto.KindText, Text: "Tag this turn."},
				{ID: "a1", Role: "assistant", Kind: proto.KindText, Text: "Reply."},
				{ID: "d1", Role: "system", Kind: "turn_duration"},
			}}, nil
		}
		return nil, assistantwire.ErrNoDevice
	})

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(infoTagUnsupportedBody))
	}))
	defer srv.Close()
	hello := base.Hello(t.Context())
	hello.Models.AI.BaseURL = srv.URL
	hello.Models.AI.APIKey = "fixture-key"
	hello.Models.AI.Model = "codex/gpt-6.1-sol"
	base.SetHello(hello)

	mc := models.New(&infoCoolModelsHost{base: base})
	h.mc = mc

	run := func() bool { return c.Latest(machine, sid, time.Minute)(t.Context()) }

	// First attempt reaches the model and fails with the classified terminal error: the turn stays unsettled and the
	// per-conversation streak records one failure.
	if run() {
		t.Fatal("first terminal failure must leave the turn unsettled")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("model hits after first run = %d, want 1", got)
	}
	if fails := h.answers.Failures(sid); fails != 1 {
		t.Fatalf("per-sid failures after first run = %d, want 1", fails)
	}

	// The cooldown is open: repeated Latest runs must not send another request and must not add to the streak.
	for range 3 {
		if run() {
			t.Fatal("cooldown skip must leave the turn unsettled")
		}
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("model hits during cooldown = %d, want still 1", got)
	}
	if fails := h.answers.Failures(sid); fails != 1 {
		t.Fatalf("per-sid failures during cooldown = %d, want still 1", fails)
	}
}
