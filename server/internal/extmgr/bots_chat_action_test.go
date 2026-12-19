package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Each of the owner's plain messages reaches the assistant with a fresh, one-use owner action, like a card press.
func TestBotMessageCarriesTheOwnersAction(t *testing.T) {
	needsLarkModule(t)
	w := newBotWorld(t)
	w.pair(t)
	if _, err := w.h.botEvent(w.ctx, botMessageEvent("om_ask", "ou_me", "text", textContent("2"), nil)); err != nil {
		t.Fatal(err)
	}
	var msg assistantwire.FeishuMessage
	eventually(t, 5*time.Second, "handed with its action", func() bool {
		for _, p := range w.a.got(assistantwire.MethodFeishuMessage) {
			if json.Unmarshal(p, &msg) == nil && strings.Contains(string(msg.Event), "om_ask") {
				return true
			}
		}
		return false
	})
	if !strings.HasPrefix(msg.Action, "oa_") {
		t.Fatalf("no owner action: %+v", msg)
	}
	take := func(action string) (err error) {
		p, _ := json.Marshal(map[string]any{"interaction_id": "ix_q1", "action": action, "channel": "feishu", "kind": "question"})
		_, _, err = w.h.AppCall(context.Background(), assistantwire.AppCall{AppID: assistantwire.AppInteractions,
			Method: assistantwire.InteractionsOwnerAction, Params: p})
		return
	}
	if err := take(msg.Action); err != nil {
		t.Fatalf("the message's action refused: %v", err)
	}
	if err := take(msg.Action); !errors.Is(err, errNoOwnerAction) {
		t.Fatalf("it worked twice: %v", err)
	}
}

func cardActionPayload(t *testing.T, chatID, messageID string, value map[string]any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"schema": "2.0",
		"header": map[string]any{"app_id": "cli_test", "event_type": botcard.EventCardAction},
		"event": map[string]any{
			"operator": map[string]any{"open_id": "ou_me"},
			"action":   map[string]any{"value": value, "tag": "button"},
			"context":  map[string]any{"open_chat_id": chatID, "open_message_id": messageID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func withCardCallbackBudget(t *testing.T, budget, per time.Duration) {
	t.Helper()
	oldBudget, oldPer := feishuCardCallbackBudget, feishuCardCallPer
	feishuCardCallbackBudget, feishuCardCallPer = budget, per
	t.Cleanup(func() {
		feishuCardCallbackBudget, feishuCardCallPer = oldBudget, oldPer
	})
}

func withAssistantWaits(t *testing.T, pollWait, retryWait time.Duration) {
	t.Helper()
	oldPoll, oldRetry := assistantOfflinePollWait, assistantRetryWait
	assistantOfflinePollWait, assistantRetryWait = pollWait, retryWait
	t.Cleanup(func() {
		assistantOfflinePollWait, assistantRetryWait = oldPoll, oldRetry
	})
}

func TestCallAssistantWaitingStrictlyRespectsDeadline(t *testing.T) {
	t.Run("never_inflates_remaining_budget_to_one_second", func(t *testing.T) {
		h := newTestManager(t)
		withAssistantWaits(t, assistantOfflinePollWait, 50*time.Millisecond)
		var mu sync.Mutex
		var observed []time.Duration
		h.opts.Assistant = func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
			dl, ok := ctx.Deadline()
			if !ok {
				t.Error("assistant call missing context deadline")
			} else {
				mu.Lock()
				observed = append(observed, time.Until(dl))
				mu.Unlock()
			}
			<-ctx.Done()
			return nil, ctx.Err()
		}

		// Budget 650ms, per-attempt 350ms, retry wait 50ms:
		// Attempt 1 runs 350ms -> ~300ms left -> sleeps 50ms -> ~250ms left ->
		// Attempt 2 MUST run at most ~250ms (< 500ms, never inflated to 1s!).
		budget := 650 * time.Millisecond
		start := time.Now()
		err := h.callAssistantWaiting(assistantwire.MethodFeishuMessage, map[string]any{}, nil, start.Add(budget), 350*time.Millisecond)
		elapsed := time.Since(start)
		if !errors.Is(err, errAssistantOffline) {
			t.Fatalf("err = %v, want errAssistantOffline", err)
		}
		if elapsed >= budget+400*time.Millisecond {
			t.Fatalf("callAssistantWaiting exceeded deadline budget %v: elapsed=%v", budget, elapsed)
		}
		mu.Lock()
		gotObs := append([]time.Duration(nil), observed...)
		mu.Unlock()
		if len(gotObs) != 2 {
			t.Fatalf("attempts = %d (%v), want 2", len(gotObs), gotObs)
		}
		if gotObs[1] >= 500*time.Millisecond {
			t.Fatalf("second attempt timeout = %v, want < 500ms (must not inflate to 1s)", gotObs[1])
		}
	})

	t.Run("does_not_sleep_past_deadline_when_offline", func(t *testing.T) {
		h := newTestManager(t)
		h.opts.Assistant = nil
		budget := 80 * time.Millisecond
		start := time.Now()
		err := h.callAssistantWaiting(assistantwire.MethodFeishuAction, map[string]any{}, nil, start.Add(budget), time.Second)
		elapsed := time.Since(start)
		if !errors.Is(err, errAssistantOffline) {
			t.Fatalf("err = %v, want errAssistantOffline", err)
		}
		if elapsed > budget+50*time.Millisecond {
			t.Fatalf("offline wait exceeded budget %v: elapsed=%v", budget, elapsed)
		}
	})

	t.Run("does_not_sleep_past_deadline_across_multiple_offline_polls", func(t *testing.T) {
		h := newTestManager(t)
		h.opts.Assistant = nil
		withAssistantWaits(t, 40*time.Millisecond, assistantRetryWait)
		budget := 100 * time.Millisecond
		start := time.Now()
		err := h.callAssistantWaiting(assistantwire.MethodFeishuAction, map[string]any{}, nil, start.Add(budget), time.Second)
		elapsed := time.Since(start)
		if !errors.Is(err, errAssistantOffline) {
			t.Fatalf("err = %v, want errAssistantOffline", err)
		}
		if elapsed < 60*time.Millisecond || elapsed > budget+80*time.Millisecond {
			t.Fatalf("multi-poll offline wait elapsed = %v, want ~80ms within budget %v", elapsed, budget)
		}
	})
}

func TestBotCardActionSharedDeadlineIncludesCardChat(t *testing.T) {
	needsLarkModule(t)
	w := newBotWorld(t)
	w.pair(t)
	withCardCallbackBudget(t, 800*time.Millisecond, 2*time.Second)

	w.api.inChat("om_delayed_chat", "oc_p2p")
	w.api.mu.Lock()
	w.api.beforeRead = func(ctx context.Context, id string) {
		if id != "om_delayed_chat" {
			return
		}
		timer := time.NewTimer(300 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	w.api.mu.Unlock()

	var calls atomic.Int32
	var observedRemaining atomic.Int64
	w.h.opts.Assistant = func(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method != assistantwire.MethodFeishuAction {
			return json.RawMessage(`{}`), nil
		}
		calls.Add(1)
		if dl, ok := ctx.Deadline(); ok {
			observedRemaining.Store(int64(time.Until(dl)))
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}

	payload := cardActionPayload(t, "", "om_delayed_chat", map[string]any{"a": "accept", "id": "todo_1"})
	start := time.Now()
	res, err := w.h.botEvent(w.ctx, payload)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("botEvent err = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("MethodFeishuAction calls = %d, want 1 (no blind retry on in-flight timeout)", calls.Load())
	}
	rem := time.Duration(observedRemaining.Load())
	if rem > 600*time.Millisecond {
		t.Fatalf("assistant call received %v remaining after 300ms cardChat inside 800ms budget; cardChat was not deducted", rem)
	}
	if elapsed > 1400*time.Millisecond {
		t.Fatalf("total card callback took %v, exceeded shared 800ms budget", elapsed)
	}
	resp, ok := res.(*botcard.CardResponse)
	want := i18n.T(w.h.userLang(), "assistant-feishu_cards.working_on_it")
	if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "info" || resp.Toast.Content != want {
		t.Fatalf("response = %#v, want info toast %q", res, want)
	}
}

func TestBotCardActionExhaustedBudgetAfterCardChatSkipsRPC(t *testing.T) {
	needsLarkModule(t)
	w := newBotWorld(t)
	w.pair(t)
	// Simulate callbackDeadline already exhausted by the time cardChat returns a valid chat:
	// cardChat resolves from cache while budget is 0, leaving left <= 0 before callAssistantWaitingCtx.
	w.h.rememberMessageChat("om_budget_gone", "oc_p2p")
	withCardCallbackBudget(t, 0, 2*time.Second)

	var calls atomic.Int32
	w.h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method == assistantwire.MethodFeishuAction {
			calls.Add(1)
		}
		return json.RawMessage(`{}`), nil
	}

	payload := cardActionPayload(t, "", "om_budget_gone", map[string]any{"a": "accept", "id": "todo_gone"})
	res, err := w.h.botEvent(w.ctx, payload)
	if err != nil {
		t.Fatalf("botEvent err = %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("MethodFeishuAction calls = %d, want 0 when callbackDeadline already expired", calls.Load())
	}
	resp, ok := res.(*botcard.CardResponse)
	if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "error" || resp.Toast.Content != errAssistantOffline.Error() {
		t.Fatalf("response = %#v, want offline error toast (not working_on_it)", res)
	}
}

func TestBotCardActionParentContextCanceledNeverDispatchesOrRetries(t *testing.T) {
	needsLarkModule(t)

	t.Run("pre_canceled_parent_skips_owner_action_and_rpc", func(t *testing.T) {
		w := newBotWorld(t)
		w.pair(t)

		var calls atomic.Int32
		w.h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method == assistantwire.MethodFeishuAction {
				calls.Add(1)
			}
			return json.RawMessage(`{}`), nil
		}

		ctx, cancel := context.WithCancel(botcard.WithOfficialConnection(w.ctx))
		cancel()

		payload := cardActionPayload(t, "oc_p2p", "om_canceled", map[string]any{"a": "ix", "id": "ix_canceled"})
		res, err := w.h.botEvent(ctx, payload)
		if err != nil {
			t.Fatalf("botEvent err = %v", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("MethodFeishuAction calls = %d, want 0 when parent ctx already canceled", calls.Load())
		}
		w.h.chans.in.mu.Lock()
		issued := len(w.h.chans.in.actions)
		w.h.chans.in.mu.Unlock()
		if issued != 0 {
			t.Fatalf("issued %d orphan owner actions after parent ctx canceled, want 0", issued)
		}
		resp, ok := res.(*botcard.CardResponse)
		wantWorking := i18n.T(w.h.userLang(), "assistant-feishu_cards.working_on_it")
		if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "error" || resp.Toast.Content == wantWorking {
			t.Fatalf("response = %#v, want error toast (never working_on_it)", res)
		}
	})

	t.Run("canceled_during_in_flight_call_does_not_retry_or_say_working", func(t *testing.T) {
		w := newBotWorld(t)
		w.pair(t)
		withCardCallbackBudget(t, 2*time.Second, time.Second)

		ctx, cancel := context.WithCancel(w.ctx)
		entered := make(chan struct{})
		var calls atomic.Int32
		w.h.opts.Assistant = func(callCtx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method != assistantwire.MethodFeishuAction {
				return json.RawMessage(`{}`), nil
			}
			if calls.Add(1) == 1 {
				close(entered)
			}
			<-callCtx.Done()
			// Even if the downstream returned a retryable error, canceled parent ctx must never retry.
			return nil, &rpc.Error{Code: assistantwire.CodeTryAgain, Message: "try again"}
		}

		go func() {
			<-entered
			cancel()
		}()

		payload := cardActionPayload(t, "oc_p2p", "om_cancel_mid", map[string]any{"a": "accept", "id": "todo_mid"})
		res, err := w.h.botEvent(ctx, payload)
		if err != nil {
			t.Fatalf("botEvent err = %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("MethodFeishuAction calls = %d, want 1 (no retry after parent cancel)", calls.Load())
		}
		resp, ok := res.(*botcard.CardResponse)
		wantWorking := i18n.T(w.h.userLang(), "assistant-feishu_cards.working_on_it")
		if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "error" || resp.Toast.Content == wantWorking {
			t.Fatalf("response = %#v, want error toast (never working_on_it)", res)
		}
	})

	t.Run("canceled_during_retry_backoff_exits_without_second_rpc", func(t *testing.T) {
		w := newBotWorld(t)
		w.pair(t)
		withCardCallbackBudget(t, 2*time.Second, time.Second)
		withAssistantWaits(t, assistantOfflinePollWait, 500*time.Millisecond)

		ctx, cancel := context.WithCancel(w.ctx)
		t.Cleanup(cancel)
		var calls atomic.Int32
		w.h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method != assistantwire.MethodFeishuAction {
				return json.RawMessage(`{}`), nil
			}
			if calls.Add(1) == 1 {
				timer := time.AfterFunc(30*time.Millisecond, cancel)
				t.Cleanup(func() { timer.Stop() })
				return nil, &rpc.Error{Code: assistantwire.CodeTryAgain, Message: "try again"}
			}
			return json.Marshal(toast("success", "unexpected second attempt"))
		}

		start := time.Now()
		payload := cardActionPayload(t, "oc_p2p", "om_cancel_backoff", map[string]any{"a": "accept", "id": "todo_bo"})
		res, err := w.h.botEvent(ctx, payload)
		elapsed := time.Since(start)
		if err != nil {
			t.Fatalf("botEvent err = %v", err)
		}
		if calls.Load() != 1 {
			t.Fatalf("MethodFeishuAction calls = %d, want 1 (backoff aborted by parent cancel)", calls.Load())
		}
		if elapsed > 300*time.Millisecond {
			t.Fatalf("backoff cancel waited %v, want prompt exit", elapsed)
		}
		resp, ok := res.(*botcard.CardResponse)
		if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "error" {
			t.Fatalf("response = %#v, want error toast", res)
		}
	})
}

func TestBotCardActionDoesNotRetryInFlightDeadlineExceeded(t *testing.T) {
	needsLarkModule(t)
	w := newBotWorld(t)
	w.pair(t)
	// Per-attempt timeout (200ms) is much smaller than total budget (1s), so the old code would
	// sleep 200ms and blindly resend a 2nd non-idempotent MethodFeishuAction RPC.
	withCardCallbackBudget(t, time.Second, 200*time.Millisecond)

	var calls atomic.Int32
	w.h.opts.Assistant = func(ctx context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
		if method != assistantwire.MethodFeishuAction {
			return json.RawMessage(`{}`), nil
		}
		calls.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	}

	payload := cardActionPayload(t, "oc_p2p", "om_accept_1", map[string]any{"a": "accept", "id": "todo_1"})
	start := time.Now()
	res, err := w.h.botEvent(w.ctx, payload)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("botEvent err = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("MethodFeishuAction calls = %d, want exactly 1", calls.Load())
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("elapsed = %v, want immediate return after 200ms in-flight timeout without retry sleep", elapsed)
	}
	resp, ok := res.(*botcard.CardResponse)
	want := i18n.T(w.h.userLang(), "assistant-feishu_cards.working_on_it")
	if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "info" || resp.Toast.Content != want {
		t.Fatalf("response = %#v, want info toast %q", res, want)
	}
}

func TestBotCardActionRetriesNotDeliveredErrorsWithinBudget(t *testing.T) {
	needsLarkModule(t)
	cases := []struct {
		name string
		err  error
	}{
		{"try_again", &rpc.Error{Code: assistantwire.CodeTryAgain, Message: "try again"}},
		{"stale_connection", &rpc.Error{Code: bus.CodeStaleConnection, Message: "stale"}},
		{"assistant_offline", errAssistantOffline},
		{"not_sent", rpc.ErrNotSent},
		{"not_written", rpc.ErrNotWritten},
		{"not_sent_deadline", rpc.NotSent(context.DeadlineExceeded)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newBotWorld(t)
			w.pair(t)
			withCardCallbackBudget(t, time.Second, 500*time.Millisecond)

			var calls atomic.Int32
			w.h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
				if method != assistantwire.MethodFeishuAction {
					return json.RawMessage(`{}`), nil
				}
				if calls.Add(1) == 1 {
					return nil, tc.err
				}
				return json.Marshal(toast("success", "Applied"))
			}

			payload := cardActionPayload(t, "oc_p2p", "om_retry", map[string]any{"a": "accept", "id": "todo_r"})
			res, err := w.h.botEvent(w.ctx, payload)
			if err != nil {
				t.Fatalf("botEvent err = %v", err)
			}
			if calls.Load() != 2 {
				t.Fatalf("calls = %d, want 2 (1 retry after %s)", calls.Load(), tc.name)
			}
			raw, _ := json.Marshal(res)
			if !strings.Contains(string(raw), "Applied") {
				t.Fatalf("response = %s, want Applied toast", raw)
			}
		})
	}

	t.Run("not_sent_deadline_exhausting_budget_returns_offline_not_working", func(t *testing.T) {
		w := newBotWorld(t)
		w.pair(t)
		withCardCallbackBudget(t, 250*time.Millisecond, 250*time.Millisecond)

		var calls atomic.Int32
		w.h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method != assistantwire.MethodFeishuAction {
				return json.RawMessage(`{}`), nil
			}
			calls.Add(1)
			return nil, rpc.NotSent(context.DeadlineExceeded)
		}

		payload := cardActionPayload(t, "oc_p2p", "om_notsent", map[string]any{"a": "accept", "id": "todo_ns"})
		res, err := w.h.botEvent(w.ctx, payload)
		if err != nil {
			t.Fatalf("botEvent err = %v", err)
		}
		resp, ok := res.(*botcard.CardResponse)
		if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "error" || resp.Toast.Content != errAssistantOffline.Error() {
			t.Fatalf("response = %#v, want offline error toast (never falsely working_on_it when not sent)", res)
		}
		if calls.Load() < 1 {
			t.Fatalf("calls = %d, want >= 1", calls.Load())
		}
	})

	t.Run("not_written_deadline_exhausting_budget_returns_offline_not_working", func(t *testing.T) {
		w := newBotWorld(t)
		w.pair(t)
		withCardCallbackBudget(t, 250*time.Millisecond, 250*time.Millisecond)

		var calls atomic.Int32
		w.h.opts.Assistant = func(_ context.Context, method string, _ json.RawMessage) (json.RawMessage, error) {
			if method != assistantwire.MethodFeishuAction {
				return json.RawMessage(`{}`), nil
			}
			calls.Add(1)
			return nil, errors.Join(rpc.ErrNotWritten, context.DeadlineExceeded)
		}

		payload := cardActionPayload(t, "oc_p2p", "om_notwritten", map[string]any{"a": "accept", "id": "todo_nw"})
		res, err := w.h.botEvent(w.ctx, payload)
		if err != nil {
			t.Fatalf("botEvent err = %v", err)
		}
		resp, ok := res.(*botcard.CardResponse)
		if !ok || resp == nil || resp.Toast == nil || resp.Toast.Type != "error" || resp.Toast.Content != errAssistantOffline.Error() {
			t.Fatalf("response = %#v, want offline error toast (never falsely working_on_it when not written)", res)
		}
		if calls.Load() < 1 {
			t.Fatalf("calls = %d, want >= 1", calls.Load())
		}
	})
}

func TestIdempotentAssistantCallStillRetriesOnDeadlineExceeded(t *testing.T) {
	h := newTestManager(t)
	var calls atomic.Int32
	h.opts.Assistant = func(ctx context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return json.RawMessage(`{}`), nil
	}
	err := h.callAssistantWaiting(assistantwire.MethodFeishuMessage, map[string]any{}, nil, time.Now().Add(time.Second), 100*time.Millisecond)
	if err != nil {
		t.Fatalf("idempotent retry err = %v, want nil", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("idempotent calls = %d, want 2", calls.Load())
	}
}
