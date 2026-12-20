package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestShouldReopenIntoLooking(t *testing.T) {
	cases := []struct {
		name               string
		twinDisabled       bool
		twinNever          bool
		source, kind       string
		sessionID, itemCtx string
		externallyRouted   bool
		visibilityExcluded bool
		agentOf, itemLast  string
		want               bool
	}{
		{
			name:      "eligible_reopen_with_session_and_new_last",
			source:    "lark",
			kind:      assistant.KindGroup,
			sessionID: "s-existing",
			itemCtx:   "Alice: follow-up question",
			agentOf:   "900",
			itemLast:  "1060",
			want:      true,
		},
		{
			name:         "twin_disabled",
			twinDisabled: true,
			source:       "lark",
			kind:         assistant.KindGroup,
			sessionID:    "s-existing",
			itemCtx:      "Alice: follow-up",
			agentOf:      "900",
			itemLast:     "1060",
			want:         false,
		},
		{
			name:      "policy_twin_never",
			twinNever: true,
			source:    "lark",
			kind:      assistant.KindGroup,
			sessionID: "s-existing",
			itemCtx:   "Alice: follow-up",
			agentOf:   "900",
			itemLast:  "1060",
			want:      false,
		},
		{
			name:      "no_existing_session",
			source:    "lark",
			kind:      assistant.KindGroup,
			sessionID: "",
			itemCtx:   "Alice: follow-up",
			agentOf:   "900",
			itemLast:  "1060",
			want:      false,
		},
		{
			name:      "empty_context_would_be_skipped_by_escalate",
			source:    "lark",
			kind:      assistant.KindGroup,
			sessionID: "s-existing",
			itemCtx:   "",
			agentOf:   "900",
			itemLast:  "1060",
			want:      false,
		},
		{
			name:             "externally_routed_would_be_skipped_by_escalate",
			source:           "lark",
			kind:             assistant.KindGroup,
			sessionID:        "s-existing",
			itemCtx:          "Alice: follow-up",
			externallyRouted: true,
			agentOf:          "900",
			itemLast:         "1060",
			want:             false,
		},
		{
			name:               "visibility_excluded_would_be_skipped_by_escalate",
			source:             "lark",
			kind:               assistant.KindGroup,
			sessionID:          "s-existing",
			itemCtx:            "Alice: follow-up",
			visibilityExcluded: true,
			agentOf:            "900",
			itemLast:           "1060",
			want:               false,
		},
		{
			name:      "larkcli_bot_handoff_excluded",
			source:    "larkcli",
			kind:      "bot_handoff",
			sessionID: "s-existing",
			itemCtx:   "Owner: command",
			agentOf:   "900",
			itemLast:  "1060",
			want:      false,
		},
		{
			name:      "unchanged_last_rejected_even_if_previously_interrupted",
			source:    "lark",
			kind:      assistant.KindGroup,
			sessionID: "s-existing",
			itemCtx:   "Alice: follow-up",
			agentOf:   "1060",
			itemLast:  "1060",
			want:      false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inboxreconcile.ShouldReopenIntoLooking(
				tc.twinDisabled, tc.twinNever, tc.source, tc.kind,
				tc.sessionID, tc.itemCtx, tc.externallyRouted, tc.visibilityExcluded,
				tc.agentOf, tc.itemLast,
			)
			if got != tc.want {
				t.Fatalf("ShouldReopenIntoLooking() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsUnstartedLookingCompiledPendingAndQueuePolicyReleaseKey(t *testing.T) {
	if !inboxreconcile.IsUnstartedLooking(true, true, "s1", "900", "1060", false, false, false, false) {
		t.Fatal("expected unstarted reopened Looking item to return true")
	}
	for _, tc := range []struct {
		name              string
		open, looking     bool
		sessionID         string
		agentOf, itemLast string
		hasStartedAt      bool
		wake, hasReady    bool
		savingRetry       bool
	}{
		{"closed", false, true, "s1", "900", "1060", false, false, false, false},
		{"not_looking", true, false, "s1", "900", "1060", false, false, false, false},
		{"no_session", true, true, "", "900", "1060", false, false, false, false},
		{"already_escalated_same_last", true, true, "s1", "1060", "1060", false, false, false, false},
		{"started_at_set", true, true, "s1", "900", "1060", true, false, false, false},
		{"wake_set", true, true, "s1", "900", "1060", false, true, false, false},
		{"ready_pending", true, true, "s1", "900", "1060", false, false, true, false},
		{"saving_retry", true, true, "s1", "900", "1060", false, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if inboxreconcile.IsUnstartedLooking(tc.open, tc.looking, tc.sessionID, tc.agentOf, tc.itemLast, tc.hasStartedAt, tc.wake, tc.hasReady, tc.savingRetry) {
				t.Fatalf("expected false for %s", tc.name)
			}
		})
	}

	compiledCases := []struct {
		name                        string
		applies, hasSnap            bool
		snapCV, curCV               string
		snapRev, policyRev, snapErr string
		requireReview, snapReviewed bool
		want                        bool
	}{
		{"not_applicable", false, false, "", "cv1", "", "rev1", "", false, false, false},
		{"missing_snapshot", true, false, "", "cv1", "", "rev1", "", false, false, true},
		{"stale_content_version", true, true, "cv0", "cv1", "rev1", "rev1", "", false, false, true},
		{"stale_content_version_even_with_prior_error", true, true, "cv0", "cv1", "rev1", "rev1", "old err", false, false, true},
		{"stale_policy_revision", true, true, "cv1", "cv1", "rev0", "rev1", "", false, false, true},
		{"current_snapshot_unreviewed_when_review_required", true, true, "cv1", "cv1", "rev1", "rev1", "", true, false, true},
		{"current_snapshot_error_settled_fail_closed", true, true, "cv1", "cv1", "rev1", "rev1", "classifier failed", true, false, false},
		{"current_snapshot_reviewed", true, true, "cv1", "cv1", "rev1", "rev1", "", true, true, false},
		{"current_snapshot_no_review_required", true, true, "cv1", "cv1", "rev1", "rev1", "", false, false, false},
	}
	for _, tc := range compiledCases {
		t.Run("compiled_pending/"+tc.name, func(t *testing.T) {
			got := inboxreconcile.CompiledReplyPolicyPending(
				tc.applies, tc.hasSnap, tc.snapCV, tc.curCV, tc.snapRev, tc.policyRev, tc.snapErr, tc.requireReview, tc.snapReviewed,
			)
			if got != tc.want {
				t.Fatalf("CompiledReplyPolicyPending() = %v, want %v", got, tc.want)
			}
		})
	}

	policyCases := []struct {
		name                string
		twinNever           bool
		legacyBlocked       bool
		legacyPending       bool
		compiledPending     bool
		compiledAllowed     bool
		unstartedIneligible bool
		want                string
	}{
		{"twin_never", true, false, false, false, true, false, "assistant-inbox_agent.never"},
		{"legacy_blocked", false, true, false, false, true, false, "assistant-inbox_agent.never"},
		{"unstarted_drift_ineligible", false, false, false, false, true, true, "assistant-inbox_agent.never"},
		{"legacy_pending_waits", false, false, true, false, false, false, ""},
		{"compiled_pending_waits", false, false, false, true, false, false, ""},
		{"compiled_blocked", false, false, false, false, false, false, "assistant-inbox_agent.reply_policy_blocked"},
		{"allowed", false, false, false, false, true, false, ""},
	}
	for _, tc := range policyCases {
		t.Run("policy/"+tc.name, func(t *testing.T) {
			got := inboxreconcile.QueuePolicyReleaseKey(
				tc.twinNever, tc.legacyBlocked, tc.legacyPending, tc.compiledPending, tc.compiledAllowed, tc.unstartedIneligible,
			)
			if got != tc.want {
				t.Fatalf("QueuePolicyReleaseKey() = %q, want %q", got, tc.want)
			}
		})
	}

	if got := inboxreconcile.FallbackEventTitle("ChatA：Release check", "ChatA"); got != "Release check" {
		t.Fatalf("FallbackEventTitle trimmed prefix = %q", got)
	}
	if got := inboxreconcile.FallbackEventTitle("ChatA：", "ChatA"); got != "ChatA：" {
		t.Fatalf("FallbackEventTitle empty remainder = %q", got)
	}
}

type reopenGroupTestHub struct {
	*deliveryTestHub
	cfg          w.InboxConfig
	helloModels  w.HubModels
	onSend       func(sessionID string)
	targetEvent  string
	appendRule   connector.Tier
	appendKind   string
	appendCtx    string
	appendLast   string
	appendAt     time.Time
	sentTexts    []string
	appendCalls  int
	fallbackSeen int
}

func newReopenGroupTestHub(cfg w.InboxConfig, sessions ...proto.Session) *reopenGroupTestHub {
	return &reopenGroupTestHub{
		deliveryTestHub: newDeliveryTestHub(sessions...),
		cfg:             cfg,
	}
}

func (h *reopenGroupTestHub) Hello(ctx context.Context) (assistant.Hello, error) {
	out, err := h.deliveryTestHub.Hello(ctx)
	out.Models = h.helloModels
	return out, err
}

func (h *reopenGroupTestHub) AppCall(ctx context.Context, call assistant.AppCall) (json.RawMessage, error) {
	switch call.Method {
	case w.InboxConfigMethod:
		h.mu.Lock()
		h.configCalls++
		cfg := h.cfg
		h.mu.Unlock()
		return json.Marshal(cfg)
	case w.InboxGroupFallback:
		var in struct {
			Source   string                  `json:"source"`
			Fallback connector.GroupFallback `json:"fallback"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.mu.Lock()
		h.fallbackSeen++
		target := h.targetEvent
		h.mu.Unlock()
		var assigns []connector.GroupAssign
		if target != "" {
			assigns = append(assigns, connector.GroupAssign{Message: "m1060", Event: target})
		}
		return json.Marshal(connector.GroupFallbackResult{Assign: assigns})
	case w.InboxGroupAppend:
		var in struct {
			Source string                `json:"source"`
			Append connector.GroupAppend `json:"append"`
		}
		_ = json.Unmarshal(call.Params, &in)
		h.mu.Lock()
		h.appendCalls++
		at := h.appendAt
		if at.IsZero() {
			at = time.Now().UTC()
		}
		kind := h.appendKind
		if kind == "" {
			kind = assistant.KindGroup
		}
		last := h.appendLast
		if last == "" {
			last = "1060"
		}
		itemCtx := h.appendCtx
		ruleTier := h.appendRule
		h.mu.Unlock()
		meta, _ := json.Marshal(map[string]any{"messages": []string{"m900", "m1060"}})
		isGroup := kind == assistant.KindGroup
		larkExtra, _ := json.Marshal(assistant.InboxLark{
			AccountID:     1,
			FeedID:        "F1",
			IsGroup:       isGroup,
			StartPosition: "900",
		})
		thing := connector.InboxThing{
			ID:      in.Append.Event,
			Thread:  in.Append.Thread,
			Kind:    kind,
			Title:   "Release follow-up",
			Sender:  "Alice",
			Preview: "Could you double-check the rollout?",
			Context: itemCtx,
			At:      at,
			Last:    last,
			Meta:    meta,
			Tier:    ruleTier,
			Extra: &connector.ThingExtra{
				Source:      "lark",
				Account:     "feishu",
				AccountName: "Example Chat",
				Count:       2,
				RuleTier:    string(ruleTier),
				Lark:        larkExtra,
			},
		}
		return json.Marshal(map[string]any{"thing": thing})
	default:
		return h.deliveryTestHub.AppCall(ctx, call)
	}
}

func (h *reopenGroupTestHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistant.DeviceSessionSend || call.Method == assistant.DeviceSessionSendOnce {
		var args struct {
			SessionID string `json:"session_id"`
			Text      string `json:"text"`
		}
		_ = json.Unmarshal(call.Params, &args)
		h.mu.Lock()
		h.sentTexts = append(h.sentTexts, args.Text)
		hook := h.onSend
		h.mu.Unlock()
		if hook != nil {
			hook(args.SessionID)
		}
	}
	return h.deliveryTestHub.DeviceCall(ctx, call)
}

func seedClosedGroupedItem(t *testing.T, st *failingReconcileStore, id, tier, kind string, priorStartedAt, doneAt time.Time, pending []map[string]any, back string) {
	t.Helper()
	seedClosedGroupedItemWith(t, st, id, tier, kind, "s-existing", priorStartedAt, doneAt, pending, back, nil)
}

func seedClosedGroupedItemWith(t *testing.T, st *failingReconcileStore, id, tier, kind, sessionID string, priorStartedAt, doneAt time.Time, pending []map[string]any, back string, extra map[string]any) {
	t.Helper()
	meta, _ := json.Marshal(map[string]any{"messages": []string{"m900"}})
	isGroup := kind == assistant.KindGroup
	agent := map[string]any{
		"state":      assistant.AgentSkipped,
		"machine_id": "server",
		"session_id": sessionID,
		"of":         "900",
		"started_at": priorStartedAt.UTC(),
		"wake":       false,
	}
	if len(pending) > 0 {
		agent["pending"] = pending
	}
	if back != "" {
		agent["back"] = back
	}
	row := map[string]any{
		"id":         id,
		"source":     "lark",
		"kind":       kind,
		"account":    "feishu",
		"title":      "Release follow-up",
		"sender":     "Bob",
		"preview":    "Earlier update",
		"count":      1,
		"last":       "900",
		"triaged_at": "900",
		"triaged_by": "model",
		"tier":       tier,
		"summary":    "Earlier rollout completed",
		"context":    "Bob: rollout finished",
		"started_at": priorStartedAt.UTC(),
		"updated_at": doneAt.UTC(),
		"done_at":    doneAt.UTC(),
		"done_by":    "user",
		"meta":       json.RawMessage(meta),
		"group":      map[string]any{"connector": "lark", "thread": "chat:F1"},
		"lark": map[string]any{
			"account_id":     1,
			"feed_id":        "F1",
			"is_group":       isGroup,
			"start_position": "900",
		},
		"handling": map[string]any{
			"owner":      assistant.HandlingOwner,
			"state":      assistant.HandlingDone,
			"machine_id": "server",
			"session_id": sessionID,
			"since":      doneAt.UTC(),
		},
		"agent": agent,
	}
	for k, v := range extra {
		row[k] = v
	}
	seedInboxItemJSON(t, st, row)
}

func sendReopenBatch(t *testing.T, ctx context.Context, svc *assistant.Service, seq uint64, kind string) {
	t.Helper()
	err := svc.InboxCollected(ctx, w.InboxRound{
		Epoch:  "ep-reopen",
		Seq:    seq,
		Round:  w.RoundPoll,
		Replay: true,
		Sources: []w.InboxSource{{
			ID:       "lark",
			Name:     "Example Chat",
			Group:    true,
			Meta:     true,
			Migrated: true,
			Things: []connector.InboxThing{{
				Thread:  "chat:F1",
				Kind:    kind,
				Title:   "Release follow-up",
				Context: "Alice: could you double-check the rollout?",
				At:      time.Now().UTC(),
				Group: &connector.ThingGroup{
					Batch: fmt.Sprintf("chat:F1@%d", seq),
					New:   []string{"m1060"},
				},
			}},
		}},
	})
	if err != nil {
		t.Fatalf("InboxCollected(reopen seq=%d): %v", seq, err)
	}
}

func newMockReplyPolicyModel(t *testing.T, category, reason string, classifyCalls *atomic.Int32) w.HubModels {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var body struct {
			System   string            `json:"system"`
			Tools    []json.RawMessage `json:"tools"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Group-relating calls use tools and fall back immediately to group.fallback without triggering busy backoff.
		if len(body.Tools) > 0 || strings.Contains(body.System, "messages_before") || strings.Contains(body.System, "assign") {
			rw.Header().Set("Content-Type", "application/json")
			rw.WriteHeader(http.StatusBadRequest)
			_, _ = rw.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"fallback to structural grouping"}}`))
			return
		}
		if classifyCalls != nil {
			classifyCalls.Add(1)
		}
		resJSON, _ := json.Marshal(map[string]any{"category": category, "reason": reason})
		payload, _ := json.Marshal(map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(resJSON)}},
		})
		rw.Header().Set("Content-Type", "application/json")
		_, _ = rw.Write(payload)
	}))
	t.Cleanup(srv.Close)
	keyFile := filepath.Join(t.TempDir(), "api.key")
	if err := os.WriteFile(keyFile, []byte("synthetic-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	return w.HubModels{
		AI: aiwire.Config{BaseURL: srv.URL, APIKeyFile: keyFile, Model: "synthetic-model"},
	}
}

func hasFailedChain(it assistant.InboxItem) bool {
	return slices.ContainsFunc(it.Chain, func(e assistant.InboxChainEntry) bool {
		return e.Kind == assistant.ChainFailed
	})
}

func TestServiceReopenWithStaleStartedAtWakesExistingSessionWithoutFalseSweep(t *testing.T) {
	closedRendered := strings.TrimSpace(prompts.RenderInboxHandlingNote(prompts.NoteClosed, prompts.InboxHandlingNote{
		Language: "English",
		Owner:    "Owner",
		Text:     "user",
	}))
	if closedRendered == "" {
		t.Fatal("rendered NoteClosed must be non-empty")
	}

	cases := []struct {
		name      string
		staleAge  time.Duration
		tier      string
		ruleTier  connector.Tier
		expectMsg string
	}{
		{
			name:      "stale_8m_in_no_draft_window_tier_fyi",
			staleAge:  8 * time.Minute,
			tier:      assistant.TierFYI,
			ruleTier:  connector.TierFYI,
			expectMsg: "Alice: could you double-check the rollout?",
		},
		{
			name:      "stale_8m_in_no_draft_window_tier_action",
			staleAge:  8 * time.Minute,
			tier:      assistant.TierAction,
			ruleTier:  connector.TierAction,
			expectMsg: "Alice: could you double-check the rollout?",
		},
		{
			name:      "stale_25m_past_timeout_tier_fyi",
			staleAge:  25 * time.Minute,
			tier:      assistant.TierFYI,
			ruleTier:  connector.TierFYI,
			expectMsg: "Alice: could you double-check the rollout?",
		},
		{
			name:      "stale_25m_past_timeout_tier_action",
			staleAge:  25 * time.Minute,
			tier:      assistant.TierAction,
			ruleTier:  connector.TierAction,
			expectMsg: "Alice: could you double-check the rollout?",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			reopenStart := time.Now().UTC().Add(-time.Second)
			now := time.Now().UTC()
			st := &failingReconcileStore{}
			const itemID = "lark:F1:900"
			seedClosedGroupedItem(t, st, itemID, tc.tier, assistant.KindDM,
				now.Add(-tc.staleAge), now.Add(-tc.staleAge+30*time.Second),
				[]map[string]any{{"name": prompts.NoteClosed, "text": "user"}},
				assistant.HandlingWaiting,
			)

			hub := newReopenGroupTestHub(
				w.InboxConfig{Agent: w.InboxAgentConfig{Enabled: true, Concurrency: 4, TimeoutMinutes: 15}},
				proto.Session{
					MachineID:    "server",
					SessionID:    "s-existing",
					Assistant:    true,
					Status:       proto.StatusIdle,
					Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
				},
			)
			hub.targetEvent = itemID
			hub.appendRule = tc.ruleTier
			hub.appendKind = assistant.KindDM
			hub.appendCtx = tc.expectMsg

			svc := assistant.New(assistant.Options{
				Hub:     hub,
				Store:   func() assistant.Store { return st },
				Modules: []modapi.Module{},
				Logf:    t.Logf,
			})

			sendReopenBatch(t, ctx, svc, 1, assistant.KindDM)

			waitUntil(t, 5*time.Second, "reopened message delivered to existing session", func() bool {
				hub.mu.Lock()
				sends := hub.sendCalls
				hub.mu.Unlock()
				if sends == 0 {
					return false
				}
				it := readStoredInboxItem(t, st, itemID)
				return it.Agent != nil && it.Agent.Of == "1060" && !it.Agent.Wake && len(it.Agent.Pending) == 0
			})

			it := readStoredInboxItem(t, st, itemID)
			if it.DoneAt != nil {
				t.Fatalf("item remained done after reopen: %+v", it)
			}
			if it.Handling == nil || it.Handling.State != assistant.HandlingLooking {
				t.Fatalf("handling = %+v, want HandlingLooking (not HandlingFailed)", it.Handling)
			}
			if hasFailedChain(it) {
				t.Fatalf("unexpected ChainFailed entry after reopen: %+v", it.Chain)
			}
			if it.Agent == nil || it.Agent.SessionID != "s-existing" || it.Agent.Of != "1060" {
				t.Fatalf("agent = %+v, want existing session s-existing at Of=1060", it.Agent)
			}
			if it.Agent.StartedAt == nil || it.Agent.StartedAt.Before(reopenStart) {
				t.Fatalf("agent.StartedAt = %v, want fresh clock >= %v", it.Agent.StartedAt, reopenStart)
			}
			if it.Agent.Back != "" {
				t.Fatalf("stale prior Back = %q survived reopen, want empty", it.Agent.Back)
			}

			hub.mu.Lock()
			starts := hub.startCalls
			sentSessions := slices.Clone(hub.sentSessions)
			sentTexts := slices.Clone(hub.sentTexts)
			hub.mu.Unlock()
			if starts != 0 {
				t.Fatalf("startCalls = %d, want 0 (should reuse existing session)", starts)
			}
			if !slices.Equal(sentSessions, []string{"s-existing"}) {
				t.Fatalf("sentSessions = %v, want [s-existing]", sentSessions)
			}
			if len(sentTexts) != 1 || !strings.Contains(sentTexts[0], tc.expectMsg) {
				t.Fatalf("sentTexts = %v, want new message context %q", sentTexts, tc.expectMsg)
			}
			if strings.Contains(sentTexts[0], "\n\n---\n\n") || strings.Contains(sentTexts[0], closedRendered) {
				t.Fatalf("stale close note leaked into reopened delivery:\n%s", sentTexts[0])
			}
		})
	}
}

func TestServiceReopenGenuineNoDraftAndTimeoutStillDetectedAfterNewRoundStarts(t *testing.T) {
	cases := []struct {
		name          string
		sessionStatus string
		roundAge      time.Duration
	}{
		{
			name:          "genuine_no_draft_after_reopened_round_starts",
			sessionStatus: proto.StatusIdle,
			roundAge:      2 * time.Minute,
		},
		{
			name:          "genuine_timeout_after_reopened_round_starts",
			sessionStatus: proto.StatusWorking,
			roundAge:      20 * time.Minute,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC()
			st := &failingReconcileStore{}
			const itemID = "lark:F1:900"
			seedClosedGroupedItem(t, st, itemID, assistant.TierFYI, assistant.KindDM,
				now.Add(-25*time.Minute), now.Add(-24*time.Minute), nil, "")

			hub := newReopenGroupTestHub(
				w.InboxConfig{Agent: w.InboxAgentConfig{Enabled: true, Concurrency: 4, TimeoutMinutes: 15}},
				proto.Session{
					MachineID:    "server",
					SessionID:    "s-existing",
					Assistant:    true,
					Status:       proto.StatusIdle,
					Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
				},
			)
			hub.targetEvent = itemID
			hub.appendRule = connector.TierFYI
			hub.appendKind = assistant.KindDM
			hub.appendCtx = "Alice: please check the build status"

			svc := assistant.New(assistant.Options{
				Hub:     hub,
				Store:   func() assistant.Store { return st },
				Modules: []modapi.Module{},
				Logf:    t.Logf,
			})
			sendReopenBatch(t, ctx, svc, 1, assistant.KindDM)
			waitUntil(t, 5*time.Second, "reopened round started and delivered", func() bool {
				it := readStoredInboxItem(t, st, itemID)
				return it.Handling != nil && it.Handling.State == assistant.HandlingLooking &&
					it.Agent != nil && it.Agent.Of == "1060" && !it.Agent.Wake && it.Agent.StartedAt != nil
			})

			// Simulate tc.roundAge elapsing after the new round genuinely started, then sweep in a fresh Service.
			reopened := readStoredInboxItem(t, st, itemID)
			aged := now.Add(-tc.roundAge)
			reopened.Agent.StartedAt = &aged
			raw, err := json.Marshal(reopened)
			if err != nil {
				t.Fatal(err)
			}
			st.mu.Lock()
			st.items[itemID] = raw
			st.mu.Unlock()

			hub2 := newDeliveryTestHub(proto.Session{
				MachineID:    "server",
				SessionID:    "s-existing",
				Assistant:    true,
				Status:       tc.sessionStatus,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			})
			svc2 := assistant.New(assistant.Options{
				Hub:     hub2,
				Store:   func() assistant.Store { return st },
				Modules: []modapi.Module{},
				Logf:    t.Logf,
			})
			triggerInboxPass(t, ctx, svc2, 2)

			waitUntil(t, 5*time.Second, "genuine failure detected on reopened round", func() bool {
				it := readStoredInboxItem(t, st, itemID)
				return it.Handling != nil && it.Handling.State == assistant.HandlingFailed
			})

			failed := readStoredInboxItem(t, st, itemID)
			if !hasFailedChain(failed) || failed.Handling.Error == "" {
				t.Fatalf("expected failed handling with error and ChainFailed, got handling=%+v chain=%+v", failed.Handling, failed.Chain)
			}
		})
	}
}

func TestServiceReopenWithGroupDebounceDeliversAfterWindowWithFreshClock(t *testing.T) {
	ctx := t.Context()
	reopenStart := time.Now().UTC().Add(-time.Second)
	now := time.Now().UTC()
	st := &failingReconcileStore{}
	const itemID = "lark:F1:900"
	seedClosedGroupedItem(t, st, itemID, assistant.TierFYI, assistant.KindGroup,
		now.Add(-25*time.Minute), now.Add(-24*time.Minute), nil, "")

	hub := newReopenGroupTestHub(
		w.InboxConfig{
			Agent: w.InboxAgentConfig{
				Enabled:              true,
				Concurrency:          4,
				TimeoutMinutes:       15,
				GroupDebounceSeconds: 1,
			},
		},
		proto.Session{
			MachineID:    "server",
			SessionID:    "s-existing",
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		},
	)
	hub.targetEvent = itemID
	hub.appendRule = connector.TierFYI
	hub.appendKind = assistant.KindGroup
	hub.appendCtx = "Alice: quick group follow-up"
	hub.appendAt = time.Now().UTC()

	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})
	sendReopenBatch(t, ctx, svc, 1, assistant.KindGroup)

	// Wait for debounce window (~1s) to elapse and deliver cleanly to s-existing.
	waitUntil(t, 5*time.Second, "debounced reopened group message delivered", func() bool {
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends == 0 {
			return false
		}
		it := readStoredInboxItem(t, st, itemID)
		return it.Agent != nil && it.Agent.Of == "1060" && !it.Agent.Wake && it.Agent.DebounceUntil.IsZero()
	})

	it := readStoredInboxItem(t, st, itemID)
	if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || hasFailedChain(it) {
		t.Fatalf("debounced reopen falsely failed: handling=%+v chain=%+v", it.Handling, it.Chain)
	}
	if it.Agent.StartedAt == nil || it.Agent.StartedAt.Before(reopenStart) {
		t.Fatalf("debounced reopen did not refresh StartedAt: got %v, want >= %v", it.Agent.StartedAt, reopenStart)
	}
}

func TestServiceCompiledReplyPolicyRaceAndBlockOnReopen(t *testing.T) {
	t.Run("unclassified_reopen_during_in_flight_handpass_is_not_prematurely_released", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const itemID = "lark:F1:900"
		// Seed a closed TierFYI item carrying a stale ReplyPolicy snapshot from the prior closed round.
		seedClosedGroupedItemWith(t, st, itemID, assistant.TierFYI, assistant.KindDM, "s-existing",
			now.Add(-25*time.Minute), now.Add(-24*time.Minute), nil, "",
			map[string]any{
				"reply_policy": map[string]any{
					"category":        "ordinary_coordination",
					"route":           w.ReplyRouteOwnerDraft,
					"content_version": "3\x00900\x00Bob: rollout finished",
					"policy_revision": "rev-1",
					"at":              now.Add(-25 * time.Minute),
				},
			},
		)

		// Seed an unrelated non-lark open item with a pending note to s-trigger so handPass #1 calls
		// deliverPending() right after gateReplyPolicyQueue() and right before startInboxAgents().
		seedInboxItemJSON(t, st, map[string]any{
			"id":         "mail:trigger-hook",
			"source":     "mail",
			"kind":       assistant.KindMail,
			"title":      "Trigger pass hook",
			"last":       "1",
			"triaged_at": "1",
			"tier":       assistant.TierAction,
			"summary":    "Active mail item",
			"context":    "Alice: ping",
			"started_at": now.Add(-time.Minute),
			"updated_at": now,
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingLooking,
				"machine_id": "server",
				"session_id": "s-trigger",
				"since":      now,
			},
			"agent": map[string]any{
				"state":      assistant.AgentRunning,
				"machine_id": "server",
				"session_id": "s-trigger",
				"of":         "1",
				"started_at": now,
				"wake":       true,
				"pending": []map[string]any{{
					"name":    prompts.NoteNewMessages,
					"context": "Alice: ping",
				}},
			},
		})

		hub := newReopenGroupTestHub(
			w.InboxConfig{
				Agent: w.InboxAgentConfig{Enabled: true, Concurrency: 4, TimeoutMinutes: 15},
				ReplyPolicy: &w.InboxReplyPolicyConfig{
					Enabled:  true,
					Revision: "rev-1",
					Sources:  []string{"lark"},
					Categories: map[string]string{
						"ordinary_coordination": w.ReplyRouteOwnerDraft,
						"approval_commitment":   w.ReplyRouteOwnerOnly,
					},
				},
			},
			proto.Session{
				MachineID:    "server",
				SessionID:    "s-existing",
				Assistant:    true,
				Status:       proto.StatusIdle,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			},
			proto.Session{
				MachineID:    "server",
				SessionID:    "s-trigger",
				Assistant:    true,
				Status:       proto.StatusIdle,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			},
		)
		var classifyCalls atomic.Int32
		hub.helloModels = newMockReplyPolicyModel(t, "ordinary_coordination", "routine follow-up", &classifyCalls)
		hub.targetEvent = itemID
		hub.appendRule = connector.TierFYI
		hub.appendKind = assistant.KindDM
		hub.appendCtx = "Alice: can we sync at 3pm?"

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})

		// Inject the concurrent reopen inside handPass #1's deliverPending() call for s-trigger — strictly AFTER
		// gateReplyPolicyQueue() (which skipped the closed item) and strictly BEFORE startInboxAgents() (with
		// neither b.running, b.cfgMu, nor b.mu held). startInboxAgents then inspects an unstartedLooking TierFYI
		// item with a stale ReplyPolicy snapshot and MUST wait for handPass #2 instead of releasing it.
		var reopenedOnce atomic.Bool
		var classifyBeforeStart atomic.Int32
		classifyBeforeStart.Store(-1)
		hookDone := make(chan error, 1)
		hub.onSend = func(sid string) {
			if sid != "s-trigger" || !reopenedOnce.CompareAndSwap(false, true) {
				return
			}
			go func() {
				_ = svc.InboxCollected(ctx, w.InboxRound{
					Epoch:  "ep-reopen",
					Seq:    2,
					Round:  w.RoundPoll,
					Replay: true,
					Sources: []w.InboxSource{{
						ID:       "lark",
						Name:     "Example Chat",
						Group:    true,
						Meta:     true,
						Migrated: true,
						Things: []connector.InboxThing{{
							Thread:  "chat:F1",
							Kind:    assistant.KindDM,
							Title:   "Release follow-up",
							Context: "Alice: can we sync at 3pm?",
							At:      time.Now().UTC(),
							Group: &connector.ThingGroup{
								Batch: "chat:F1@2",
								New:   []string{"m1060"},
							},
						}},
					}},
				})
			}()
			tick := time.NewTicker(10 * time.Millisecond)
			defer tick.Stop()
			timer := time.NewTimer(5 * time.Second)
			defer timer.Stop()
			for {
				it := readStoredInboxItem(t, st, itemID)
				if it.DoneAt == nil && it.Last == "1060" && it.Handling != nil && it.Handling.State == assistant.HandlingLooking {
					classifyBeforeStart.Store(classifyCalls.Load())
					hookDone <- nil
					return
				}
				select {
				case <-tick.C:
				case <-timer.C:
					hookDone <- fmt.Errorf("timed out waiting for concurrent putEvent reopened item before startInboxAgents")
					return
				}
			}
		}

		passStart := time.Now().UTC().Add(-time.Second)
		triggerInboxPass(t, ctx, svc, 1)
		if err := <-hookDone; err != nil {
			t.Fatal(err)
		}
		if got := classifyBeforeStart.Load(); got != 0 {
			t.Fatalf("expected unclassified reopen before startInboxAgents in handPass #1, got classifyCalls=%d", got)
		}

		// handPass #2 (scheduled by writeGroup's handInbox) must classify the new content and deliver NoteNewMessages.
		waitUntil(t, 5*time.Second, "TierFYI reopened item classified and delivered on follow-up handPass", func() bool {
			hub.mu.Lock()
			delivered := slices.Contains(hub.sentSessions, "s-existing")
			hub.mu.Unlock()
			if !delivered {
				return false
			}
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.Of == "1060" && !it.Agent.Wake && len(it.Agent.Pending) == 0
		})

		it := readStoredInboxItem(t, st, itemID)
		if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || hasFailedChain(it) {
			t.Fatalf("concurrent reply_policy reopen prematurely released or failed: handling=%+v chain=%+v", it.Handling, it.Chain)
		}
		if it.Agent.StartedAt == nil || it.Agent.StartedAt.Before(passStart) {
			t.Fatalf("expected fresh StartedAt, got %v", it.Agent.StartedAt)
		}
		if it.ReplyPolicy == nil || it.ReplyPolicy.Error != "" || it.ReplyPolicy.Category != "ordinary_coordination" || it.ReplyPolicy.Route != w.ReplyRouteOwnerDraft {
			t.Fatalf("expected classified owner_draft snapshot, got %+v", it.ReplyPolicy)
		}
		for _, e := range it.Chain {
			if e.Kind == assistant.ChainConcluded {
				t.Fatalf("spurious ChainConcluded recorded during concurrent reply_policy reopen: %+v", it.Chain)
			}
		}
	})

	t.Run("classified_owner_only_reopen_releases_cleanly_to_handling_done", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const itemID = "lark:F1:900"
		seedClosedGroupedItem(t, st, itemID, assistant.TierAction, assistant.KindDM,
			now.Add(-25*time.Minute), now.Add(-24*time.Minute), nil, "")

		hub := newReopenGroupTestHub(
			w.InboxConfig{
				Agent: w.InboxAgentConfig{Enabled: true, Concurrency: 1, TimeoutMinutes: 15},
				ReplyPolicy: &w.InboxReplyPolicyConfig{
					Enabled:  true,
					Revision: "rev-1",
					Sources:  []string{"lark"},
					Categories: map[string]string{
						"ordinary_coordination": w.ReplyRouteOwnerDraft,
						"approval_commitment":   w.ReplyRouteOwnerOnly,
					},
				},
			},
			proto.Session{
				MachineID:    "server",
				SessionID:    "s-existing",
				Assistant:    true,
				Status:       proto.StatusIdle,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			},
		)
		hub.helloModels = newMockReplyPolicyModel(t, "approval_commitment", "owner approval required", nil)
		hub.targetEvent = itemID
		hub.appendRule = connector.TierAction
		hub.appendKind = assistant.KindDM
		hub.appendCtx = "Alice: please approve the budget request"

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		sendReopenBatch(t, ctx, svc, 1, assistant.KindDM)

		waitUntil(t, 5*time.Second, "policy-blocked reopened item released to HandlingDone", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.DoneAt == nil && it.Last == "1060" && it.Handling != nil && it.Handling.State == assistant.HandlingDone
		})

		it := readStoredInboxItem(t, st, itemID)
		if it.ReplyPolicy == nil || it.ReplyPolicy.Error != "" || it.ReplyPolicy.Category != "approval_commitment" || it.ReplyPolicy.Route != w.ReplyRouteOwnerOnly {
			t.Fatalf("expected classified owner_only snapshot, got %+v", it.ReplyPolicy)
		}
		if hasFailedChain(it) {
			t.Fatalf("policy-blocked reopen falsely recorded ChainFailed: %+v", it.Chain)
		}
		hub.mu.Lock()
		sends, starts := hub.sendCalls, hub.startCalls
		hub.mu.Unlock()
		if sends != 0 || starts != 0 {
			t.Fatalf("policy-blocked reopen unexpectedly sent/started: sends=%d starts=%d", sends, starts)
		}
	})
}

func TestServiceReopenDeadSessionDetachesAndStartsReplacement(t *testing.T) {
	ctx := t.Context()
	reopenStart := time.Now().UTC().Add(-time.Second)
	now := time.Now().UTC()
	st := &failingReconcileStore{}
	const itemID = "lark:F1:900"
	seedClosedGroupedItemWith(t, st, itemID, assistant.TierFYI, assistant.KindDM, "s-dead",
		now.Add(-25*time.Minute), now.Add(-24*time.Minute), nil, "", nil)

	hub := newReopenGroupTestHub(
		w.InboxConfig{Agent: w.InboxAgentConfig{Enabled: true, Concurrency: 4, TimeoutMinutes: 15}},
		proto.Session{
			MachineID:    "server",
			SessionID:    "s-dead",
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		},
	)
	hub.sendErr = &rpc.Error{Code: "conversation_deleted", Message: "deleted"}
	hub.targetEvent = itemID
	hub.appendRule = connector.TierFYI
	hub.appendKind = assistant.KindDM
	hub.appendCtx = "Alice: follow-up on deleted session"

	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})
	sendReopenBatch(t, ctx, svc, 1, assistant.KindDM)

	waitUntil(t, 5*time.Second, "dead reopened session detached and replaced", func() bool {
		hub.mu.Lock()
		starts := hub.startCalls
		hub.mu.Unlock()
		if starts == 0 {
			return false
		}
		it := readStoredInboxItem(t, st, itemID)
		return it.Agent != nil && it.Agent.SessionID != "" && it.Agent.SessionID != "s-dead"
	})

	it := readStoredInboxItem(t, st, itemID)
	if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || hasFailedChain(it) {
		t.Fatalf("dead-session reopen falsely failed: handling=%+v chain=%+v", it.Handling, it.Chain)
	}
	if !slices.Contains(it.Agent.Lost, "s-dead") {
		t.Fatalf("expected s-dead in Agent.Lost, got %v", it.Agent.Lost)
	}
	if it.Agent.StartedAt == nil || it.Agent.StartedAt.Before(reopenStart) {
		t.Fatalf("expected fresh StartedAt on replacement session, got %v", it.Agent.StartedAt)
	}
}

func TestServiceUnstartedLookingDriftAndPolicyFlipReleaseCleanly(t *testing.T) {
	t.Run("twin_never_flipped_before_handpass_releases_without_waking", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const itemID = "lark:F1:drift-never"
		seedInboxItemJSON(t, st, map[string]any{
			"id":         itemID,
			"source":     "lark",
			"kind":       assistant.KindGroup,
			"title":      "TwinNever Flip",
			"last":       "1060",
			"triaged_at": "1060",
			"tier":       assistant.TierFYI,
			"summary":    "Reopened follow-up",
			"context":    "Alice: follow-up",
			"started_at": now.Add(-time.Hour),
			"updated_at": now.Add(-time.Minute),
			"lark":       map[string]any{"account_id": 1, "feed_id": "F1", "is_group": true},
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingLooking,
				"machine_id": "server",
				"session_id": "s-existing",
				"since":      now.Add(-time.Minute),
			},
			"agent": map[string]any{
				"state":      assistant.AgentRunning,
				"machine_id": "server",
				"session_id": "s-existing",
				"of":         "900",
				"wake":       false,
			},
		})
		_ = st.PutSetting(ctx, "inbox_policies", []map[string]any{{
			"id":     "p-never",
			"source": "lark",
			"tag":    connector.TagChat,
			"value":  "F1",
			"name":   "Group F1",
			"twin":   assistant.TwinNever,
		}})

		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    "s-existing",
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "TwinNever unstartedLooking released to HandlingDone", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Handling != nil && it.Handling.State == assistant.HandlingDone
		})
		it := readStoredInboxItem(t, st, itemID)
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 || hasFailedChain(it) {
			t.Fatalf("TwinNever flip woke session or failed: sends=%d chain=%+v", sends, it.Chain)
		}
	})

	t.Run("externally_routed_drift_releases_without_wedging", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const itemID = "lark:F1:drift-ext"
		seedInboxItemJSON(t, st, map[string]any{
			"id":                itemID,
			"source":            "lark",
			"kind":              assistant.KindGroup,
			"title":             "External Route Drift",
			"last":              "1060",
			"triaged_at":        "1060",
			"tier":              assistant.TierFYI,
			"summary":           "Reopened follow-up",
			"context":           "Alice: follow-up",
			"external_route_of": "1060",
			"started_at":        now.Add(-time.Hour),
			"updated_at":        now.Add(-time.Minute),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingLooking,
				"machine_id": "server",
				"session_id": "s-existing",
				"since":      now.Add(-time.Minute),
			},
			"agent": map[string]any{
				"state":      assistant.AgentRunning,
				"machine_id": "server",
				"session_id": "s-existing",
				"of":         "900",
				"wake":       false,
			},
		})

		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    "s-existing",
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "externally-routed drift released to HandlingDone", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Handling != nil && it.Handling.State == assistant.HandlingDone
		})
		it := readStoredInboxItem(t, st, itemID)
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 || hasFailedChain(it) {
			t.Fatalf("externally-routed drift woke session or failed: sends=%d chain=%+v", sends, it.Chain)
		}
	})

	t.Run("legacy_reply_policy_blocked_unstarted_looking_releases_without_waking", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const itemID = "lark:F1:drift-legacy-rp"
		const itemCtx = "Alice: please approve access"
		cv := strconv.Itoa(len("1060")) + "\x001060\x00" + itemCtx
		seedInboxItemJSON(t, st, map[string]any{
			"id":                  itemID,
			"source":              "lark",
			"kind":                assistant.KindDM,
			"title":               "Legacy Policy Block",
			"last":                "1060",
			"triaged_at":          "1060",
			"tier":                assistant.TierAction,
			"summary":             "Approval request",
			"context":             itemCtx,
			"reply_category":      "approval_permission",
			"reply_mode":          w.ReplyRouteOwnerOnly,
			"reply_classified_of": cv,
			"reply_policy_rev":    "rev-legacy",
			"started_at":          now.Add(-time.Hour),
			"updated_at":          now.Add(-time.Minute),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingLooking,
				"machine_id": "server",
				"session_id": "s-existing",
				"since":      now.Add(-time.Minute),
			},
			"agent": map[string]any{
				"state":      assistant.AgentRunning,
				"machine_id": "server",
				"session_id": "s-existing",
				"of":         "900",
				"wake":       false,
			},
		})

		hub := newReopenGroupTestHub(
			w.InboxConfig{
				Agent: w.InboxAgentConfig{Enabled: true, Concurrency: 4, TimeoutMinutes: 15},
				ReplyPolicy: &w.InboxReplyPolicyConfig{
					Enabled:     true,
					Revision:    "rev-legacy",
					UnknownMode: w.ReplyRouteOwnerOnly,
					Routes:      map[string]string{"approval_permission": w.ReplyRouteOwnerOnly},
				},
			},
			proto.Session{
				MachineID:    "server",
				SessionID:    "s-existing",
				Assistant:    true,
				Status:       proto.StatusIdle,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			},
		)
		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		triggerInboxPass(t, ctx, svc, 1)

		waitUntil(t, 5*time.Second, "legacy-blocked unstartedLooking released to HandlingDone", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.Handling != nil && it.Handling.State == assistant.HandlingDone
		})
		it := readStoredInboxItem(t, st, itemID)
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 || it.Agent.Wake || it.Agent.StartedAt != nil || hasFailedChain(it) {
			t.Fatalf("legacy-blocked unstartedLooking woke or stalled: sends=%d agent=%+v chain=%+v", sends, it.Agent, it.Chain)
		}
	})
}

func TestServiceCloseHandlingClearsStaleStartedAtAndBack(t *testing.T) {
	now := time.Now().UTC()
	st := &failingReconcileStore{}
	const itemID = "lark:F1:close-clear"
	seedInboxItemJSON(t, st, map[string]any{
		"id":         itemID,
		"source":     "lark",
		"kind":       assistant.KindDM,
		"title":      "Close test",
		"last":       "500",
		"triaged_at": "500",
		"tier":       assistant.TierAction,
		"summary":    "Summary",
		"context":    "Alice: hello",
		"started_at": now.Add(-10 * time.Minute),
		"updated_at": now.Add(-10 * time.Minute),
		"handling": map[string]any{
			"owner":      assistant.HandlingOwner,
			"state":      assistant.HandlingLooking,
			"machine_id": "server",
			"session_id": "s-existing",
			"since":      now.Add(-10 * time.Minute),
		},
		"agent": map[string]any{
			"state":      assistant.AgentRunning,
			"machine_id": "server",
			"session_id": "s-existing",
			"of":         "500",
			"started_at": now.Add(-10 * time.Minute),
			"back":       assistant.HandlingWaiting,
			"wake":       false,
		},
	})

	hub := newDeliveryTestHub(proto.Session{
		MachineID:    "server",
		SessionID:    "s-existing",
		Assistant:    true,
		Status:       proto.StatusIdle,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
	})
	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox/"+itemID+"/done", strings.NewReader(`{"done":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(assistant.RoleHeader, "full")
	svc.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /done status = %d body=%s", rec.Code, rec.Body.String())
	}

	it := readStoredInboxItem(t, st, itemID)
	if it.DoneAt == nil || it.Handling == nil || it.Handling.State != assistant.HandlingDone {
		t.Fatalf("item not closed cleanly: done=%v handling=%+v", it.DoneAt, it.Handling)
	}
	if it.Agent == nil || it.Agent.StartedAt != nil || it.Agent.Back != "" {
		t.Fatalf("closeHandling kept stale StartedAt or Back: agent=%+v", it.Agent)
	}
}

func TestServiceAdoptionRefreshesStaleStartedAtBeforeSweep(t *testing.T) {
	ctx := t.Context()
	now := time.Now().UTC()
	st := &failingReconcileStore{}
	const itemID = "lark:F1:adopt-stale"
	seedInboxItemJSON(t, st, map[string]any{
		"id":         itemID,
		"source":     "lark",
		"kind":       assistant.KindDM,
		"title":      "Queued Adopt",
		"last":       "600",
		"triaged_at": "600",
		"tier":       assistant.TierAction,
		"summary":    "Summary",
		"context":    "Alice: ping",
		"started_at": now.Add(-25 * time.Minute),
		"updated_at": now.Add(-25 * time.Minute),
		"handling": map[string]any{
			"owner": assistant.HandlingOwner,
			"state": assistant.HandlingLooking,
			"since": now.Add(-25 * time.Minute),
		},
		"agent": map[string]any{
			"state":      assistant.AgentQueued,
			"of":         "600",
			"started_at": now.Add(-25 * time.Minute),
			"wake":       true,
			"pending":    []map[string]any{{"name": prompts.NoteNewMessages, "context": "Alice: ping"}},
		},
	})
	_ = st.PutSetting(ctx, "assistant.origins", map[string]any{
		"s-adopted": map[string]any{
			"machine_id": "server",
			"origin":     assistant.OriginInbox,
			"ref":        itemID,
			"by":         "start",
			"at":         now.Add(-20 * time.Minute),
		},
	})

	hub := newDeliveryTestHub(proto.Session{
		MachineID:    "server",
		SessionID:    "s-adopted",
		Assistant:    true,
		Status:       proto.StatusIdle,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
	})
	hub.sendErr = &rpc.Error{Code: "unavailable", Message: "temporary node outage"}

	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})

	passStart := time.Now().UTC().Add(-time.Second)
	triggerInboxPass(t, ctx, svc, 1)
	waitUntil(t, 5*time.Second, "queued item adopted existing origin", func() bool {
		it := readStoredInboxItem(t, st, itemID)
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		return sends >= 1 && it.Agent != nil && it.Agent.SessionID == "s-adopted"
	})

	// Run a second pass while send is backed off: must NOT immediately fail as timeout from stale StartedAt.
	hub.mu.Lock()
	beforeCfg := hub.configCalls
	hub.mu.Unlock()
	triggerInboxPass(t, ctx, svc, 2)
	waitUntil(t, 5*time.Second, "second pass after adoption completes", func() bool {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return hub.configCalls >= beforeCfg+2
	})

	it := readStoredInboxItem(t, st, itemID)
	if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || hasFailedChain(it) {
		t.Fatalf("adopted item falsely timed out from stale StartedAt: handling=%+v chain=%+v", it.Handling, it.Chain)
	}
	if it.Agent == nil || it.Agent.StartedAt == nil || it.Agent.StartedAt.Before(passStart) {
		t.Fatalf("adoption did not refresh StartedAt: got %v, want >= %v", it.Agent.StartedAt, passStart)
	}
}

func TestServiceReopenSurvivesDelayedHandPassAndEmptyContextDoesNotWedge(t *testing.T) {
	t.Run("delayed_handpass_or_restart_after_reopen_still_wakes_without_false_sweep", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const itemID = "lark:F1:901"
		// Persisted state right after putEvent reopened the item (StartedAt cleared, HandlingLooking set)
		// followed by a 25-minute delay/restart before handPass runs.
		seedInboxItemJSON(t, st, map[string]any{
			"id":         itemID,
			"source":     "lark",
			"kind":       assistant.KindDM,
			"title":      "Restart Reopen",
			"last":       "1061",
			"triaged_at": "1061",
			"tier":       assistant.TierFYI,
			"summary":    "Follow-up after restart",
			"context":    "Alice: checking in after restart",
			"started_at": now.Add(-time.Hour),
			"updated_at": now.Add(-25 * time.Minute),
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingLooking,
				"machine_id": "server",
				"session_id": "s-existing",
				"since":      now.Add(-25 * time.Minute),
			},
			"agent": map[string]any{
				"state":      assistant.AgentRunning,
				"machine_id": "server",
				"session_id": "s-existing",
				"of":         "900",
				"wake":       false,
			},
		})

		hub := newDeliveryTestHub(proto.Session{
			MachineID:    "server",
			SessionID:    "s-existing",
			Assistant:    true,
			Status:       proto.StatusIdle,
			Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
		})
		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})

		passStart := time.Now().UTC().Add(-time.Second)
		triggerInboxPass(t, ctx, svc, 1)
		waitUntil(t, 5*time.Second, "reopened item escalated and delivered after restart delay", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			if sends == 0 {
				return false
			}
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && it.Agent.Of == "1061" && !it.Agent.Wake
		})

		it := readStoredInboxItem(t, st, itemID)
		if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || hasFailedChain(it) {
			t.Fatalf("delayed handPass falsely swept reopened item: handling=%+v chain=%+v", it.Handling, it.Chain)
		}
		if it.Agent.StartedAt == nil || it.Agent.StartedAt.Before(passStart) {
			t.Fatalf("expected fresh StartedAt after delayed delivery, got %v", it.Agent.StartedAt)
		}
	})

	t.Run("reopen_with_empty_context_does_not_wedge_in_looking", func(t *testing.T) {
		ctx := t.Context()
		now := time.Now().UTC()
		st := &failingReconcileStore{}
		const itemID = "lark:F1:900"
		seedClosedGroupedItem(t, st, itemID, assistant.TierFYI, assistant.KindDM,
			now.Add(-25*time.Minute), now.Add(-24*time.Minute), nil, "")

		hub := newReopenGroupTestHub(
			w.InboxConfig{Agent: w.InboxAgentConfig{Enabled: true, Concurrency: 4, TimeoutMinutes: 15}},
			proto.Session{
				MachineID:    "server",
				SessionID:    "s-existing",
				Assistant:    true,
				Status:       proto.StatusIdle,
				Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
			},
		)
		hub.targetEvent = itemID
		hub.appendRule = connector.TierFYI
		hub.appendKind = assistant.KindDM
		hub.appendCtx = ""

		svc := assistant.New(assistant.Options{
			Hub:     hub,
			Store:   func() assistant.Store { return st },
			Modules: []modapi.Module{},
			Logf:    t.Logf,
		})
		sendReopenBatch(t, ctx, svc, 1, assistant.KindDM)
		waitUntil(t, 5*time.Second, "empty-context reopen saved", func() bool {
			it := readStoredInboxItem(t, st, itemID)
			return it.DoneAt == nil && it.Last == "1060"
		})
		// Ensure handPass completes and does not wedge in HandlingLooking or falsely fail.
		hub.mu.Lock()
		beforeCfg := hub.configCalls
		hub.mu.Unlock()
		triggerInboxPass(t, ctx, svc, 2)
		waitUntil(t, 5*time.Second, "post-reopen handPass finishes", func() bool {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			return hub.configCalls >= beforeCfg+2
		})

		it := readStoredInboxItem(t, st, itemID)
		if it.Handling == nil || it.Handling.State != assistant.HandlingDone || hasFailedChain(it) {
			t.Fatalf("empty-context reopen wedged or failed: handling=%+v chain=%+v", it.Handling, it.Chain)
		}
	})
}
