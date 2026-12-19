package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestClassifyLookingTurnErrorAndSweepHelpers(t *testing.T) {
	resetsAt := time.Date(2026, 12, 11, 18, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		sess proto.Session
		want inboxreconcile.SweepAction
	}{
		// Genuine silent idle -> SweepNoDraft.
		{"empty error idle", proto.Session{Status: proto.StatusIdle}, inboxreconcile.SweepNoDraft()},
		{"ordinary reply without suggestion", proto.Session{Status: proto.StatusIdle, LastText: "Checked the logs; nothing urgent."}, inboxreconcile.SweepNoDraft()},

		// Recoverable runtime worker interruptions -> SweepRetryTurn.
		{"sign_in_changed stopped kind", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepRetryTurn()},
		{"sign_in_changed case-insensitive trimmed", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "  The Antigravity CLI Signed In Again  ",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepRetryTurn()},
		{"sign_in_changed empty kind", proto.Session{
			Status:    proto.StatusIdle,
			TurnError: "the Antigravity CLI signed in again",
		}, inboxreconcile.SweepRetryTurn()},
		{"agy acp exited 0 stopped", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "agy acp exited (0)",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepRetryTurn()},
		{"agy acp exited SIGTERM stopped", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "agy acp exited (SIGTERM)",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepRetryTurn()},
		{"agy acp exited SIGKILL trimmed", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "  agy acp exited (SIGKILL)  ",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepRetryTurn()},
		{"agy acp exited 0 empty kind", proto.Session{
			Status:    proto.StatusIdle,
			TurnError: "agy acp exited (0)",
		}, inboxreconcile.SweepRetryTurn()},

		// Non-zero worker exit or user-initiated Stop MUST NEVER retry -> SweepTurnFailed.
		{"agy acp exited 1 stopped", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "agy acp exited (1)",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepTurnFailed()},
		{"agy acp exited 1 empty kind", proto.Session{
			Status:    proto.StatusIdle,
			TurnError: "agy acp exited (1)",
		}, inboxreconcile.SweepTurnFailed()},
		{"explicit user stop empty text", proto.Session{
			Status:        proto.StatusIdle,
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepTurnFailed()},
		{"explicit user stop with message", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "Stopped by user",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepTurnFailed()},
		{"user interrupted with stopped kind", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "Interrupted by user",
			TurnErrorKind: proto.TurnErrorStopped,
		}, inboxreconcile.SweepTurnFailed()},

		// Structured runtime_step_desync (contains CANCELED, must precede modelretry.Permanent
		// and requires real desync wording).
		{"runtime_step_desync transient", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "agent executor error: expected pending tool step at index 2, got status CORTEX_STEP_STATUS_CANCELED",
			TurnErrorKind: proto.TurnErrorTransient,
			TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
		}, inboxreconcile.SweepRetryTurn()},
		{"runtime_step_desync user kind vetoed", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "agent executor error: expected pending tool step at index 2, got status CORTEX_STEP_STATUS_CANCELED",
			TurnErrorKind: proto.TurnErrorUser,
			TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
		}, inboxreconcile.SweepTurnFailed()},
		{"runtime_step_desync missing executor prefix vetoed", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "expected pending tool step at index 2, got status CORTEX_STEP_STATUS_CANCELED",
			TurnErrorKind: proto.TurnErrorTransient,
			TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
		}, inboxreconcile.SweepTurnFailed()},
		{"runtime_step_desync unrelated text vetoed", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "HTTP 503: Service Unavailable",
			TurnErrorKind: proto.TurnErrorTransient,
			TurnErrorCode: proto.TurnErrorRuntimeStepDesync,
		}, inboxreconcile.SweepTurnFailed()},

		// upstream_invalid_argument -> SweepTurnFailed (never auto-retried).
		{"upstream_invalid_argument", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "Request contains an invalid argument.",
			TurnErrorKind: proto.TurnErrorTransient,
			TurnErrorCode: proto.TurnErrorUpstreamInvalidArgument,
		}, inboxreconcile.SweepTurnFailed()},

		// Empty output -> SweepRetryTurn.
		{"no_output empty text", proto.Session{
			Status:        proto.StatusIdle,
			TurnErrorKind: proto.TurnErrorNoOutput,
		}, inboxreconcile.SweepRetryTurn()},
		{"no_output with hub sentence", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "Turn ended without output",
			TurnErrorKind: proto.TurnErrorNoOutput,
		}, inboxreconcile.SweepRetryTurn()},

		// Transient / capacity / upstream / rate-limit errors -> SweepRetryTurn.
		{"transient 503 capacity", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "HTTP 503: No capacity available for model",
			TurnErrorKind: proto.TurnErrorTransient,
			TurnErrorCode: proto.TurnErrorCapacityUnavailable,
		}, inboxreconcile.SweepRetryTurn()},
		{"transient overloaded text without kind", proto.Session{
			Status:    proto.StatusIdle,
			TurnError: "API Error: 503 Service Unavailable",
		}, inboxreconcile.SweepRetryTurn()},
		{"transient code rate_limited", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "429 Too Many Requests",
			TurnErrorCode: proto.TurnErrorRateLimited,
		}, inboxreconcile.SweepRetryTurn()},
		{"transient code upstream_unavailable", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "no eligible upstream",
			TurnErrorCode: proto.TurnErrorUpstreamUnavailable,
		}, inboxreconcile.SweepRetryTurn()},
		{"model_route with gateway 502 retries", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "502 Bad Gateway",
			TurnErrorCode: proto.TurnErrorModelRoute,
		}, inboxreconcile.SweepRetryTurn()},

		// Cut-off LastText fallback when TurnError is empty.
		{"cutoff LastText transient 503", proto.Session{
			Status:   proto.StatusIdle,
			LastText: "API Error: 503 Service Unavailable",
		}, inboxreconcile.SweepRetryTurn()},
		{"cutoff LastText invalid api key", proto.Session{
			Status:   proto.StatusIdle,
			LastText: "Invalid API key · Fix external API key",
		}, inboxreconcile.SweepTurnFailed()},
		{"cutoff LastText prompt too long", proto.Session{
			Status:   proto.StatusIdle,
			LastText: "Prompt is too long",
		}, inboxreconcile.SweepTurnFailed()},
		{"cutoff LastText subscription usage limit", proto.Session{
			Status:   proto.StatusIdle,
			LastText: "You've hit your session limit · resets 4:20pm (UTC)",
		}, inboxreconcile.SweepTurnFailed()},
		{"cutoff LastText quota 429", proto.Session{
			Status:   proto.StatusIdle,
			LastText: "RESOURCE_EXHAUSTED (code 429): Individual quota reached",
		}, inboxreconcile.SweepTurnFailed()},
		{"cutoff LastText sealed compaction", proto.Session{
			Status:   proto.StatusIdle,
			LastText: "This conversation was compacted natively by the runtime, and that compaction is sealed to that account.",
		}, inboxreconcile.SweepTurnFailed()},
		{"cutoff LastText safety refusal 500", proto.Session{
			Status:   proto.StatusIdle,
			LastText: "API Error: 500 safety classifier refused",
		}, inboxreconcile.SweepTurnFailed()},

		// Safety refusals and runtime auto-resume / quota reset windows -> SweepTurnFailed.
		{"safety refusal 500 classifier transient", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "API Error: 500 safety classifier refused",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"safety refusal 503 content_filter transient", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "HTTP 503: content_filter blocked response",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"safety refusal claude code cant help", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "Claude Code can't help with this. Start a new session to continue.",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"turn_error_resumes vetoes retry", proto.Session{
			Status:           proto.StatusIdle,
			TurnError:        "HTTP 503: No capacity available for model",
			TurnErrorKind:    proto.TurnErrorTransient,
			TurnErrorResumes: true,
		}, inboxreconcile.SweepTurnFailed()},
		{"turn_error_resets_at vetoes retry", proto.Session{
			Status:            proto.StatusIdle,
			TurnError:         "429 Too Many Requests",
			TurnErrorKind:     proto.TurnErrorTransient,
			TurnErrorCode:     proto.TurnErrorRateLimited,
			TurnErrorResetsAt: &resetsAt,
		}, inboxreconcile.SweepTurnFailed()},

		// Explicit non-retryable vetoes -> SweepTurnFailed.
		{"user kind vetoes transient wording", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "503 Service Unavailable",
			TurnErrorKind: proto.TurnErrorUser,
		}, inboxreconcile.SweepTurnFailed()},
		{"usage_limit kind vetoes 429", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "429 Too Many Requests",
			TurnErrorKind: proto.TurnErrorUsageLimit,
		}, inboxreconcile.SweepTurnFailed()},
		{"unrecoverable kind", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "503 Service Unavailable",
			TurnErrorKind: proto.TurnErrorUnrecoverable,
		}, inboxreconcile.SweepTurnFailed()},
		{"unrecoverable sealed compaction text", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "conversation was compacted natively and compaction is sealed to that account",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"not_logged_in code", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "please sign in",
			TurnErrorCode: proto.TurnErrorNotLoggedIn,
		}, inboxreconcile.SweepTurnFailed()},
		{"auth_failed code", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "token rejected",
			TurnErrorCode: proto.TurnErrorAuthFailed,
		}, inboxreconcile.SweepTurnFailed()},
		{"model_fallback_unavailable code", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "fallback model unavailable",
			TurnErrorCode: proto.TurnErrorModelFallbackUnavailable,
		}, inboxreconcile.SweepTurnFailed()},
		{"model_route without upstream failure", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "unknown model",
			TurnErrorCode: proto.TurnErrorModelRoute,
		}, inboxreconcile.SweepTurnFailed()},
		{"images_too_large code", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "images exceed limit",
			TurnErrorCode: proto.TurnErrorImagesTooLarge,
		}, inboxreconcile.SweepTurnFailed()},
		{"context_too_long code", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "context overflow",
			TurnErrorCode: proto.TurnErrorContextTooLong,
		}, inboxreconcile.SweepTurnFailed()},
		{"tool_search_unsupported code", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "tool search unsupported",
			TurnErrorCode: proto.TurnErrorToolSearchUnsupported,
		}, inboxreconcile.SweepTurnFailed()},
		{"compaction_sealed code", proto.Session{
			Status:        proto.StatusIdle,
			TurnErrorCode: proto.TurnErrorCompactionSealed,
		}, inboxreconcile.SweepTurnFailed()},
		{"image limit text", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "Request too large for endpoint",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"context too long text", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "prompt length 250000 exceeds max length 200000",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"tool search refused text", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "API Error: 400 ToolSearch is not supported on this endpoint",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"permanent text overrides transient kind", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "Verification Required",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"local network failure vetoes transient kind", proto.Session{
			Status:        proto.StatusIdle,
			TurnError:     "dial tcp: lookup api.example.com: no such host",
			TurnErrorKind: proto.TurnErrorTransient,
		}, inboxreconcile.SweepTurnFailed()},
		{"local connection refused vetoes retry", proto.Session{
			Status:    proto.StatusIdle,
			TurnError: "dial tcp 127.0.0.1:8080: connection refused",
		}, inboxreconcile.SweepTurnFailed()},

		// Unknown non-empty error fails closed -> SweepTurnFailed (never retries, never no_draft).
		{"unknown error text fail-closed", proto.Session{
			Status:    proto.StatusIdle,
			TurnError: "unexpected runtime state error",
		}, inboxreconcile.SweepTurnFailed()},
		{"unknown kind fail-closed", proto.Session{
			Status:        proto.StatusIdle,
			TurnErrorKind: "mystery_error_kind",
		}, inboxreconcile.SweepTurnFailed()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inboxreconcile.ClassifyLookingTurnError(tc.sess); got != tc.want {
				t.Fatalf("ClassifyLookingTurnError(%+v) = %s, want %s", tc.sess, got, tc.want)
			}
			if got := inboxreconcile.EvaluateLookingSweep(false, false, tc.sess, true, true); got != tc.want {
				t.Fatalf("EvaluateLookingSweep(%+v) = %s, want %s", tc.sess, got, tc.want)
			}
		})
	}

	// Ensure active wake/pending/working still wait even when session carries a turn error.
	signInSess := proto.Session{
		Status:        proto.StatusIdle,
		TurnError:     "the Antigravity CLI signed in again",
		TurnErrorKind: proto.TurnErrorStopped,
	}
	if got := inboxreconcile.EvaluateLookingSweep(true, false, signInSess, true, true); got != inboxreconcile.SweepWait() {
		t.Fatalf("wake=true with turn error = %s, want wait", got)
	}
	if got := inboxreconcile.EvaluateLookingSweep(false, true, signInSess, true, true); got != inboxreconcile.SweepWait() {
		t.Fatalf("hasReadyPending=true with turn error = %s, want wait", got)
	}

	// SweepAction.String and SweepReasonKey coverage.
	if inboxreconcile.SweepRetryTurn().String() != "retry_turn" || inboxreconcile.SweepTurnFailed().String() != "turn_failed" {
		t.Fatalf("unexpected String(): retry=%q failed=%q", inboxreconcile.SweepRetryTurn(), inboxreconcile.SweepTurnFailed())
	}
	if got := inboxreconcile.SweepReasonKey(inboxreconcile.SweepRetryTurn()); got != "assistant-inbox_agent.turn_interrupted" {
		t.Fatalf("SweepReasonKey(retry_turn) = %q", got)
	}
	if got := inboxreconcile.SweepReasonKey(inboxreconcile.SweepTurnFailed()); got != "assistant-inbox_agent.turn_failed" {
		t.Fatalf("SweepReasonKey(turn_failed) = %q", got)
	}
	if got := inboxreconcile.SweepReasonKey(inboxreconcile.SweepNoDraft()); got != "assistant-inbox_agent.no_draft" {
		t.Fatalf("SweepReasonKey(no_draft) = %q", got)
	}
	if got := inboxreconcile.SweepReasonKey(inboxreconcile.SweepWait()); got != "" {
		t.Fatalf("SweepReasonKey(wait) = %q, want empty", got)
	}

	// KeepToldSince drops notes carried up to carried count and retains newer notes.
	if got := inboxreconcile.KeepToldSince([]string{"a", "b", "c"}, 5, 3); !slices.Equal(got, []string{"b", "c"}) {
		t.Fatalf("KeepToldSince = %v, want [b c]", got)
	}
	if got := inboxreconcile.KeepToldSince([]string{"a", "b"}, 2, 2); len(got) != 0 {
		t.Fatalf("KeepToldSince equal = %v, want empty", got)
	}
}

func TestTurnRetryDecision(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

	next, retryAt, allowed := inboxreconcile.TurnRetryDecision(-1, now)
	if !allowed || next != 1 || retryAt != nil {
		t.Fatalf("attempt -1: next=%d retryAt=%v allowed=%v", next, retryAt, allowed)
	}
	next, retryAt, allowed = inboxreconcile.TurnRetryDecision(0, now)
	if !allowed || next != 1 || retryAt != nil {
		t.Fatalf("attempt 0: next=%d retryAt=%v allowed=%v", next, retryAt, allowed)
	}
	next, retryAt, allowed = inboxreconcile.TurnRetryDecision(1, now)
	if !allowed || next != 2 || retryAt == nil || !retryAt.Equal(now.Add(5*time.Second)) {
		t.Fatalf("attempt 1: next=%d retryAt=%v allowed=%v", next, retryAt, allowed)
	}
	next, retryAt, allowed = inboxreconcile.TurnRetryDecision(2, now)
	if !allowed || next != 3 || retryAt == nil || !retryAt.Equal(now.Add(10*time.Second)) {
		t.Fatalf("attempt 2: next=%d retryAt=%v allowed=%v", next, retryAt, allowed)
	}
	next, retryAt, allowed = inboxreconcile.TurnRetryDecision(3, now)
	if allowed || next != 4 || retryAt != nil {
		t.Fatalf("attempt 3 (exhausted): next=%d retryAt=%v allowed=%v", next, retryAt, allowed)
	}
}

func TestClearSupersededContinue(t *testing.T) {
	after := time.Date(2026, 12, 11, 12, 0, 5, 0, time.UTC)
	orig := []string{"other", prompts.NoteContinue, "keep"}
	origCopy := slices.Clone(orig)
	isCont := func(s string) bool { return s == prompts.NoteContinue }

	// deliveryFails == 0 clears turn-retry backoff and strips NoteContinue without mutating orig.
	got, fails, nextAfter := inboxreconcile.ClearSupersededContinue(orig, isCont, 0, after, false)
	if !slices.Equal(got, []string{"other", "keep"}) || fails != 0 || !nextAfter.IsZero() {
		t.Fatalf("fails=0: got=%v fails=%d after=%v", got, fails, nextAfter)
	}
	if !slices.Equal(orig, origCopy) {
		t.Fatalf("ClearSupersededContinue mutated original slice: got %v, want %v", orig, origCopy)
	}

	// deliveryFails > 0 preserves transport backoff when forceBackoff is false.
	got, fails, nextAfter = inboxreconcile.ClearSupersededContinue(orig, isCont, 2, after, false)
	if !slices.Equal(got, []string{"other", "keep"}) || fails != 2 || !nextAfter.Equal(after) {
		t.Fatalf("fails=2 force=false: got=%v fails=%d after=%v", got, fails, nextAfter)
	}

	// forceBackoff clears both transport backoff and superseded NoteContinue.
	got, fails, nextAfter = inboxreconcile.ClearSupersededContinue(orig, isCont, 2, after, true)
	if !slices.Equal(got, []string{"other", "keep"}) || fails != 0 || !nextAfter.IsZero() {
		t.Fatalf("fails=2 force=true: got=%v fails=%d after=%v", got, fails, nextAfter)
	}
}

func disarmDeliveryWakeOnCleanup(t *testing.T, hub *deliveryTestHub, svc *assistant.Service) {
	t.Helper()
	t.Cleanup(func() {
		hub.mu.Lock()
		hub.agentDisabled = true
		hub.mu.Unlock()
		_ = svc.InboxCollected(context.Background(), w.InboxRound{Epoch: "ep-cleanup", Seq: 9999, Round: w.RoundFull})
	})
}

var processingTurnRe = regexp.MustCompile(`processing_turn:\s*"([^"]+)"`)

func extractProcessingTurn(t *testing.T, promptText string) string {
	t.Helper()
	m := processingTurnRe.FindStringSubmatch(promptText)
	if len(m) != 2 || m[1] == "" {
		t.Fatalf("missing processing_turn in prompt:\n%s", promptText)
	}
	return m[1]
}

func seedLookingTurnItem(t *testing.T, st *failingReconcileStore, id, sid string, startedAt time.Time, turnRetries int, extra map[string]any) {
	t.Helper()
	agent := map[string]any{
		"state":      assistant.AgentRunning,
		"machine_id": "server",
		"session_id": sid,
		"of":         "500",
		"started_at": startedAt,
		"wake":       false,
	}
	if turnRetries > 0 {
		agent["turn_retries"] = turnRetries
	}
	if back, ok := extra["back"]; ok {
		agent["back"] = back
		delete(extra, "back")
	}
	item := map[string]any{
		"id":         id,
		"source":     "lark",
		"kind":       assistant.KindDM,
		"title":      "Project Update",
		"last":       "500",
		"triaged_at": "500",
		"tier":       assistant.TierAction,
		"summary":    "Confirm timeline",
		"context":    "Colleague: can we ship this week?",
		"started_at": startedAt,
		"updated_at": startedAt,
		"handling": map[string]any{
			"owner":      assistant.HandlingOwner,
			"state":      assistant.HandlingLooking,
			"machine_id": "server",
			"session_id": sid,
			"since":      startedAt,
		},
		"agent": agent,
	}
	for k, v := range extra {
		item[k] = v
	}
	seedInboxItemJSON(t, st, item)
}

func TestServiceSignInChangedImmediateRetryAndSuggestResetsTurnRetries(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	st := &failingReconcileStore{}
	const (
		itemID = "lark:f9:signin-immediate-retry"
		sid    = "s-signin-retry"
	)
	// Session UpdatedAt is deliberately older than Agent.StartedAt to verify
	// sign_in_changed during setup is still classified without cross-clock gating.
	hub := newDeliveryTestHub(proto.Session{
		MachineID:     "server",
		SessionID:     sid,
		Assistant:     true,
		Status:        proto.StatusIdle,
		UpdatedAt:     now.Add(-10 * time.Minute),
		TurnError:     "the Antigravity CLI signed in again",
		TurnErrorKind: proto.TurnErrorStopped,
		Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
	})
	seedLookingTurnItem(t, st, itemID, sid, now.Add(-3*time.Minute), 0, nil)

	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})
	triggerInboxPass(t, ctx, svc, 1)

	waitUntil(t, 5*time.Second, "immediate same-session continuation sent", func() bool {
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends < 1 {
			return false
		}
		it := readStoredInboxItem(t, st, itemID)
		return it.Agent != nil && !it.Agent.Wake && len(it.Agent.Pending) == 0
	})

	hub.mu.Lock()
	sends := hub.sendCalls
	starts := hub.startCalls
	sentSessions := slices.Clone(hub.sentSessions)
	sentTexts := slices.Clone(hub.sentTexts)
	hub.mu.Unlock()

	if sends != 1 || starts != 0 || !slices.Equal(sentSessions, []string{sid}) {
		t.Fatalf("expected 1 same-session retry and 0 fresh starts, got sends=%d starts=%d sessions=%v", sends, starts, sentSessions)
	}
	sentPrompt := sentTexts[0]
	if !strings.Contains(sentPrompt, "interrupted before finishing") || !strings.Contains(sentPrompt, "inbox_suggest") {
		t.Fatalf("expected NoteContinue prompt, got:\n%s", sentPrompt)
	}
	if strings.Contains(sentPrompt, "Owner says:") || strings.Contains(sentPrompt, "the Antigravity CLI signed in again") {
		t.Fatalf("continuation prompt must not impersonate owner or inject raw turn error:\n%s", sentPrompt)
	}

	// Verify deliverNotes success persisted TurnRetries == 1 (MUST NOT reset TurnRetries to 0!).
	it := readStoredInboxItem(t, st, itemID)
	if it.Handling == nil || it.Handling.State != assistant.HandlingLooking {
		t.Fatalf("expected HandlingLooking after retry, got %+v", it.Handling)
	}
	if it.Agent == nil || it.Agent.SessionID != sid || it.Agent.TurnRetries != 1 {
		t.Fatalf("expected same session with TurnRetries=1 after delivery, got %+v", it.Agent)
	}

	// Verify listed() strips turn_retries from API responses.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/inbox/"+itemID, nil)
	req.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET inbox item: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "turn_retries") {
		t.Fatalf("listed item leaked turn_retries: %s", rec.Body.String())
	}

	// Simulate the retried turn succeeding via inbox_suggest with the fresh processing_turn.
	turnToken := extractProcessingTurn(t, sentPrompt)
	args, err := json.Marshal(map[string]any{
		"kind":            assistant.SuggestReply,
		"text":            "Yes, we can ship on Thursday.",
		"recap":           "Checked release readiness and drafted reply.",
		"processing_turn": turnToken,
	})
	if err != nil {
		t.Fatal(err)
	}
	res := svc.Tool(ctx, assistant.ToolCall{
		MachineID: "server",
		SessionID: sid,
		Name:      "inbox_suggest",
		Arguments: args,
	})
	if res.IsError {
		t.Fatalf("inbox_suggest after retry failed: %+v", res)
	}

	after := readStoredInboxItem(t, st, itemID)
	if after.Handling == nil || after.Handling.State != assistant.HandlingDone || after.Suggestion == nil {
		t.Fatalf("expected HandlingDone with suggestion, got handling=%+v suggestion=%+v", after.Handling, after.Suggestion)
	}
	if after.Agent == nil || after.Agent.TurnRetries != 0 {
		t.Fatalf("expected inbox_suggest to reset TurnRetries=0, got %+v", after.Agent)
	}
}

func TestServiceTurnRetryBackoffAndExhaustion(t *testing.T) {
	t.Run("retries_2_and_3_apply_backoff_without_immediate_send", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		hub := newDeliveryTestHub(
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-backoff-2",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "the Antigravity CLI signed in again",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-backoff-3",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "HTTP 503: No capacity available for model",
				TurnErrorKind: proto.TurnErrorTransient,
				TurnErrorCode: proto.TurnErrorCapacityUnavailable,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		)
		const (
			id2 = "lark:f9:retry-2-backoff"
			id3 = "lark:f9:retry-3-backoff"
		)
		seedLookingTurnItem(t, st, id2, "s-backoff-2", now.Add(-3*time.Minute), 1, nil)
		seedLookingTurnItem(t, st, id3, "s-backoff-3", now.Add(-3*time.Minute), 2, nil)

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		disarmDeliveryWakeOnCleanup(t, hub, svc)
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "retries 2 and 3 persisted with wake queued", func() bool {
			a := readStoredInboxItem(t, st, id2)
			b := readStoredInboxItem(t, st, id3)
			return a.Agent != nil && a.Agent.TurnRetries == 2 && a.Agent.Wake &&
				b.Agent != nil && b.Agent.TurnRetries == 3 && b.Agent.Wake
		})

		// Trigger a second pass immediately within the 5s/10s backoff window; neither should send yet.
		triggerInboxPass(t, ctx, svc, 2)
		waitUntil(t, 5*time.Second, "second pass completes during backoff", func() bool {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			return hub.configCalls >= 4
		})

		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 {
			t.Fatalf("expected 0 sends while retries 2 & 3 wait for deliveryAfter backoff, got %d", sends)
		}
		it2 := readStoredInboxItem(t, st, id2)
		it3 := readStoredInboxItem(t, st, id3)
		if it2.Handling == nil || it2.Handling.State != assistant.HandlingLooking || len(it2.Agent.Pending) != 1 ||
			it3.Handling == nil || it3.Handling.State != assistant.HandlingLooking || len(it3.Agent.Pending) != 1 {
			t.Fatalf("expected both backed-off items to stay Looking with 1 pending continue note: it2=%+v it3=%+v", it2.Agent, it3.Agent)
		}
	})

	t.Run("fourth_failure_exhausts_budget_with_turn_interrupted_and_no_loop", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:retry-exhausted"
			sid    = "s-exhausted"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:     "server",
			SessionID:     sid,
			Assistant:     true,
			Status:        proto.StatusIdle,
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
			Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedLookingTurnItem(t, st, itemID, sid, now.Add(-3*time.Minute), 3, nil)

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "exhausted item settles to HandlingFailed", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Handling != nil && it.Handling.State == assistant.HandlingFailed
		})

		// Trigger another pass to confirm zero infinite loop.
		triggerInboxPass(t, ctx, svc, 2)
		waitUntil(t, 5*time.Second, "follow-up pass settles cleanly", func() bool {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			return hub.configCalls >= 4
		})

		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 {
			t.Fatalf("expected 0 sends after retry budget exhausted, got %d", sends)
		}
		it := readStoredInboxItem(t, st, itemID)
		wantErr := i18n.T(i18n.En, "assistant-inbox_agent.turn_interrupted")
		if it.Handling == nil || it.Handling.State != assistant.HandlingFailed || it.Handling.Error != wantErr {
			t.Fatalf("expected turn_interrupted (%q), got handling=%+v", wantErr, it.Handling)
		}
		if it.Agent == nil || it.Agent.State != assistant.AgentFailed || it.Agent.Error != wantErr || it.Agent.TurnRetries != 0 {
			t.Fatalf("expected AgentFailed with %q and TurnRetries=0, got agent=%+v", wantErr, it.Agent)
		}
	})
}

func TestServiceNonRetryableTurnErrorFailsImmediatelyWithoutNoDraft(t *testing.T) {
	cases := []struct {
		name string
		sess proto.Session
	}{
		{
			name: "usage_limit",
			sess: proto.Session{
				MachineID:     "server",
				SessionID:     "s-nonretry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "You've hit your session limit · resets 5pm (UTC)",
				TurnErrorKind: proto.TurnErrorUsageLimit,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		},
		{
			name: "explicit_user_stop",
			sess: proto.Session{
				MachineID:     "server",
				SessionID:     "s-nonretry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "Stopped by user",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		},
		{
			name: "verification_required",
			sess: proto.Session{
				MachineID:     "server",
				SessionID:     "s-nonretry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "Verification Required",
				TurnErrorKind: proto.TurnErrorTransient,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		},
		{
			name: "upstream_invalid_argument",
			sess: proto.Session{
				MachineID:     "server",
				SessionID:     "s-nonretry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "Request contains an invalid argument.",
				TurnErrorKind: proto.TurnErrorTransient,
				TurnErrorCode: proto.TurnErrorUpstreamInvalidArgument,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		},
		{
			name: "safety_classifier_refusal",
			sess: proto.Session{
				MachineID:     "server",
				SessionID:     "s-nonretry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "API Error: 500 safety classifier refused",
				TurnErrorKind: proto.TurnErrorTransient,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		},
		{
			name: "auto_resumes_turn",
			sess: proto.Session{
				MachineID:        "server",
				SessionID:        "s-nonretry",
				Assistant:        true,
				Status:           proto.StatusIdle,
				TurnError:        "HTTP 503: No capacity available for model",
				TurnErrorKind:    proto.TurnErrorTransient,
				TurnErrorResumes: true,
				Capabilities:     &proto.SessionCapabilities{Read: true, Send: true},
			},
		},
	}

	wantErr := i18n.T(i18n.En, "assistant-inbox_agent.turn_failed")
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC()
			st := &failingReconcileStore{}
			hub := newDeliveryTestHub(tc.sess)
			itemID := "lark:f9:nonretry:" + tc.name
			seedLookingTurnItem(t, st, itemID, tc.sess.SessionID, now.Add(-3*time.Minute), 0, nil)

			svc := assistant.New(assistant.Options{
				Hub:     hub,
				Store:   func() assistant.Store { return st },
				Modules: []modapi.Module{},
				Logf:    t.Logf,
			})
			triggerInboxPass(t, ctx, svc, 1)

			waitUntil(t, 5*time.Second, "non-retryable turn error settles immediately", func() bool {
				it := readStoredInboxItem(t, st, itemID)
				return it.Handling != nil && it.Handling.State == assistant.HandlingFailed
			})

			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			if sends != 0 {
				t.Fatalf("expected 0 retries for %s, got %d sends", tc.name, sends)
			}
			it := readStoredInboxItem(t, st, itemID)
			if it.Handling == nil || it.Handling.Error != wantErr {
				t.Fatalf("expected turn_failed (%q), got handling=%+v", wantErr, it.Handling)
			}
		})
	}
}

func TestServiceTurnRetryPreservesWaitingAndExistingSuggestion(t *testing.T) {
	t.Run("waiting_retries_first_then_returns_to_waiting_when_exhausted_or_non_retryable", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		hub := newDeliveryTestHub(
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-wait-retry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "the Antigravity CLI signed in again",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-wait-exhausted",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "the Antigravity CLI signed in again",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-wait-nonretry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "You've hit your session limit",
				TurnErrorKind: proto.TurnErrorUsageLimit,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		)

		const (
			idRetry     = "lark:f9:wait-retry"
			idExhausted = "lark:f9:wait-exhausted"
			idNonRetry  = "lark:f9:wait-nonretry"
		)
		follow := map[string]any{"check_at": now.Add(2 * time.Hour)}
		seedLookingTurnItem(t, st, idRetry, "s-wait-retry", now.Add(-3*time.Minute), 0, map[string]any{"back": assistant.HandlingWaiting, "follow": follow})
		seedLookingTurnItem(t, st, idExhausted, "s-wait-exhausted", now.Add(-3*time.Minute), 3, map[string]any{"back": assistant.HandlingWaiting, "follow": follow})
		seedLookingTurnItem(t, st, idNonRetry, "s-wait-nonretry", now.Add(-3*time.Minute), 0, map[string]any{"back": assistant.HandlingWaiting, "follow": follow})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "waiting items retry or resume waiting", func() bool {
			r := readStoredInboxItem(t, st, idRetry)
			e := readStoredInboxItem(t, st, idExhausted)
			n := readStoredInboxItem(t, st, idNonRetry)
			return r.Agent != nil && r.Agent.TurnRetries == 1 && !r.Agent.Wake &&
				e.Handling != nil && e.Handling.State == assistant.HandlingWaiting &&
				n.Handling != nil && n.Handling.State == assistant.HandlingWaiting
		})

		hub.mu.Lock()
		sent := slices.Clone(hub.sentSessions)
		hub.mu.Unlock()
		if !slices.Equal(sent, []string{"s-wait-retry"}) {
			t.Fatalf("expected only s-wait-retry to be retried, got sent=%v", sent)
		}
		r := readStoredInboxItem(t, st, idRetry)
		if r.Handling == nil || r.Handling.State != assistant.HandlingLooking || r.Agent.Back != assistant.HandlingWaiting {
			t.Fatalf("retrying waiting item lost Back=waiting: handling=%+v agent=%+v", r.Handling, r.Agent)
		}
		e := readStoredInboxItem(t, st, idExhausted)
		if e.Agent == nil || e.Agent.TurnRetries != 0 {
			t.Fatalf("expected exhausted waiting item to reset TurnRetries=0 on resumeInboxWaiting, got %+v", e.Agent)
		}
	})

	t.Run("existing_suggestion_retries_before_settling_done", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		hub := newDeliveryTestHub(
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-sugg-retry",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "the Antigravity CLI signed in again",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-sugg-exhausted",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "the Antigravity CLI signed in again",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		)
		const (
			idRetry     = "lark:f9:sugg-retry"
			idExhausted = "lark:f9:sugg-exhausted"
		)
		existing := map[string]any{
			"version": 1,
			"kind":    assistant.SuggestReply,
			"text":    "Existing draft",
			"at":      now.Add(-10 * time.Minute),
		}
		seedLookingTurnItem(t, st, idRetry, "s-sugg-retry", now.Add(-3*time.Minute), 0, map[string]any{"suggestion": existing})
		seedLookingTurnItem(t, st, idExhausted, "s-sugg-exhausted", now.Add(-3*time.Minute), 3, map[string]any{"suggestion": existing})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "suggestion items retry or settle done", func() bool {
			r := readStoredInboxItem(t, st, idRetry)
			e := readStoredInboxItem(t, st, idExhausted)
			return r.Agent != nil && r.Agent.TurnRetries == 1 && !r.Agent.Wake &&
				e.Handling != nil && e.Handling.State == assistant.HandlingDone
		})

		r := readStoredInboxItem(t, st, idRetry)
		if r.Handling == nil || r.Handling.State != assistant.HandlingLooking {
			t.Fatalf("expected existing-suggestion follow-up to retry in HandlingLooking, got %+v", r.Handling)
		}
		e := readStoredInboxItem(t, st, idExhausted)
		if e.Suggestion == nil || e.Suggestion.Text != "Existing draft" || e.Agent.TurnRetries != 0 {
			t.Fatalf("expected exhausted item to settle HandlingDone with existing suggestion intact and TurnRetries=0, got sugg=%+v agent=%+v", e.Suggestion, e.Agent)
		}
	})
}

func TestServiceTurnRetriesResetsRollbackAndGenuineNoDraft(t *testing.T) {
	t.Run("manual_retry_resets_turn_retries", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:manual-retry-reset"
			sid    = "s-manual-retry"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    sid,
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedInboxItemJSON(t, st, map[string]any{
			"id":         itemID,
			"source":     "lark",
			"kind":       assistant.KindDM,
			"title":      "Retry Target",
			"last":       "600",
			"triaged_at": "600",
			"tier":       assistant.TierAction,
			"summary":    "Handle",
			"context":    "User: ping",
			"started_at": now.Add(-5 * time.Minute),
			"updated_at": now.Add(-5 * time.Minute),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingFailed,
				"machine_id": "server",
				"session_id": sid,
				"error":      i18n.T(i18n.En, "assistant-inbox_agent.turn_interrupted"),
				"since":      now.Add(-2 * time.Minute),
			},
			"agent": map[string]any{
				"state":        assistant.AgentFailed,
				"machine_id":   "server",
				"session_id":   sid,
				"of":           "600",
				"error":        i18n.T(i18n.En, "assistant-inbox_agent.turn_interrupted"),
				"turn_retries": 3,
			},
		})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+itemID+"/retry", nil).WithContext(ctx)
		req.Header.Set(assistant.RoleHeader, "full")
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /retry: %d %s", rec.Code, rec.Body.String())
		}

		waitUntil(t, 5*time.Second, "manual retry sends instruction and resets turn_retries", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it := readStoredInboxItem(t, st, itemID)
			return sends >= 1 && it.Agent != nil && it.Agent.TurnRetries == 0 && !it.Agent.Wake
		})
	})

	t.Run("new_message_escalate_resets_turn_retries", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:escalate-reset"
			sid    = "s-escalate-reset"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    sid,
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedInboxItemJSON(t, st, map[string]any{
			"id":         itemID,
			"source":     "lark",
			"kind":       assistant.KindDM,
			"title":      "New Message",
			"last":       "601",
			"triaged_at": "601",
			"tier":       assistant.TierAction,
			"summary":    "Follow up",
			"context":    "User: updated question",
			"started_at": now.Add(-5 * time.Minute),
			"updated_at": now.Add(-10 * time.Second),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingFailed,
				"machine_id": "server",
				"session_id": sid,
				"error":      i18n.T(i18n.En, "assistant-inbox_agent.turn_interrupted"),
				"since":      now.Add(-2 * time.Minute),
			},
			"agent": map[string]any{
				"state":        assistant.AgentFailed,
				"machine_id":   "server",
				"session_id":   sid,
				"of":           "600",
				"turn_retries": 3,
			},
		})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "new-message escalate resets turn_retries and delivers", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it := readStoredInboxItem(t, st, itemID)
			return sends >= 1 && it.Handling != nil && it.Handling.State == assistant.HandlingLooking &&
				it.Agent != nil && it.Agent.Of == "601" && it.Agent.TurnRetries == 0
		})
	})

	t.Run("user_reject_resets_turn_retries", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:reject-reset"
			sid    = "s-reject-reset"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    sid,
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedInboxItemJSON(t, st, map[string]any{
			"id":         itemID,
			"source":     "lark",
			"kind":       assistant.KindDM,
			"title":      "Reject Reset",
			"last":       "602",
			"triaged_at": "602",
			"tier":       assistant.TierAction,
			"summary":    "Reply",
			"context":    "User: thoughts?",
			"started_at": now.Add(-5 * time.Minute),
			"updated_at": now.Add(-5 * time.Minute),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingDone,
				"machine_id": "server",
				"session_id": sid,
				"since":      now.Add(-2 * time.Minute),
			},
			"suggestion": map[string]any{
				"version": 1,
				"kind":    assistant.SuggestReply,
				"text":    "Old draft",
				"at":      now.Add(-2 * time.Minute),
			},
			"agent": map[string]any{
				"state":        assistant.AgentDrafted,
				"machine_id":   "server",
				"session_id":   sid,
				"of":           "602",
				"turn_retries": 2,
			},
		})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+itemID+"/suggestion", strings.NewReader(`{"version":1,"action":"reject"}`)).WithContext(ctx)
		req.Header.Set(assistant.RoleHeader, "full")
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /suggestion reject: %d %s", rec.Code, rec.Body.String())
		}

		waitUntil(t, 5*time.Second, "reject resets turn_retries", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.TurnRetries == 0 && it.Handling != nil && it.Handling.State == assistant.HandlingLooking
		})
	})

	t.Run("user_instruct_and_handback_reset_turn_retries", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			body     string
			handback bool
		}{
			{"instruct", `{"version":1,"action":"instruct","text":"Please emphasize Friday"}`, false},
			{"handback", `{"version":1,"action":"confirm","text":"Check the staging logs"}`, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := t.Context()
				now := time.Now().UTC()
				st := &failingReconcileStore{}
				itemID := "lark:f9:action-reset:" + tc.name
				sid := "s-action-reset-" + tc.name
				hub := newDeliveryTestHub(proto.Session{
					MachineID:    "server",
					SessionID:    sid,
					Assistant:    true,
					Status:       proto.StatusIdle,
					Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
				})
				seedInboxItemJSON(t, st, map[string]any{
					"id":         itemID,
					"source":     "lark",
					"kind":       assistant.KindDM,
					"title":      "Action Reset",
					"last":       "603",
					"triaged_at": "603",
					"tier":       assistant.TierAction,
					"summary":    "Reply",
					"context":    "User: update?",
					"started_at": now.Add(-5 * time.Minute),
					"updated_at": now.Add(-5 * time.Minute),
					"handling": map[string]any{
						"owner":      assistant.HandlingOwner,
						"state":      assistant.HandlingDone,
						"machine_id": "server",
						"session_id": sid,
						"since":      now.Add(-2 * time.Minute),
					},
					"suggestion": map[string]any{
						"version":  1,
						"kind":     assistant.SuggestReply,
						"text":     "Draft text",
						"handback": tc.handback,
						"at":       now.Add(-2 * time.Minute),
					},
					"agent": map[string]any{
						"state":        assistant.AgentDrafted,
						"machine_id":   "server",
						"session_id":   sid,
						"of":           "603",
						"turn_retries": 2,
					},
				})

				svc := assistant.New(assistant.Options{
					Hub:     hub,
					Store:   func() assistant.Store { return st },
					Modules: []modapi.Module{},
					Logf:    t.Logf,
				})
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+itemID+"/suggestion", strings.NewReader(tc.body)).WithContext(ctx)
				req.Header.Set(assistant.RoleHeader, "full")
				svc.ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("POST /suggestion %s: %d %s", tc.name, rec.Code, rec.Body.String())
				}

				waitUntil(t, 5*time.Second, tc.name+" resets turn_retries", func() bool {
					it := readStoredInboxItem(t, st, itemID)
					return it.Agent != nil && it.Agent.TurnRetries == 0 && it.Handling != nil && it.Handling.State == assistant.HandlingLooking
				})
			})
		}
	})

	t.Run("save_failure_rolls_back_turn_retry_and_backoff", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{failPut: errors.New("storage unavailable")}
		const (
			idImmediate = "lark:f9:rollback-immediate"
			idBackedOff = "lark:f9:rollback-backoff"
		)
		hub := newDeliveryTestHub(
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-rollback-0",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "the Antigravity CLI signed in again",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
			proto.Session{
				MachineID:     "server",
				SessionID:     "s-rollback-1",
				Assistant:     true,
				Status:        proto.StatusIdle,
				TurnError:     "the Antigravity CLI signed in again",
				TurnErrorKind: proto.TurnErrorStopped,
				Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
			},
		)
		seedLookingTurnItem(t, st, idImmediate, "s-rollback-0", now.Add(-3*time.Minute), 0, nil)
		seedLookingTurnItem(t, st, idBackedOff, "s-rollback-1", now.Add(-3*time.Minute), 1, nil)

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		disarmDeliveryWakeOnCleanup(t, hub, svc)
		triggerInboxPass(t, ctx, svc, 1)
		waitUntil(t, 5*time.Second, "failed save pass completes", func() bool {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			return hub.configCalls >= 2
		})

		hub.mu.Lock()
		sendsDuringFail := hub.sendCalls
		hub.mu.Unlock()
		if sendsDuringFail != 0 {
			t.Fatalf("expected 0 sends when turn-retry save failed and rolled back, got %d", sendsDuringFail)
		}

		// Clear storage failure: immediate item retries cleanly (0 -> 1); backed-off item rolls back
		// TurnRetries=1 and deliveryAfter cleanly, then retries to TurnRetries=2 with backoff (no immediate send).
		st.mu.Lock()
		st.failPut = nil
		st.mu.Unlock()
		triggerInboxPass(t, ctx, svc, 2)
		waitUntil(t, 5*time.Second, "retries succeed cleanly after storage recovers", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it0 := readStoredInboxItem(t, st, idImmediate)
			it1 := readStoredInboxItem(t, st, idBackedOff)
			return sends == 1 &&
				it0.Agent != nil && it0.Agent.TurnRetries == 1 && !it0.Agent.Wake &&
				it1.Agent != nil && it1.Agent.TurnRetries == 2 && it1.Agent.Wake
		})
	})

	t.Run("genuine_silent_idle_still_triggers_no_draft", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:genuine-no-draft"
			sid    = "s-genuine-idle"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    sid,
			Assistant:    true,
			Status:       proto.StatusIdle,
			LastText:     "Looked into this and had no further comments.",
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedLookingTurnItem(t, st, itemID, sid, now.Add(-3*time.Minute), 0, nil)

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "genuine silent idle fails with no_draft", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Handling != nil && it.Handling.State == assistant.HandlingFailed
		})

		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 {
			t.Fatalf("expected 0 retries on genuine silent idle, got %d", sends)
		}
		it := readStoredInboxItem(t, st, itemID)
		wantErr := i18n.T(i18n.En, "assistant-inbox_agent.no_draft")
		if it.Handling == nil || it.Handling.Error != wantErr {
			t.Fatalf("expected no_draft (%q), got handling=%+v", wantErr, it.Handling)
		}
	})
}

func TestServiceFreshRoundsResetTurnRetriesAndClearStaleContinue(t *testing.T) {
	t.Run("agent_stopped_resets_turn_retries_and_strips_continue", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID    = "lark:f9:agent-stopped-reset"
			parentSID = "s-agent-stop-parent"
			childSID  = "s-agent-stop-child"
		)
		hub := newDeliveryTestHub(
			proto.Session{
				MachineID:    "server",
				SessionID:    parentSID,
				Assistant:    true,
				Status:       proto.StatusIdle,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			},
			proto.Session{
				MachineID: "server",
				SessionID: childSID,
				Status:    proto.StatusIdle,
				UpdatedAt: now.Add(-10 * time.Second),
				LastText:  "Investigation complete and verified.",
			},
		)
		seedInboxItemJSON(t, st, map[string]any{
			"id":         itemID,
			"source":     "lark",
			"kind":       assistant.KindDM,
			"title":      "Sub-agent Investigation",
			"last":       "700",
			"triaged_at": "700",
			"tier":       assistant.TierAction,
			"summary":    "Investigate regression",
			"context":    "Colleague: can you check the failure?",
			"started_at": now.Add(-5 * time.Minute),
			"updated_at": now.Add(-5 * time.Minute),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingAgent,
				"machine_id": "server",
				"session_id": parentSID,
				"since":      now.Add(-2 * time.Minute),
			},
			"chain": []map[string]any{{
				"kind": assistant.ChainAgent,
				"at":   now.Add(-2 * time.Minute),
				"text": "Started Agent",
				"link": map[string]any{
					"type":       assistant.LinkSession,
					"machine_id": "server",
					"session_id": childSID,
				},
			}},
			"agent": map[string]any{
				"state":        assistant.AgentRunning,
				"machine_id":   "server",
				"session_id":   parentSID,
				"of":           "700",
				"started_at":   now.Add(-2 * time.Minute),
				"turn_retries": 3,
				"pending":      []map[string]any{{"name": prompts.NoteContinue}},
			},
		})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "agent_stopped wakes parent with reset TurnRetries", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it := readStoredInboxItem(t, st, itemID)
			return sends >= 1 && it.Handling != nil && it.Handling.State == assistant.HandlingLooking &&
				it.Agent != nil && it.Agent.TurnRetries == 0 && !it.Agent.Wake
		})

		hub.mu.Lock()
		sentTexts := slices.Clone(hub.sentTexts)
		hub.mu.Unlock()
		if len(sentTexts) != 1 {
			t.Fatalf("expected 1 send for agent_stopped, got %d", len(sentTexts))
		}
		if !strings.Contains(sentTexts[0], "Investigation complete and verified.") {
			t.Fatalf("expected agent_stopped detail in prompt, got:\n%s", sentTexts[0])
		}
		if strings.Contains(sentTexts[0], "interrupted before finishing") {
			t.Fatalf("stale NoteContinue must be stripped on agent_stopped:\n%s", sentTexts[0])
		}
	})

	t.Run("due_check_resets_turn_retries_and_strips_continue", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:due-check-reset"
			sid    = "s-due-check-reset"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    sid,
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedInboxItemJSON(t, st, map[string]any{
			"id":         itemID,
			"source":     "lark",
			"kind":       assistant.KindDM,
			"title":      "Scheduled Check",
			"last":       "701",
			"triaged_at": "701",
			"tier":       assistant.TierAction,
			"summary":    "Wait for confirmation",
			"context":    "Bob: I will confirm tomorrow",
			"started_at": now.Add(-10 * time.Minute),
			"updated_at": now.Add(-10 * time.Minute),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingWaiting,
				"machine_id": "server",
				"session_id": sid,
				"since":      now.Add(-5 * time.Minute),
			},
			"follow": map[string]any{
				"who":      "Bob",
				"next":     "confirm timeline",
				"check_at": now.Add(-1 * time.Minute),
				"checks":   0,
			},
			"agent": map[string]any{
				"state":        assistant.AgentSkipped,
				"machine_id":   "server",
				"session_id":   sid,
				"of":           "701",
				"turn_retries": 3,
				"pending":      []map[string]any{{"name": prompts.NoteContinue}},
			},
		})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "due check wakes session with reset TurnRetries", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it := readStoredInboxItem(t, st, itemID)
			return sends >= 1 && it.Handling != nil && it.Handling.State == assistant.HandlingLooking &&
				it.Agent != nil && it.Agent.TurnRetries == 0 && !it.Agent.Wake
		})

		hub.mu.Lock()
		sentTexts := slices.Clone(hub.sentTexts)
		hub.mu.Unlock()
		if len(sentTexts) != 1 || strings.Contains(sentTexts[0], "interrupted before finishing") {
			t.Fatalf("expected single clean NoteCheck without stale NoteContinue, got %d sends: %v", len(sentTexts), sentTexts)
		}
	})

	t.Run("instruct_during_turn_retry_backoff_clears_backoff_and_strips_continue", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:instruct-during-backoff"
			sid    = "s-instruct-backoff"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:     "server",
			SessionID:     sid,
			Assistant:     true,
			Status:        proto.StatusIdle,
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
			Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedLookingTurnItem(t, st, itemID, sid, now.Add(-3*time.Minute), 1, nil)

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		disarmDeliveryWakeOnCleanup(t, hub, svc)
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 3*time.Second, "retry #2 backed off with NoteContinue queued", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.TurnRetries == 2 && it.Agent.Wake && len(it.Agent.Pending) == 1
		})
		hub.mu.Lock()
		beforeSends := hub.sendCalls
		hub.mu.Unlock()
		if beforeSends != 0 {
			t.Fatalf("expected 0 sends while retry #2 is in 5s backoff, got %d", beforeSends)
		}

		// User instructs immediately while the 5s retry backoff is active: must deliver right away
		// without waiting 5s and without prepending the stale NoteContinue.
		start := time.Now()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+itemID+"/suggestion",
			strings.NewReader(`{"version":0,"action":"instruct","text":"Check the staging deployment first"}`)).WithContext(ctx)
		req.Header.Set(assistant.RoleHeader, "full")
		svc.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST /suggestion instruct: %d %s", rec.Code, rec.Body.String())
		}

		waitUntil(t, 2500*time.Millisecond, "instruct delivers immediately without 5s backoff stall", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it := readStoredInboxItem(t, st, itemID)
			return sends == 1 && it.Agent != nil && it.Agent.TurnRetries == 0 && !it.Agent.Wake
		})
		if elapsed := time.Since(start); elapsed >= 4*time.Second {
			t.Fatalf("instruct stalled on turn-retry backoff: elapsed=%v", elapsed)
		}
		hub.mu.Lock()
		prompt := hub.sentTexts[0]
		hub.mu.Unlock()
		if !strings.Contains(prompt, "Check the staging deployment first") {
			t.Fatalf("expected user instruction in prompt, got:\n%s", prompt)
		}
		if strings.Contains(prompt, "interrupted before finishing") {
			t.Fatalf("stale NoteContinue must be stripped when user instructs:\n%s", prompt)
		}
	})

	t.Run("new_message_escalate_during_turn_retry_backoff_clears_backoff_and_strips_continue", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "chat:dm-backoff-clear"
			sid    = "s-escalate-backoff"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:     "server",
			SessionID:     sid,
			Assistant:     true,
			Status:        proto.StatusIdle,
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
			Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedLookingTurnItem(t, st, itemID, sid, now.Add(-3*time.Minute), 1, map[string]any{
			"source":    "chat",
			"connector": map[string]any{"thread": "dm-backoff-clear"},
		})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		disarmDeliveryWakeOnCleanup(t, hub, svc)
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 3*time.Second, "retry #2 backed off with NoteContinue queued", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.TurnRetries == 2 && it.Agent.Wake && len(it.Agent.Pending) == 1
		})

		// New message arrives during retry #2's 5s backoff: must clear turn-retry deliveryAfter,
		// strip stale NoteContinue, reset TurnRetries, and deliver immediately.
		start := time.Now()
		if err := svc.InboxCollected(ctx, w.InboxRound{
			Epoch: "ep-delivery",
			Seq:   2,
			Round: w.RoundFull,
			Sources: []w.InboxSource{{
				ID:   "chat",
				Name: "Team Chat",
				Things: []connector.InboxThing{{
					Thread:  "dm-backoff-clear",
					Kind:    assistant.KindDM,
					Title:   "Project Update",
					Sender:  "Colleague",
					Last:    "501",
					Context: "Colleague: please ship Friday instead",
					At:      time.Now().UTC(),
					Tier:    connector.TierAction,
				}},
			}},
		}); err != nil {
			t.Fatalf("InboxCollected(seq=2): %v", err)
		}

		waitUntil(t, 2500*time.Millisecond, "new message delivers immediately without 5s backoff stall", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it := readStoredInboxItem(t, st, itemID)
			return sends == 1 && it.Agent != nil && it.Agent.Of == "501" && it.Agent.TurnRetries == 0 && !it.Agent.Wake
		})
		if elapsed := time.Since(start); elapsed >= 4*time.Second {
			t.Fatalf("new message escalation stalled on turn-retry backoff: elapsed=%v", elapsed)
		}
		hub.mu.Lock()
		prompt := hub.sentTexts[0]
		hub.mu.Unlock()
		if !strings.Contains(prompt, "please ship Friday instead") {
			t.Fatalf("expected new message context in prompt, got:\n%s", prompt)
		}
		if strings.Contains(prompt, "interrupted before finishing") {
			t.Fatalf("stale NoteContinue must be stripped on new message escalation:\n%s", prompt)
		}
	})

	t.Run("group_new_message_during_turn_retry_backoff_strips_continue_so_debounce_applies", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "chat:grp-backoff-debounce"
			sid    = "s-group-backoff-debounce"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:     "server",
			SessionID:     sid,
			Assistant:     true,
			Status:        proto.StatusIdle,
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
			Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
		})
		hub.groupDebounceSeconds = 30
		seedLookingTurnItem(t, st, itemID, sid, now.Add(-3*time.Minute), 1, map[string]any{
			"source":    "chat",
			"kind":      assistant.KindGroup,
			"connector": map[string]any{"thread": "grp-backoff-debounce"},
			"group":     map[string]any{"connector": "chat", "thread": "grp-backoff-debounce"},
		})

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		disarmDeliveryWakeOnCleanup(t, hub, svc)
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 3*time.Second, "group retry #2 backed off with NoteContinue queued", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.TurnRetries == 2 && it.Agent.Wake && len(it.Agent.Pending) == 1
		})

		// New group message arrives during retry #2 backoff: stripping stale NoteContinue ensures
		// hasUserPending is false so 30s group debounce still applies instead of bypassing debounce.
		if err := svc.InboxCollected(ctx, w.InboxRound{
			Epoch: "ep-delivery",
			Seq:   2,
			Round: w.RoundFull,
			Sources: []w.InboxSource{{
				ID:   "chat",
				Name: "Team Chat",
				Things: []connector.InboxThing{{
					Thread:  "grp-backoff-debounce",
					Kind:    assistant.KindGroup,
					Title:   "Engineering Group",
					Sender:  "Alice",
					Last:    "501",
					Context: "Alice: follow-up group note",
					At:      time.Now().UTC(),
					Tier:    connector.TierAction,
				}},
			}},
		}); err != nil {
			t.Fatalf("InboxCollected(seq=2): %v", err)
		}

		waitUntil(t, 3*time.Second, "group message escalated with debounce_until and reset TurnRetries", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.Of == "501" && it.Agent.TurnRetries == 0 && !it.Agent.DebounceUntil.IsZero()
		})
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 {
			t.Fatalf("expected 0 sends while group debounce holds after stripping stale NoteContinue, got %d", sends)
		}
		it := readStoredInboxItem(t, st, itemID)
		if len(it.Agent.Pending) != 1 {
			t.Fatalf("expected exactly 1 pending NoteNewMessages after stripping NoteContinue, got %d", len(it.Agent.Pending))
		}
	})
}

func TestServiceTurnRetryDeliveryWakeFiresPromptlyAndStopsOnDisable(t *testing.T) {
	t.Run("retry_2_delivery_wake_fires_promptly_under_short_timeout", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:delivery-wake-fires"
			sid    = "s-delivery-wake-fires"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:     "server",
			SessionID:     sid,
			Assistant:     true,
			Status:        proto.StatusIdle,
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
			Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
		})
		hub.timeoutMinutes = 2
		seedLookingTurnItem(t, st, itemID, sid, now.Add(-90*time.Second), 1, nil)

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		disarmDeliveryWakeOnCleanup(t, hub, svc)
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 3*time.Second, "retry #2 scheduled with 5s backoff", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.TurnRetries == 2 && it.Agent.Wake && len(it.Agent.Pending) == 1
		})
		hub.mu.Lock()
		earlySends := hub.sendCalls
		hub.mu.Unlock()
		if earlySends != 0 {
			t.Fatalf("expected 0 immediate sends for retry #2 backoff, got %d", earlySends)
		}

		// With NO further InboxCollected triggers, deliveryWake must wake handInbox automatically
		// after the 5s backoff and deliver NoteContinue before the 2-minute timeout can expire.
		waitUntil(t, 9*time.Second, "deliveryWake automatically delivers retry #2", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			it := readStoredInboxItem(t, st, itemID)
			return sends == 1 && it.Agent != nil && it.Agent.TurnRetries == 2 && !it.Agent.Wake && len(it.Agent.Pending) == 0
		})

		hub.mu.Lock()
		sentSessions := slices.Clone(hub.sentSessions)
		sentTexts := slices.Clone(hub.sentTexts)
		hub.mu.Unlock()
		if !slices.Equal(sentSessions, []string{sid}) || !strings.Contains(sentTexts[0], "interrupted before finishing") {
			t.Fatalf("unexpected deliveryWake send: sessions=%v texts=%v", sentSessions, sentTexts)
		}
		it := readStoredInboxItem(t, st, itemID)
		if it.Handling == nil || it.Handling.State != assistant.HandlingLooking {
			t.Fatalf("expected item to stay HandlingLooking after deliveryWake send, got %+v", it.Handling)
		}
	})

	t.Run("disabling_twin_stops_armed_delivery_wake", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const (
			itemID = "lark:f9:delivery-wake-disable"
			sid    = "s-delivery-wake-disable"
		)
		hub := newDeliveryTestHub(proto.Session{
			MachineID:     "server",
			SessionID:     sid,
			Assistant:     true,
			Status:        proto.StatusIdle,
			TurnError:     "the Antigravity CLI signed in again",
			TurnErrorKind: proto.TurnErrorStopped,
			Capabilities:  &proto.SessionCapabilities{Read: true, Send: true},
		})
		seedLookingTurnItem(t, st, itemID, sid, now.Add(-3*time.Minute), 1, nil)

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    func(string, ...any) {},
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 3*time.Second, "retry #2 arms deliveryWake", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.TurnRetries == 2 && it.Agent.Wake
		})

		// Disable the AI twin before the 5s timer fires: releaseInboxAgents stops deliveryWake and releases the item.
		hub.mu.Lock()
		hub.agentDisabled = true
		hub.mu.Unlock()
		triggerInboxPass(t, ctx, svc, 2)

		waitUntil(t, 3*time.Second, "disabling twin releases backed-off item and stops deliveryWake", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Handling != nil && it.Handling.State == assistant.HandlingFailed &&
				it.Agent != nil && it.Agent.TurnRetries == 0 && len(it.Agent.Pending) == 0
		})
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 {
			t.Fatalf("expected 0 sends after disabling twin stopped deliveryWake, got %d", sends)
		}
	})
}
