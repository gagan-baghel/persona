package integration_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDecideGroupReadAction(t *testing.T) {
	if got := inboxreconcile.GroupReadRecordOnly().String(); got != "record_only" {
		t.Fatalf("GroupReadRecordOnly.String() = %q, want record_only", got)
	}
	if got := inboxreconcile.GroupReadWake().String(); got != "wake" {
		t.Fatalf("GroupReadWake.String() = %q, want wake", got)
	}
	if got := inboxreconcile.GroupReadFile().String(); got != "file" {
		t.Fatalf("GroupReadFile.String() = %q, want file", got)
	}
	var zero inboxreconcile.GroupReadAction
	if got := zero.String(); got != "invalid" {
		t.Fatalf("zero GroupReadAction.String() = %q, want invalid", got)
	}

	cases := []struct {
		name             string
		ownOrSelfReplied bool
		hasSuggestion    bool
		handlingActive   bool
		hasConversation  bool
		twinEnabled      bool
		hasFollow        bool
		hasPendingWake   bool
		tier             string
		want             inboxreconcile.GroupReadAction
	}{
		// Rule 1: own send or already self-replied always records Read only.
		{"own_or_self_replied_action_with_conv", true, false, false, true, true, false, false, assistant.TierAction, inboxreconcile.GroupReadRecordOnly()},
		{"own_or_self_replied_fyi_no_conv", true, false, false, false, false, false, false, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},
		{"own_or_self_replied_noise_with_conv", true, false, false, true, true, false, false, assistant.TierNoise, inboxreconcile.GroupReadRecordOnly()},

		// Rule 2: pending suggestion (any kind, including FYI conclusion or legacy draft) records Read only.
		{"pending_suggestion_action_twin_on", false, true, false, true, true, false, false, assistant.TierAction, inboxreconcile.GroupReadRecordOnly()},
		{"pending_suggestion_untriaged_twin_on", false, true, false, true, true, false, false, "", inboxreconcile.GroupReadRecordOnly()},
		{"pending_suggestion_fyi_conclusion_with_conv", false, true, false, true, true, false, false, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},
		{"pending_suggestion_fyi_conclusion_twin_off", false, true, false, true, false, false, false, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},
		{"pending_suggestion_noise_no_conv", false, true, false, false, false, false, false, assistant.TierNoise, inboxreconcile.GroupReadRecordOnly()},

		// Rule 3: active handling (looking, waiting, agent, active slot) records Read only.
		{"handling_active_action", false, false, true, true, true, false, false, assistant.TierAction, inboxreconcile.GroupReadRecordOnly()},
		{"handling_active_untriaged", false, false, true, true, true, false, false, "", inboxreconcile.GroupReadRecordOnly()},
		{"handling_active_fyi_must_not_file", false, false, true, true, true, false, false, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},
		{"handling_active_noise_must_not_file", false, false, true, true, false, false, false, assistant.TierNoise, inboxreconcile.GroupReadRecordOnly()},
		{"handling_active_fyi_no_conv_must_not_file", false, false, true, false, true, false, false, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},

		// Rule 4: non-active FYI/Noise without suggestion, follow-up, or pending wake files regardless of conv or twin.
		{"fyi_with_conv_twin_on_files", false, false, false, true, true, false, false, assistant.TierFYI, inboxreconcile.GroupReadFile()},
		{"fyi_with_conv_twin_off_files", false, false, false, true, false, false, false, assistant.TierFYI, inboxreconcile.GroupReadFile()},
		{"fyi_no_conv_twin_on_files", false, false, false, false, true, false, false, assistant.TierFYI, inboxreconcile.GroupReadFile()},
		{"fyi_no_conv_twin_off_files", false, false, false, false, false, false, false, assistant.TierFYI, inboxreconcile.GroupReadFile()},
		{"noise_with_conv_twin_on_files", false, false, false, true, true, false, false, assistant.TierNoise, inboxreconcile.GroupReadFile()},
		{"noise_with_conv_twin_off_files", false, false, false, true, false, false, false, assistant.TierNoise, inboxreconcile.GroupReadFile()},
		{"noise_no_conv_twin_off_files", false, false, false, false, false, false, false, assistant.TierNoise, inboxreconcile.GroupReadFile()},

		// Rule 4 guards -> fall through to Rule 6 (RecordOnly) when follow or pending wake exists.
		{"fyi_with_follow_record_only", false, false, false, true, true, true, false, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},
		{"fyi_no_conv_with_follow_record_only", false, false, false, false, false, true, false, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},
		{"noise_with_pending_wake_record_only", false, false, false, true, true, false, true, assistant.TierNoise, inboxreconcile.GroupReadRecordOnly()},
		{"fyi_with_pending_wake_no_conv_record_only", false, false, false, false, true, false, true, assistant.TierFYI, inboxreconcile.GroupReadRecordOnly()},

		// Rule 5: non-active Action/untriaged with conv and twin on wakes.
		{"action_with_conv_twin_on_wakes", false, false, false, true, true, false, false, assistant.TierAction, inboxreconcile.GroupReadWake()},
		{"action_with_follow_and_conv_twin_on_wakes", false, false, false, true, true, true, false, assistant.TierAction, inboxreconcile.GroupReadWake()},
		{"action_with_pending_wake_and_conv_twin_on_wakes", false, false, false, true, true, false, true, assistant.TierAction, inboxreconcile.GroupReadWake()},
		{"untriaged_with_conv_twin_on_wakes", false, false, false, true, true, false, false, "", inboxreconcile.GroupReadWake()},

		// Rule 6: otherwise record Read only.
		{"action_no_conv_record_only", false, false, false, false, true, false, false, assistant.TierAction, inboxreconcile.GroupReadRecordOnly()},
		{"action_with_conv_twin_off_record_only", false, false, false, true, false, false, false, assistant.TierAction, inboxreconcile.GroupReadRecordOnly()},
		{"untriaged_no_conv_record_only", false, false, false, false, true, false, false, "", inboxreconcile.GroupReadRecordOnly()},
		{"untriaged_twin_off_record_only", false, false, false, true, false, false, false, "", inboxreconcile.GroupReadRecordOnly()},
		{"unknown_tier_record_only", false, false, false, true, true, false, false, "unknown", inboxreconcile.GroupReadRecordOnly()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inboxreconcile.DecideGroupReadAction(
				tc.ownOrSelfReplied, tc.hasSuggestion, tc.handlingActive,
				tc.hasConversation, tc.twinEnabled, tc.hasFollow, tc.hasPendingWake, tc.tier,
			)
			if got != tc.want {
				t.Fatalf("DecideGroupReadAction() = %v, want %v", got, tc.want)
			}
		})
	}
}

const (
	groupStateTestSource = "example-chat"
	groupStateTestThread = "chat:synthetic-room"
	groupStateTestLast   = "m10"
)

func seedOpenGroupedStateItem(t *testing.T, st *failingReconcileStore, id, kind, tier string, overrides map[string]any) {
	t.Helper()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	row := map[string]any{
		"id":         id,
		"source":     groupStateTestSource,
		"kind":       kind,
		"account":    "example",
		"title":      "Synthetic thread",
		"sender":     "Alex",
		"preview":    "Please review the summary",
		"count":      2,
		"last":       groupStateTestLast,
		"triaged_at": groupStateTestLast,
		"triaged_by": "model",
		"tier":       tier,
		"summary":    "Synthetic summary",
		"context":    "Alex: Please review the summary",
		"started_at": now.Add(-time.Hour),
		"updated_at": now,
		"meta":       json.RawMessage(`{"messages":["m10"]}`),
		"group":      map[string]any{"connector": groupStateTestSource, "thread": groupStateTestThread},
		"chain":      []map[string]any{{"id": "c1", "at": now, "kind": assistant.ChainReceived, "text": "Received message"}},
		"chain_seq":  1,
		"handling": map[string]any{
			"owner":      assistant.HandlingOwner,
			"state":      assistant.HandlingDone,
			"machine_id": "server",
			"session_id": "s-existing",
			"since":      now,
		},
		"agent": map[string]any{
			"state":      assistant.AgentSkipped,
			"machine_id": "server",
			"session_id": "s-existing",
			"of":         groupStateTestLast,
			"wake":       false,
		},
	}
	for k, v := range overrides {
		if v == nil {
			delete(row, k)
		} else {
			row[k] = v
		}
	}
	seedInboxItemJSON(t, st, row)
}

func collectGroupStateReport(t *testing.T, svc *assistant.Service, seq uint64, id, kind string, read bool, done string) {
	t.Helper()
	err := svc.InboxCollected(t.Context(), w.InboxRound{
		Epoch: "ep-group-state",
		Seq:   seq,
		Round: w.RoundPoll,
		Names: map[string]string{groupStateTestSource: "Example Chat"},
		Sources: []w.InboxSource{{
			ID:    groupStateTestSource,
			Name:  "Example Chat",
			Group: true,
			Things: []connector.InboxThing{{
				Thread: groupStateTestThread,
				Kind:   kind,
				ID:     id,
				Group:  &connector.ThingGroup{Batch: "", New: []string{}},
				Read:   read,
				Done:   done,
				At:     time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC),
				Last:   groupStateTestLast,
			}},
		}},
	})
	if err != nil {
		t.Fatalf("InboxCollected(seq=%d): %v", seq, err)
	}
}

func safeTestLogf(t *testing.T) func(string, ...any) {
	t.Helper()
	var mu sync.Mutex
	closed := false
	t.Cleanup(func() {
		mu.Lock()
		closed = true
		mu.Unlock()
	})
	return func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if !closed {
			t.Logf(format, args...)
		}
	}
}

func newGroupStateTestService(t *testing.T, st *failingReconcileStore, twinEnabled bool) (*assistant.Service, *deliveryTestHub) {
	t.Helper()
	hub := newDeliveryTestHub(proto.Session{
		MachineID:    "server",
		SessionID:    "s-existing",
		Assistant:    true,
		Status:       proto.StatusIdle,
		Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
	})
	hub.agentDisabled = !twinEnabled
	svc := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    safeTestLogf(t),
	})
	return svc, hub
}

func TestGroupStateReadOnlyWithPendingSuggestionDoesNotWakeOrRetract(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 10, 0, 0, time.UTC)
	cases := []struct {
		name           string
		kind           string
		tier           string
		overrides      map[string]any
		wantHandling   string
		wantLegacyOnly bool
	}{
		{
			name: "suggest_todo_dm",
			kind: assistant.KindDM,
			tier: assistant.TierAction,
			overrides: map[string]any{
				"suggest_seq": 1,
				"suggestion": map[string]any{
					"version": 1,
					"kind":    assistant.SuggestTodo,
					"text":    "Prepare synthetic checklist",
					"at":      now,
				},
			},
			wantHandling: assistant.HandlingDone,
		},
		{
			name: "suggest_reply_group",
			kind: assistant.KindGroup,
			tier: assistant.TierAction,
			overrides: map[string]any{
				"suggest_seq": 1,
				"suggestion": map[string]any{
					"version": 1,
					"kind":    assistant.SuggestReply,
					"text":    "Synthetic suggested reply",
					"at":      now,
				},
			},
			wantHandling: assistant.HandlingDone,
		},
		{
			name: "suggest_agent_mention",
			kind: assistant.KindMention,
			tier: assistant.TierAction,
			overrides: map[string]any{
				"suggest_seq": 1,
				"suggestion": map[string]any{
					"version": 1,
					"kind":    assistant.SuggestAgent,
					"text":    "Investigate synthetic regression",
					"at":      now,
				},
			},
			wantHandling: assistant.HandlingDone,
		},
		{
			name: "suggest_handoff_bot",
			kind: assistant.KindBot,
			tier: assistant.TierAction,
			overrides: map[string]any{
				"suggest_seq": 1,
				"suggestion": map[string]any{
					"version":    1,
					"kind":       assistant.SuggestHandoff,
					"text":       "Hand off to synthetic conversation",
					"machine_id": "server",
					"session_id": "s-target",
					"at":         now,
				},
			},
			wantHandling: assistant.HandlingDone,
		},
		{
			name: "suggest_conclusion_fyi_stays_open",
			kind: assistant.KindDM,
			tier: assistant.TierFYI,
			overrides: map[string]any{
				"suggest_seq": 1,
				"suggestion": map[string]any{
					"version": 1,
					"kind":    assistant.SuggestConclusion,
					"text":    "Synthetic FYI summary for owner review",
					"at":      now,
				},
			},
			wantHandling: assistant.HandlingDone,
		},
		{
			name: "legacy_agent_drafted_no_handling",
			kind: assistant.KindGroup,
			tier: assistant.TierAction,
			overrides: map[string]any{
				"handling": nil,
				"agent": map[string]any{
					"state":      assistant.AgentDrafted,
					"machine_id": "server",
					"session_id": "s-existing",
					"of":         groupStateTestLast,
					"draft":      "Synthetic legacy draft",
					"drafted_at": now,
				},
			},
			wantLegacyOnly: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &failingReconcileStore{}
			itemID := "event-" + tc.name
			seedOpenGroupedStateItem(t, st, itemID, tc.kind, tc.tier, tc.overrides)
			svc, hub := newGroupStateTestService(t, st, true)

			collectGroupStateReport(t, svc, 1, itemID, tc.kind, true, "")
			// Repeating the identical report must stay idempotent and trigger no wake.
			collectGroupStateReport(t, svc, 2, itemID, tc.kind, true, "")

			it := readStoredInboxItem(t, st, itemID)
			if !it.Read {
				t.Fatal("read-only report did not set Read=true")
			}
			if it.DoneAt != nil || it.DoneBy != "" {
				t.Fatalf("read-only report archived item with pending suggestion: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
			}
			if tc.wantLegacyOnly {
				if it.Handling != nil {
					t.Fatalf("legacy draft unexpectedly gained handling: %+v", it.Handling)
				}
				if it.Agent == nil || it.Agent.State != assistant.AgentDrafted || it.Agent.Draft != "Synthetic legacy draft" {
					t.Fatalf("legacy draft was modified: %+v", it.Agent)
				}
			} else {
				if it.Handling == nil || it.Handling.State != tc.wantHandling {
					t.Fatalf("handling = %+v, want %q", it.Handling, tc.wantHandling)
				}
				if it.Suggestion == nil {
					t.Fatal("read-only report retracted pending Suggestion")
				}
			}
			if it.Agent == nil || it.Agent.Wake || len(it.Agent.Pending) != 0 || it.Agent.DeferredAt != nil {
				t.Fatalf("read-only report queued a wake despite pending suggestion: %+v", it.Agent)
			}
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			if sends != 0 {
				t.Fatalf("hub.sendCalls = %d, want 0", sends)
			}
		})
	}
}

func TestGroupStateRepliedStillWakesAndSupersedesSuggestion(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 10, 0, 0, time.UTC)

	t.Run("replaceable_reply_superseded_and_on_demand_remembered", func(t *testing.T) {
		st := &failingReconcileStore{}
		itemID := "event-replied-reply"
		seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierAction, map[string]any{
			"suggest_seq": 1,
			"suggestion": map[string]any{
				"version":   1,
				"kind":      assistant.SuggestReply,
				"text":      "Superseded synthetic reply draft",
				"on_demand": true,
				"at":        now,
			},
		})
		svc, hub := newGroupStateTestService(t, st, true)

		collectGroupStateReport(t, svc, 1, itemID, assistant.KindDM, true, connector.DoneReplied)

		waitUntil(t, 5*time.Second, "self_replied wake delivered", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			if sends != 1 {
				return false
			}
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && !it.Agent.Wake && len(it.Agent.Pending) == 0
		})

		it := readStoredInboxItem(t, st, itemID)
		if it.DoneAt != nil || it.DoneBy != "" {
			t.Fatalf("handled reply archived item: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
		}
		if it.Suggestion != nil {
			t.Fatalf("replied did not clear replaceable reply suggestion: %+v", it.Suggestion)
		}
		if it.Follow == nil || it.Follow.CheckAt == nil {
			t.Fatalf("replied did not synthesize default follow: %+v", it.Follow)
		}
		if !slices.Contains(it.RejectedReplyDrafts, "Superseded synthetic reply draft") {
			t.Fatalf("on-demand superseded draft not remembered: %+v", it.RejectedReplyDrafts)
		}
		if it.RepliedOf != groupStateTestLast {
			t.Fatalf("replied_of = %q, want %q", it.RepliedOf, groupStateTestLast)
		}
		if !slices.ContainsFunc(it.Chain, func(e assistant.InboxChainEntry) bool {
			return e.Kind == assistant.ChainSelfReplied && e.Via == groupStateTestSource &&
				e.Link != nil && e.Link.Position == groupStateTestLast
		}) {
			t.Fatalf("missing self_replied chain entry: %+v", it.Chain)
		}
		if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || it.Agent.Back != assistant.HandlingWaiting {
			t.Fatalf("handling=%+v agent.back=%q, want looking backed by waiting", it.Handling, it.Agent.Back)
		}
	})

	t.Run("fyi_conclusion_superseded_with_conversation", func(t *testing.T) {
		st := &failingReconcileStore{}
		itemID := "event-replied-fyi-with-conv"
		seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierFYI, map[string]any{
			"suggest_seq": 1,
			"suggestion": map[string]any{
				"version": 1,
				"kind":    assistant.SuggestConclusion,
				"text":    "Synthetic FYI summary",
				"at":      now,
			},
		})
		svc, hub := newGroupStateTestService(t, st, true)

		collectGroupStateReport(t, svc, 1, itemID, assistant.KindDM, true, connector.DoneReplied)

		waitUntil(t, 5*time.Second, "self_replied wake delivered after clearing FYI conclusion", func() bool {
			hub.mu.Lock()
			sends := hub.sendCalls
			hub.mu.Unlock()
			if sends != 1 {
				return false
			}
			it := readStoredInboxItem(t, st, itemID)
			return it.Agent != nil && !it.Agent.Wake && len(it.Agent.Pending) == 0
		})

		it := readStoredInboxItem(t, st, itemID)
		if it.DoneAt != nil || it.DoneBy != "" {
			t.Fatalf("handled FYI reply archived item: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
		}
		if it.Suggestion != nil {
			t.Fatalf("replied did not clear non-handback FYI conclusion: %+v", it.Suggestion)
		}
		if it.Follow == nil || it.Follow.CheckAt == nil {
			t.Fatalf("replied did not synthesize default follow after clearing FYI conclusion: %+v", it.Follow)
		}
		if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || it.Agent.Back != assistant.HandlingWaiting {
			t.Fatalf("handling=%+v agent.back=%q, want looking backed by waiting", it.Handling, it.Agent.Back)
		}
	})

	autoStart := now.Add(5 * time.Minute)
	preservedCases := []struct {
		name               string
		tier               string
		suggestion         map[string]any
		wantKind           string
		wantStatus         string
		wantNow            string
		wantDisarmAuto     bool
		withExistingFollow bool
	}{
		{
			name: "suggest_todo_preserved",
			tier: assistant.TierAction,
			suggestion: map[string]any{
				"version": 1,
				"kind":    assistant.SuggestTodo,
				"text":    "Complete external follow-up",
				"at":      now,
			},
			wantKind:   assistant.SuggestTodo,
			wantStatus: assistant.StatusAction,
			wantNow:    assistant.NowConfirmTodo,
		},
		{
			name: "suggest_handoff_preserved",
			tier: assistant.TierAction,
			suggestion: map[string]any{
				"version":    1,
				"kind":       assistant.SuggestHandoff,
				"text":       "Hand off to synthetic tracker",
				"machine_id": "server",
				"session_id": "s-target",
				"at":         now,
			},
			wantKind:   assistant.SuggestHandoff,
			wantStatus: assistant.StatusAction,
			wantNow:    assistant.NowConfirmHandoff,
		},
		{
			name: "suggest_agent_preserved_and_autostart_disarmed",
			tier: assistant.TierAction,
			suggestion: map[string]any{
				"version":       1,
				"kind":          assistant.SuggestAgent,
				"text":          "Verify synthetic artifact",
				"auto_start_at": autoStart,
				"at":            now,
			},
			wantKind:       assistant.SuggestAgent,
			wantStatus:     assistant.StatusAction,
			wantNow:        assistant.NowConfirmAgent,
			wantDisarmAuto: true,
		},
		{
			name: "suggest_reply_handback_preserved_with_existing_follow_reset",
			tier: assistant.TierAction,
			suggestion: map[string]any{
				"version":  1,
				"kind":     assistant.SuggestReply,
				"text":     "Confirm next step with owner",
				"handback": true,
				"at":       now,
			},
			wantKind:           assistant.SuggestReply,
			wantStatus:         assistant.StatusAction,
			wantNow:            assistant.NowDecide,
			withExistingFollow: true,
		},
	}

	for _, tc := range preservedCases {
		t.Run(tc.name, func(t *testing.T) {
			st := &failingReconcileStore{}
			itemID := "event-replied-" + tc.name
			overrides := map[string]any{
				"suggest_seq": 1,
				"suggestion":  tc.suggestion,
			}
			existingCheck := now.Add(3 * time.Hour)
			if tc.withExistingFollow {
				overrides["follow"] = map[string]any{
					"who":      "Teammate",
					"next":     "Wait for confirmation",
					"check_at": existingCheck,
					"checks":   2,
					"due":      true,
				}
			}
			seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, tc.tier, overrides)
			svc, hub := newGroupStateTestService(t, st, true)

			collectGroupStateReport(t, svc, 1, itemID, assistant.KindDM, true, connector.DoneReplied)

			waitUntil(t, 5*time.Second, "self_replied wake delivered for preserved suggestion", func() bool {
				hub.mu.Lock()
				sends := hub.sendCalls
				hub.mu.Unlock()
				if sends != 1 {
					return false
				}
				it := readStoredInboxItem(t, st, itemID)
				return it.Agent != nil && !it.Agent.Wake && len(it.Agent.Pending) == 0
			})

			it := readStoredInboxItem(t, st, itemID)
			if it.DoneAt != nil || it.DoneBy != "" {
				t.Fatalf("handled reply archived item: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
			}
			if it.Suggestion == nil || it.Suggestion.Kind != tc.wantKind {
				t.Fatalf("non-replaceable suggestion lost or altered: %+v, want kind %q", it.Suggestion, tc.wantKind)
			}
			if tc.wantDisarmAuto {
				if it.Suggestion.AutoStartAt != nil || it.Suggestion.AutoStartPaused != "" {
					t.Fatalf("SuggestAgent auto-start not disarmed cleanly: auto_start_at=%v paused=%q",
						it.Suggestion.AutoStartAt, it.Suggestion.AutoStartPaused)
				}
			}
			if tc.withExistingFollow {
				if it.Follow == nil || it.Follow.Checks != 0 || it.Follow.Due || !it.Follow.CheckAt.Equal(existingCheck) {
					t.Fatalf("existing follow not reset cleanly: %+v", it.Follow)
				}
			} else if it.Follow != nil {
				t.Fatalf("non-replaceable suggestion synthesized unexpected follow: %+v", it.Follow)
			}
			if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || it.Agent.Back != assistant.HandlingDone {
				t.Fatalf("handling=%+v agent.back=%q, want looking backed by done", it.Handling, it.Agent.Back)
			}
			listed := it.Listed()
			if listed.Status != tc.wantStatus || listed.Now != tc.wantNow {
				t.Fatalf("listed status/now = (%q, %q), want (%q, %q)", listed.Status, listed.Now, tc.wantStatus, tc.wantNow)
			}

			// A recap-only response from the woken twin restores HandlingDone while keeping the suggestion and nil follow.
			hub.mu.Lock()
			promptText := hub.sentTexts[0]
			hub.mu.Unlock()
			turn := extractProcessingTurn(t, promptText)
			args, _ := json.Marshal(map[string]any{
				"recap":           "Owner replied; existing non-reply suggestion still stands",
				"processing_turn": turn,
			})
			if res := svc.Tool(t.Context(), assistant.ToolCall{
				MachineID: "server", SessionID: "s-existing", Name: "inbox_suggest", Arguments: args,
			}); res.IsError {
				t.Fatalf("recap-only inbox_suggest failed: %+v", res)
			}
			after := readStoredInboxItem(t, st, itemID)
			if after.Handling == nil || after.Handling.State != assistant.HandlingDone {
				t.Fatalf("recap-only did not restore HandlingDone: %+v", after.Handling)
			}
			if after.Suggestion == nil || after.Suggestion.Kind != tc.wantKind {
				t.Fatalf("recap-only lost preserved suggestion: %+v", after.Suggestion)
			}
			if !tc.withExistingFollow && after.Follow != nil {
				t.Fatalf("recap-only synthesized unexpected follow: %+v", after.Follow)
			}
		})
	}

	t.Run("no_conversation_preserves_non_replaceable_suggestion", func(t *testing.T) {
		st := &failingReconcileStore{}
		itemID := "event-replied-no-conv-agent"
		seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierAction, map[string]any{
			"handling":    nil,
			"agent":       nil,
			"suggest_seq": 1,
			"suggestion": map[string]any{
				"version":       1,
				"kind":          assistant.SuggestAgent,
				"text":          "Run synthetic verification",
				"auto_start_at": autoStart,
				"at":            now,
			},
		})
		svc, hub := newGroupStateTestService(t, st, true)

		collectGroupStateReport(t, svc, 1, itemID, assistant.KindDM, true, connector.DoneReplied)
		// Repeating the same position remains idempotent.
		collectGroupStateReport(t, svc, 2, itemID, assistant.KindDM, true, connector.DoneReplied)

		it := readStoredInboxItem(t, st, itemID)
		if it.DoneAt != nil || it.DoneBy != "" {
			t.Fatalf("non-replaceable suggestion without conversation was archived: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
		}
		if it.Suggestion == nil || it.Suggestion.Kind != assistant.SuggestAgent ||
			it.Suggestion.AutoStartAt != nil || it.Suggestion.AutoStartPaused != "" {
			t.Fatalf("suggestion not preserved or auto-start not disarmed cleanly: %+v", it.Suggestion)
		}
		if it.RepliedOf != groupStateTestLast {
			t.Fatalf("replied_of = %q, want %q", it.RepliedOf, groupStateTestLast)
		}
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 {
			t.Fatalf("hub.sendCalls = %d, want 0", sends)
		}
	})

	t.Run("no_conversation_fyi_conclusion_archives_as_replied", func(t *testing.T) {
		st := &failingReconcileStore{}
		itemID := "event-replied-no-conv-fyi"
		seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierFYI, map[string]any{
			"handling":    nil,
			"agent":       nil,
			"suggest_seq": 1,
			"suggestion": map[string]any{
				"version": 1,
				"kind":    assistant.SuggestConclusion,
				"text":    "Synthetic FYI summary",
				"at":      now,
			},
		})
		svc, hub := newGroupStateTestService(t, st, true)

		collectGroupStateReport(t, svc, 1, itemID, assistant.KindDM, true, connector.DoneReplied)

		it := readStoredInboxItem(t, st, itemID)
		if it.DoneAt == nil || it.DoneBy != connector.DoneReplied {
			t.Fatalf("no-conversation FYI conclusion was not archived on self_replied: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
		}
		if it.Suggestion != nil {
			t.Fatalf("archived FYI item retained suggestion: %+v", it.Suggestion)
		}
		hub.mu.Lock()
		sends := hub.sendCalls
		hub.mu.Unlock()
		if sends != 0 {
			t.Fatalf("hub.sendCalls = %d, want 0", sends)
		}
	})

	t.Run("preserved_non_reply_suggestion_cleared_by_recap_and_follow", func(t *testing.T) {
		followCases := []struct {
			name       string
			suggestion map[string]any
		}{
			{
				name: "todo",
				suggestion: map[string]any{
					"version": 1, "kind": assistant.SuggestTodo, "text": "Complete follow-up", "at": now,
				},
			},
			{
				name: "handoff",
				suggestion: map[string]any{
					"version": 1, "kind": assistant.SuggestHandoff, "text": "Hand off to tracker",
					"machine_id": "server", "session_id": "s-target", "at": now,
				},
			},
			{
				name: "agent",
				suggestion: map[string]any{
					"version": 1, "kind": assistant.SuggestAgent, "text": "Verify build output",
					"auto_start_at": autoStart, "at": now,
				},
			},
		}
		for _, fc := range followCases {
			t.Run(fc.name, func(t *testing.T) {
				st := &failingReconcileStore{}
				itemID := "event-replied-follow-clears-" + fc.name
				seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierAction, map[string]any{
					"suggest_seq": 1,
					"suggestion":  fc.suggestion,
				})
				svc, hub := newGroupStateTestService(t, st, true)

				collectGroupStateReport(t, svc, 1, itemID, assistant.KindDM, true, connector.DoneReplied)
				waitUntil(t, 5*time.Second, "self_replied wake delivered", func() bool {
					hub.mu.Lock()
					sends := hub.sendCalls
					hub.mu.Unlock()
					if sends != 1 {
						return false
					}
					it := readStoredInboxItem(t, st, itemID)
					return it.Agent != nil && !it.Agent.Wake && len(it.Agent.Pending) == 0
				})

				hub.mu.Lock()
				turn := extractProcessingTurn(t, hub.sentTexts[0])
				hub.mu.Unlock()
				args, _ := json.Marshal(map[string]any{
					"recap": "Owner reply superseded the pending action; now waiting on counterparty",
					"follow": map[string]any{
						"who":         "Teammate",
						"next":        "Confirm next milestone",
						"check_after": "12h",
					},
					"processing_turn": turn,
				})
				if res := svc.Tool(t.Context(), assistant.ToolCall{
					MachineID: "server", SessionID: "s-existing", Name: "inbox_suggest", Arguments: args,
				}); res.IsError {
					t.Fatalf("recap+follow inbox_suggest failed: %+v", res)
				}
				after := readStoredInboxItem(t, st, itemID)
				if after.Suggestion != nil {
					t.Fatalf("recap+follow did not clear superseded %s suggestion: %+v", fc.name, after.Suggestion)
				}
				if after.Handling == nil || after.Handling.State != assistant.HandlingWaiting {
					t.Fatalf("handling = %+v, want waiting", after.Handling)
				}
				if after.Follow == nil || after.Follow.CheckAt == nil || after.Follow.Who != "Teammate" {
					t.Fatalf("follow = %+v, want active follow for Teammate", after.Follow)
				}
				listed := after.Listed()
				if listed.Status != assistant.StatusWorking || listed.Now != assistant.NowWaiting {
					t.Fatalf("listed status/now = (%q, %q), want (%q, %q)", listed.Status, listed.Now, assistant.StatusWorking, assistant.NowWaiting)
				}
			})
		}
	})

	t.Run("reply_suggestion_preserved_beside_recap_and_follow", func(t *testing.T) {
		st := &failingReconcileStore{}
		itemID := "event-reply-beside-follow"
		seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierAction, map[string]any{
			"suggest_seq": 1,
			"suggestion": map[string]any{
				"version": 1,
				"kind":    assistant.SuggestReply,
				"text":    "Synthetic reply draft kept beside follow",
				"at":      now,
			},
			"agent": map[string]any{
				"state":           assistant.AgentRunning,
				"machine_id":      "server",
				"session_id":      "s-existing",
				"of":              groupStateTestLast,
				"processing_turn": "turn-reply-follow",
			},
		})
		svc, _ := newGroupStateTestService(t, st, true)
		args, _ := json.Marshal(map[string]any{
			"recap": "Keeping reply draft while tracking counterparty follow-up",
			"follow": map[string]any{
				"who":         "Teammate",
				"next":        "Check response",
				"check_after": "24h",
			},
			"processing_turn": "turn-reply-follow",
		})
		if res := svc.Tool(t.Context(), assistant.ToolCall{
			MachineID: "server", SessionID: "s-existing", Name: "inbox_suggest", Arguments: args,
		}); res.IsError {
			t.Fatalf("follow beside reply failed: %+v", res)
		}
		after := readStoredInboxItem(t, st, itemID)
		if after.Suggestion == nil || after.Suggestion.Kind != assistant.SuggestReply {
			t.Fatalf("follow unexpectedly cleared reply suggestion: %+v", after.Suggestion)
		}
		if after.Follow == nil || after.Follow.Who != "Teammate" {
			t.Fatalf("follow not saved beside reply: %+v", after.Follow)
		}
	})
}

func readStoredAgentRaw(t *testing.T, st *failingReconcileStore, id string) struct {
	State     string     `json:"state"`
	SessionID string     `json:"session_id"`
	StartedAt *time.Time `json:"started_at"`
	Back      string     `json:"back"`
	Wake      bool       `json:"wake"`
	Pending   []struct {
		Name     string `json:"name"`
		Text     string `json:"text"`
		Deferred bool   `json:"deferred"`
	} `json:"pending"`
} {
	t.Helper()
	st.mu.RLock()
	raw := append([]byte(nil), st.items[id]...)
	st.mu.RUnlock()
	if len(raw) == 0 {
		t.Fatalf("missing stored item %q", id)
	}
	var env struct {
		Agent struct {
			State     string     `json:"state"`
			SessionID string     `json:"session_id"`
			StartedAt *time.Time `json:"started_at"`
			Back      string     `json:"back"`
			Wake      bool       `json:"wake"`
			Pending   []struct {
				Name     string `json:"name"`
				Text     string `json:"text"`
				Deferred bool   `json:"deferred"`
			} `json:"pending"`
		} `json:"agent"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("decode stored agent %q: %v", id, err)
	}
	return env.Agent
}

func TestGroupStateReadOnlyDuringActiveHandlingRecordsOnly(t *testing.T) {
	startedAt := time.Now().UTC().Truncate(time.Second)
	cases := []struct {
		name               string
		tier               string
		overrides          map[string]any
		wantHandling       string
		wantAgentState     string
		wantSessionID      string
		wantBack           string
		wantWake           bool
		wantPendingName    string
		wantPendingText    string
		checkStartedAtKeep bool
	}{
		{
			name: "looking_action",
			tier: assistant.TierAction,
			overrides: map[string]any{
				"handling": map[string]any{
					"owner":      assistant.HandlingOwner,
					"state":      assistant.HandlingLooking,
					"machine_id": "server",
					"session_id": "s-existing",
					"since":      startedAt,
				},
				"agent": map[string]any{
					"state":      assistant.AgentRunning,
					"machine_id": "server",
					"session_id": "s-existing",
					"of":         groupStateTestLast,
					"started_at": startedAt,
				},
			},
			wantHandling:       assistant.HandlingLooking,
			wantAgentState:     assistant.AgentRunning,
			wantSessionID:      "s-existing",
			checkStartedAtKeep: true,
		},
		{
			name: "looking_preserves_pending_started_and_back",
			tier: assistant.TierAction,
			overrides: map[string]any{
				"handling": map[string]any{
					"owner":      assistant.HandlingOwner,
					"state":      assistant.HandlingLooking,
					"machine_id": "server",
					"session_id": "s-existing",
					"since":      startedAt,
				},
				"agent": map[string]any{
					"state":      assistant.AgentRunning,
					"machine_id": "server",
					"session_id": "s-existing",
					"of":         groupStateTestLast,
					"started_at": startedAt,
					"back":       assistant.HandlingWaiting,
					"wake":       true,
					"pending": []map[string]any{{
						"name":     prompts.NoteSelfReplied,
						"text":     "2026-12-10 09:00",
						"deferred": true,
					}},
				},
			},
			wantHandling:       assistant.HandlingLooking,
			wantAgentState:     assistant.AgentRunning,
			wantSessionID:      "s-existing",
			wantBack:           assistant.HandlingWaiting,
			wantWake:           true,
			wantPendingName:    prompts.NoteSelfReplied,
			wantPendingText:    "2026-12-10 09:00",
			checkStartedAtKeep: true,
		},
		{
			name: "looking_fyi_not_filed_mid_turn",
			tier: assistant.TierFYI,
			overrides: map[string]any{
				"handling": map[string]any{
					"owner":      assistant.HandlingOwner,
					"state":      assistant.HandlingLooking,
					"machine_id": "server",
					"session_id": "s-existing",
					"since":      startedAt,
				},
				"agent": map[string]any{
					"state":      assistant.AgentRunning,
					"machine_id": "server",
					"session_id": "s-existing",
					"of":         groupStateTestLast,
					"started_at": startedAt,
				},
			},
			wantHandling:       assistant.HandlingLooking,
			wantAgentState:     assistant.AgentRunning,
			wantSessionID:      "s-existing",
			checkStartedAtKeep: true,
		},
		{
			name: "legacy_running_fyi_not_filed_mid_turn",
			tier: assistant.TierFYI,
			overrides: map[string]any{
				"handling": nil,
				"agent": map[string]any{
					"state":      assistant.AgentRunning,
					"machine_id": "server",
					"session_id": "s-existing",
					"of":         groupStateTestLast,
					"started_at": startedAt,
				},
			},
			wantHandling:       "",
			wantAgentState:     assistant.AgentRunning,
			wantSessionID:      "s-existing",
			checkStartedAtKeep: true,
		},
		{
			name: "legacy_running_fyi_without_session_not_filed_mid_start",
			tier: assistant.TierFYI,
			overrides: map[string]any{
				"handling": nil,
				"agent": map[string]any{
					"state":      assistant.AgentRunning,
					"machine_id": "server",
					"session_id": "",
					"of":         groupStateTestLast,
					"started_at": startedAt,
				},
			},
			wantHandling:       "",
			wantAgentState:     assistant.AgentRunning,
			wantSessionID:      "",
			checkStartedAtKeep: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &failingReconcileStore{}
			itemID := "event-active-" + tc.name
			seedOpenGroupedStateItem(t, st, itemID, assistant.KindGroup, tc.tier, tc.overrides)
			svc, hub := newGroupStateTestService(t, st, true)
			hub.mu.Lock()
			hub.sessions["server"][0].Status = proto.StatusWorking
			hub.mu.Unlock()

			collectGroupStateReport(t, svc, 1, itemID, assistant.KindGroup, true, "")

			it := readStoredInboxItem(t, st, itemID)
			if !it.Read {
				t.Fatal("read-only report did not set Read=true")
			}
			if it.DoneAt != nil || it.DoneBy != "" {
				t.Fatalf("read-only report archived active item: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
			}
			if tc.wantHandling == "" {
				if it.Handling != nil {
					t.Fatalf("handling = %+v, want nil", it.Handling)
				}
			} else if it.Handling == nil || it.Handling.State != tc.wantHandling {
				t.Fatalf("handling = %+v, want %q", it.Handling, tc.wantHandling)
			}
			agent := readStoredAgentRaw(t, st, itemID)
			if agent.State != tc.wantAgentState || agent.SessionID != tc.wantSessionID {
				t.Fatalf("agent state/session = (%q, %q), want (%q, %q)", agent.State, agent.SessionID, tc.wantAgentState, tc.wantSessionID)
			}
			if tc.checkStartedAtKeep && (agent.StartedAt == nil || !agent.StartedAt.Equal(startedAt)) {
				t.Fatalf("agent.StartedAt = %v, want preserved %v", agent.StartedAt, startedAt)
			}
			if agent.Back != tc.wantBack || agent.Wake != tc.wantWake {
				t.Fatalf("agent back/wake = (%q, %v), want (%q, %v)", agent.Back, agent.Wake, tc.wantBack, tc.wantWake)
			}
			if tc.wantPendingName == "" {
				if len(agent.Pending) != 0 {
					t.Fatalf("active handling queued unexpected pending notes: %+v", agent.Pending)
				}
			} else if len(agent.Pending) != 1 || agent.Pending[0].Name != tc.wantPendingName || agent.Pending[0].Text != tc.wantPendingText {
				t.Fatalf("pre-existing pending notes mutated: got %+v, want single (%q, %q)", agent.Pending, tc.wantPendingName, tc.wantPendingText)
			}
			hub.mu.Lock()
			sends, starts := hub.sendCalls, hub.startCalls
			hub.mu.Unlock()
			if sends != 0 || starts != 0 {
				t.Fatalf("hub sends=%d starts=%d, want 0/0", sends, starts)
			}
		})
	}
}

func TestGroupStateReadOnlyNonActiveFYIAndNoiseFilingBoundary(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	checkAt := now.Add(2 * time.Hour)
	retryAfter := now.Add(time.Hour)
	cases := []struct {
		name           string
		tier           string
		twinEnabled    bool
		overrides      map[string]any
		wantFiled      bool
		wantAgentState string
	}{
		{
			name:        "fyi_with_conv_done_twin_on_files",
			tier:        assistant.TierFYI,
			twinEnabled: true,
			wantFiled:   true,
		},
		{
			name:        "noise_with_conv_done_twin_on_files",
			tier:        assistant.TierNoise,
			twinEnabled: true,
			wantFiled:   true,
		},
		{
			name:        "fyi_with_conv_done_twin_off_files",
			tier:        assistant.TierFYI,
			twinEnabled: false,
			wantFiled:   true,
		},
		{
			name:        "fyi_with_conv_failed_twin_on_files",
			tier:        assistant.TierFYI,
			twinEnabled: true,
			overrides: map[string]any{
				"handling": map[string]any{
					"owner":      assistant.HandlingOwner,
					"state":      assistant.HandlingFailed,
					"machine_id": "server",
					"session_id": "s-existing",
					"since":      now,
				},
			},
			wantFiled: true,
		},
		{
			name:        "fyi_with_follow_stays_open",
			tier:        assistant.TierFYI,
			twinEnabled: true,
			overrides: map[string]any{
				"follow": map[string]any{
					"who":      "Teammate",
					"next":     "Wait for confirmation",
					"check_at": checkAt,
				},
			},
			wantFiled: false,
		},
		{
			name:        "noise_with_deferred_wake_stays_open",
			tier:        assistant.TierNoise,
			twinEnabled: true,
			overrides: map[string]any{
				"agent": map[string]any{
					"state":       assistant.AgentSkipped,
					"machine_id":  "server",
					"session_id":  "s-existing",
					"of":          groupStateTestLast,
					"deferred_at": now,
				},
			},
			wantFiled: false,
		},
		{
			name:        "fyi_with_pending_wake_stays_open",
			tier:        assistant.TierFYI,
			twinEnabled: true,
			overrides: map[string]any{
				"agent": map[string]any{
					"state":      assistant.AgentSkipped,
					"machine_id": "server",
					"session_id": "s-existing",
					"of":         groupStateTestLast,
					"wake":       true,
				},
			},
			wantFiled: false,
		},
		{
			name:        "fyi_with_queued_agent_no_conv_stays_open",
			tier:        assistant.TierFYI,
			twinEnabled: true,
			overrides: map[string]any{
				"handling": nil,
				"agent": map[string]any{
					"state":       assistant.AgentQueued,
					"retry_after": retryAfter,
				},
			},
			wantFiled:      false,
			wantAgentState: assistant.AgentQueued,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &failingReconcileStore{}
			itemID := "event-fyi-" + tc.name
			seedOpenGroupedStateItem(t, st, itemID, assistant.KindGroup, tc.tier, tc.overrides)
			svc, hub := newGroupStateTestService(t, st, tc.twinEnabled)

			collectGroupStateReport(t, svc, 1, itemID, assistant.KindGroup, true, "")

			it := readStoredInboxItem(t, st, itemID)
			if !it.Read {
				t.Fatal("read-only report did not set Read=true")
			}
			if tc.wantFiled {
				if it.DoneAt == nil || it.DoneBy != connector.DoneRead {
					t.Fatalf("item not filed as read: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
				}
				if it.Agent != nil && (it.Agent.Wake || len(it.Agent.Pending) != 0) {
					t.Fatalf("filed FYI/noise item queued a wake or note: %+v", it.Agent)
				}
			} else {
				if it.DoneAt != nil || it.DoneBy != "" {
					t.Fatalf("guarded FYI/noise item was filed: done_at=%v done_by=%q", it.DoneAt, it.DoneBy)
				}
				if it.Agent != nil && len(it.Agent.Pending) != 0 {
					t.Fatalf("guarded FYI/noise item queued NoteSelfRead: %+v", it.Agent)
				}
				if tc.wantAgentState != "" && (it.Agent == nil || it.Agent.State != tc.wantAgentState) {
					t.Fatalf("agent = %+v, want state %q", it.Agent, tc.wantAgentState)
				}
			}
			hub.mu.Lock()
			sends, starts := hub.sendCalls, hub.startCalls
			hub.mu.Unlock()
			if sends != 0 || starts != 0 {
				t.Fatalf("hub sends=%d starts=%d, want 0/0", sends, starts)
			}
		})
	}
}

func TestGroupStateReadOnlyPreservesLegitimateActionSelfReadWake(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 10, 0, 0, time.UTC)
	wantReadNote := strings.TrimSpace(prompts.RenderInboxHandlingNote(prompts.NoteSelfRead, prompts.InboxHandlingNote{
		Language: "English",
		Owner:    "Owner",
	}))
	if wantReadNote == "" {
		t.Fatal("rendered NoteSelfRead must be non-empty")
	}

	cases := []struct {
		name     string
		tier     string
		handling string
	}{
		{"action_handling_done", assistant.TierAction, assistant.HandlingDone},
		{"action_handling_failed", assistant.TierAction, assistant.HandlingFailed},
		{"untriaged_handling_done", "", assistant.HandlingDone},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &failingReconcileStore{}
			itemID := "event-wake-" + tc.name
			seedOpenGroupedStateItem(t, st, itemID, assistant.KindGroup, tc.tier, map[string]any{
				"handling": map[string]any{
					"owner":      assistant.HandlingOwner,
					"state":      tc.handling,
					"machine_id": "server",
					"session_id": "s-existing",
					"since":      now,
				},
			})
			svc, hub := newGroupStateTestService(t, st, true)

			collectGroupStateReport(t, svc, 1, itemID, assistant.KindGroup, true, "")

			waitUntil(t, 5*time.Second, "self_read wake delivered", func() bool {
				hub.mu.Lock()
				sends := hub.sendCalls
				hub.mu.Unlock()
				if sends != 1 {
					return false
				}
				it := readStoredInboxItem(t, st, itemID)
				return it.Agent != nil && !it.Agent.Wake && len(it.Agent.Pending) == 0
			})

			it := readStoredInboxItem(t, st, itemID)
			if !it.Read || it.DoneAt != nil || it.DoneBy != "" {
				t.Fatalf("unexpected state after self_read wake: read=%v done_at=%v done_by=%q", it.Read, it.DoneAt, it.DoneBy)
			}
			if it.Handling == nil || it.Handling.State != assistant.HandlingLooking || it.Agent.Back != tc.handling {
				t.Fatalf("handling=%+v back=%q, want looking backed by %q", it.Handling, it.Agent.Back, tc.handling)
			}

			// Repeated identical read report must not queue another wake.
			collectGroupStateReport(t, svc, 2, itemID, assistant.KindGroup, true, "")

			hub.mu.Lock()
			sends := hub.sendCalls
			sentTexts := slices.Clone(hub.sentTexts)
			hub.mu.Unlock()
			if sends != 1 || len(sentTexts) != 1 || !strings.Contains(sentTexts[0], wantReadNote) {
				t.Fatalf("sends=%d texts=%v, want one NoteSelfRead (%q)", sends, sentTexts, wantReadNote)
			}
		})
	}
}

func TestDecideGroupRepliedAction(t *testing.T) {
	cases := []struct {
		name             string
		hasSuggestion    bool
		replaceableReply bool
		isFYIConclusion  bool
		isLegacyDraft    bool
		wasAgent         bool
		wantClear        bool
		wantFollow       bool
		wantWaiting      bool
		wantKeepAgent    bool
		wantDisarm       bool
	}{
		{"no_suggestion_done", false, false, false, false, false, true, true, true, false, false},
		{"no_suggestion_agent", false, false, false, false, true, true, true, false, true, false},
		{"replaceable_reply_done", true, true, false, false, false, true, true, true, false, false},
		{"replaceable_reply_agent", true, true, false, false, true, true, true, false, true, false},
		{"fyi_conclusion_done", true, false, true, false, false, true, true, true, false, false},
		{"fyi_conclusion_agent", true, false, true, false, true, true, true, false, true, false},
		{"legacy_draft_done", false, false, false, true, false, true, true, true, false, false},
		{"legacy_draft_with_has_suggestion_true", true, false, false, true, false, true, true, true, false, false},
		{"non_replaceable_done", true, false, false, false, false, false, false, false, false, true},
		{"non_replaceable_agent", true, false, false, false, true, false, false, false, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := inboxreconcile.DecideGroupRepliedAction(tc.hasSuggestion, tc.replaceableReply, tc.isFYIConclusion, tc.isLegacyDraft, tc.wasAgent)
			if got.ClearSuggestion() != tc.wantClear ||
				got.SynthesizeFollow() != tc.wantFollow ||
				got.SetWaiting() != tc.wantWaiting ||
				got.KeepAgent() != tc.wantKeepAgent ||
				got.DisarmAutoStart() != tc.wantDisarm {
				t.Fatalf("DecideGroupRepliedAction(%v,%v,%v,%v,%v) = {clear:%v follow:%v waiting:%v agent:%v disarm:%v}, want {%v %v %v %v %v}",
					tc.hasSuggestion, tc.replaceableReply, tc.isFYIConclusion, tc.isLegacyDraft, tc.wasAgent,
					got.ClearSuggestion(), got.SynthesizeFollow(), got.SetWaiting(), got.KeepAgent(), got.DisarmAutoStart(),
					tc.wantClear, tc.wantFollow, tc.wantWaiting, tc.wantKeepAgent, tc.wantDisarm)
			}
		})
	}
}

func TestShouldClearFollowOnSuggest(t *testing.T) {
	cases := []struct {
		name          string
		isManagerTurn bool
		kind          string
		outcome       string
		handback      bool
		targetKind    w.InboxFollowTargetKind
		want          bool
	}{
		{"empty_kind_keeps_follow", true, "", "", false, "", false},
		{"conclusion_fyi_clears_default", true, assistant.SuggestConclusion, "fyi", false, "", true},
		{"conclusion_done_clears_counterparty", true, assistant.SuggestConclusion, "done", false, w.FollowTargetCounterparty, true},
		{"conclusion_fyi_clears_task", true, assistant.SuggestConclusion, "fyi", false, w.FollowTargetTask, true},
		{"conclusion_done_clears_external_entity", true, assistant.SuggestConclusion, "done", false, w.FollowTargetExternalEntity, true},
		{"conclusion_handback_clears", true, assistant.SuggestConclusion, "fyi", true, w.FollowTargetTask, true},
		{"todo_clears_default", true, assistant.SuggestTodo, "", false, "", true},
		{"todo_clears_counterparty", true, assistant.SuggestTodo, "", false, w.FollowTargetCounterparty, true},
		{"todo_preserves_task", true, assistant.SuggestTodo, "", false, w.FollowTargetTask, false},
		{"todo_preserves_external_entity", true, assistant.SuggestTodo, "", false, w.FollowTargetExternalEntity, false},
		{"handoff_clears_default", true, assistant.SuggestHandoff, "", false, "", true},
		{"handoff_preserves_task", true, assistant.SuggestHandoff, "", false, w.FollowTargetTask, false},
		{"agent_clears_default", true, assistant.SuggestAgent, "", false, "", true},
		{"agent_preserves_external_entity", true, assistant.SuggestAgent, "", false, w.FollowTargetExternalEntity, false},
		{"reply_clears_default", true, assistant.SuggestReply, "", false, "", true},
		{"reply_handback_preserves_default", true, assistant.SuggestReply, "", true, "", false},
		{"reply_handback_preserves_counterparty", true, assistant.SuggestReply, "", true, w.FollowTargetCounterparty, false},
		{"reply_preserves_task", true, assistant.SuggestReply, "", false, w.FollowTargetTask, false},
		{"handoff_turn_reply_keeps_counterparty_follow", false, assistant.SuggestReply, "", false, w.FollowTargetCounterparty, false},
		{"handoff_turn_agent_keeps_default_follow", false, assistant.SuggestAgent, "", false, "", false},
		{"handoff_turn_conclusion_fyi_keeps_follow", false, assistant.SuggestConclusion, "fyi", false, w.FollowTargetCounterparty, false},
		{"handoff_turn_conclusion_done_clears_counterparty", false, assistant.SuggestConclusion, "done", false, w.FollowTargetCounterparty, true},
		{"handoff_turn_conclusion_done_clears_task", false, assistant.SuggestConclusion, "done", false, w.FollowTargetTask, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inboxreconcile.ShouldClearFollowOnSuggest(tc.isManagerTurn, tc.kind, tc.outcome, tc.handback, tc.targetKind); got != tc.want {
				t.Fatalf("ShouldClearFollowOnSuggest(%v, %q, %q, %v, %q) = %v, want %v",
					tc.isManagerTurn, tc.kind, tc.outcome, tc.handback, tc.targetKind, got, tc.want)
			}
		})
	}
}

func TestShouldClearSuggestionOnFollowAndRecapBackState(t *testing.T) {
	clearCases := []struct {
		name     string
		kind     string
		handback bool
		want     bool
	}{
		{"empty_kind", "", false, false},
		{"reply_non_handback_kept", assistant.SuggestReply, false, false},
		{"reply_handback_kept", assistant.SuggestReply, true, false},
		{"todo_cleared", assistant.SuggestTodo, false, true},
		{"todo_handback_kept", assistant.SuggestTodo, true, false},
		{"handoff_cleared", assistant.SuggestHandoff, false, true},
		{"agent_cleared", assistant.SuggestAgent, false, true},
		{"conclusion_fyi_cleared", assistant.SuggestConclusion, false, true},
		{"conclusion_handback_kept", assistant.SuggestConclusion, true, false},
	}
	for _, tc := range clearCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inboxreconcile.ShouldClearSuggestionOnFollow(tc.kind, tc.handback); got != tc.want {
				t.Fatalf("ShouldClearSuggestionOnFollow(%q, %v) = %v, want %v", tc.kind, tc.handback, got, tc.want)
			}
		})
	}

	if got := inboxreconcile.ResolveRecapOnlyBackState(assistant.HandlingWaiting, false, assistant.HandlingLooking, assistant.HandlingFailed, assistant.HandlingDone); got != assistant.HandlingWaiting {
		t.Fatalf("ResolveRecapOnlyBackState(waiting, no sug) = %q, want waiting", got)
	}
	if got := inboxreconcile.ResolveRecapOnlyBackState(assistant.HandlingWaiting, true, assistant.HandlingLooking, assistant.HandlingFailed, assistant.HandlingDone); got != assistant.HandlingDone {
		t.Fatalf("ResolveRecapOnlyBackState(waiting, with sug) = %q, want done", got)
	}
	if got := inboxreconcile.ResolveRecapOnlyBackState(assistant.HandlingLooking, false, assistant.HandlingLooking, assistant.HandlingFailed, assistant.HandlingDone); got != assistant.HandlingDone {
		t.Fatalf("ResolveRecapOnlyBackState(looking) = %q, want done", got)
	}
	if got := inboxreconcile.ResolveRecapOnlyBackState(assistant.HandlingFailed, false, assistant.HandlingLooking, assistant.HandlingFailed, assistant.HandlingDone); got != assistant.HandlingDone {
		t.Fatalf("ResolveRecapOnlyBackState(failed) = %q, want done", got)
	}
	if inboxreconcile.SuggestHasWrite("", false, false, "  ", "", "\t", 0) {
		t.Fatal("SuggestHasWrite expected false for empty fields")
	}
	if !inboxreconcile.SuggestHasWrite("", false, false, "summary", "", "", 0) {
		t.Fatal("SuggestHasWrite expected true for non-empty recap")
	}
}

func TestPartitionGroupStatesAndReplyStamp(t *testing.T) {
	items := []string{"batch", "state-1", "ordinary", "state-2"}
	rest, states := inboxreconcile.PartitionGroupStates(items, func(s string) bool {
		return strings.HasPrefix(s, "state-")
	})
	if !slices.Equal(rest, []string{"batch", "ordinary"}) || !slices.Equal(states, []string{"state-1", "state-2"}) {
		t.Fatalf("PartitionGroupStates = (%v, %v)", rest, states)
	}
	now := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)
	if got := inboxreconcile.GroupStateReplyStamp(time.Time{}, now, time.UTC); got != "2026-12-10 09:30" {
		t.Fatalf("zero at fallback = %q, want 2026-12-10 09:30", got)
	}
	explicit := time.Date(2026, 12, 10, 8, 15, 0, 0, time.UTC)
	if got := inboxreconcile.GroupStateReplyStamp(explicit, now, time.UTC); got != "2026-12-10 08:15" {
		t.Fatalf("explicit at = %q, want 2026-12-10 08:15", got)
	}
	if got := inboxreconcile.GroupStateReplyStamp(explicit, now, nil); got != "2026-12-10 08:15" {
		t.Fatalf("nil loc fallback = %q, want 2026-12-10 08:15", got)
	}
	posAfter := func(a, b string) bool { return a > b }
	if !inboxreconcile.GroupStateHasSelfReply("", "m10", "m10", []string{}, posAfter, func(string) bool { return false }) {
		t.Fatal("replied_of match should return true")
	}
	if !inboxreconcile.GroupStateHasSelfReply("m10", "", "m10", []string{}, posAfter, func(string) bool { return false }) {
		t.Fatal("settled_of match should return true")
	}
	if !inboxreconcile.GroupStateHasSelfReply("", "", "m10", []string{"m10"}, posAfter, func(s string) bool { return s == "m10" }) {
		t.Fatal("chain match should return true")
	}
	if inboxreconcile.GroupStateHasSelfReply("", "m09", "m10", []string{"m09"}, posAfter, func(s string) bool { return s == "m10" }) {
		t.Fatal("unmatched position should return false")
	}
}

func TestGroupStateSelfRepliedSuggestClearsSyntheticFollow(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 10, 0, 0, time.UTC)

	cases := []struct {
		name           string
		payload        map[string]any
		wantDone       bool
		wantKind       string
		wantStatus     string
		wantNow        string
		wantFollowKept bool
		seedHandoff    bool
	}{
		{
			name:       "suggest_todo_clears_synthetic_follow",
			payload:    map[string]any{"kind": assistant.SuggestTodo, "text": "Finish external checklist", "recap": "Owner replied; follow-up action remains"},
			wantKind:   assistant.SuggestTodo,
			wantStatus: assistant.StatusAction,
			wantNow:    assistant.NowConfirmTodo,
		},
		{
			name:        "suggest_handoff_clears_synthetic_follow",
			payload:     map[string]any{"kind": assistant.SuggestHandoff, "machine": "server", "session": "s-main", "text": "Continue in main session", "recap": "Handing off follow-up"},
			wantKind:    assistant.SuggestHandoff,
			wantStatus:  assistant.StatusAction,
			wantNow:     assistant.NowConfirmHandoff,
			seedHandoff: true,
		},
		{
			name:       "suggest_agent_clears_synthetic_follow",
			payload:    map[string]any{"kind": assistant.SuggestAgent, "text": "Inspect build status", "recap": "Proposing read-only verification agent"},
			wantKind:   assistant.SuggestAgent,
			wantStatus: assistant.StatusAction,
			wantNow:    assistant.NowConfirmAgent,
		},
		{
			name:       "suggest_reply_non_handback_clears_synthetic_follow",
			payload:    map[string]any{"kind": assistant.SuggestReply, "text": "Follow-up reply for new question", "recap": "Drafted follow-up"},
			wantKind:   assistant.SuggestReply,
			wantStatus: assistant.StatusAction,
			wantNow:    assistant.NowConfirmReply,
		},
		{
			name:       "suggest_conclusion_fyi_clears_synthetic_follow",
			payload:    map[string]any{"kind": assistant.SuggestConclusion, "outcome": "fyi", "text": "FYI summary", "recap": "FYI update"},
			wantKind:   assistant.SuggestConclusion,
			wantStatus: assistant.StatusFYI,
			wantNow:    assistant.NowFYI,
		},
		{
			name:     "suggest_conclusion_done_clears_synthetic_follow",
			payload:  map[string]any{"kind": assistant.SuggestConclusion, "outcome": "done", "text": "All settled", "recap": "Closed"},
			wantDone: true,
		},
		{
			name:           "suggest_reply_handback_preserves_follow",
			payload:        map[string]any{"kind": assistant.SuggestReply, "handback": true, "text": "Confirm next step before sending", "recap": "Waiting on confirmation"},
			wantKind:       assistant.SuggestReply,
			wantStatus:     assistant.StatusAction,
			wantNow:        assistant.NowDecide,
			wantFollowKept: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &failingReconcileStore{}
			itemID := "event-follow-clear-" + tc.name
			seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierAction, nil)
			svc, hub := newGroupStateTestService(t, st, true)
			if tc.seedHandoff {
				if err := st.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "server", "main": "s-main"}); err != nil {
					t.Fatal(err)
				}
				hub.mu.Lock()
				hub.sessions["server"] = append(hub.sessions["server"], proto.Session{
					MachineID:    "server",
					SessionID:    "s-main",
					Assistant:    true,
					Title:        "Main Session",
					Status:       proto.StatusIdle,
					Capabilities: &proto.SessionCapabilities{Read: true, Send: true},
				})
				hub.mu.Unlock()
			}

			collectGroupStateReport(t, svc, 1, itemID, assistant.KindDM, true, connector.DoneReplied)
			waitUntil(t, 5*time.Second, "self_replied wake delivered", func() bool {
				hub.mu.Lock()
				sends := hub.sendCalls
				hub.mu.Unlock()
				if sends != 1 {
					return false
				}
				it := readStoredInboxItem(t, st, itemID)
				return it.Agent != nil && !it.Agent.Wake && len(it.Agent.Pending) == 0
			})

			before := readStoredInboxItem(t, st, itemID)
			if before.Follow == nil {
				t.Fatal("setup: expected synthetic default follow after self_replied")
			}

			hub.mu.Lock()
			promptText := hub.sentTexts[0]
			hub.mu.Unlock()
			payload := make(map[string]any, len(tc.payload)+1)
			for k, v := range tc.payload {
				payload[k] = v
			}
			payload["processing_turn"] = extractProcessingTurn(t, promptText)
			args, _ := json.Marshal(payload)
			if res := svc.Tool(t.Context(), assistant.ToolCall{
				MachineID: "server", SessionID: "s-existing", Name: "inbox_suggest", Arguments: args,
			}); res.IsError {
				t.Fatalf("inbox_suggest failed: %+v", res)
			}

			after := readStoredInboxItem(t, st, itemID)
			if tc.wantFollowKept {
				if after.Follow == nil {
					t.Fatal("expected handback suggestion to preserve Follow")
				}
			} else if after.Follow != nil {
				t.Fatalf("expected synthetic Follow cleared, got %+v", after.Follow)
			}
			if tc.wantDone {
				if after.DoneAt == nil || after.DoneBy != "manager" || after.Suggestion != nil {
					t.Fatalf("expected archived done item, got done_at=%v done_by=%q sug=%+v", after.DoneAt, after.DoneBy, after.Suggestion)
				}
				return
			}
			if after.Suggestion == nil || after.Suggestion.Kind != tc.wantKind {
				t.Fatalf("suggestion = %+v, want kind %q", after.Suggestion, tc.wantKind)
			}
			listed := after.Listed()
			if listed.Status != tc.wantStatus || listed.Now != tc.wantNow {
				t.Fatalf("listed status/now = (%q, %q), want (%q, %q)", listed.Status, listed.Now, tc.wantStatus, tc.wantNow)
			}
		})
	}

	t.Run("task_follow_survives_non_conclusion_but_cleared_by_conclusion", func(t *testing.T) {
		st := &failingReconcileStore{}
		itemID := "event-follow-task-target"
		checkAt := now.Add(48 * time.Hour)
		seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierAction, map[string]any{
			"follow": map[string]any{
				"who":         "Linked task",
				"next":        "Wait for task completion",
				"check_at":    checkAt,
				"target_kind": w.FollowTargetTask,
				"task_id":     "todo_1",
			},
			"agent": map[string]any{
				"state":           assistant.AgentRunning,
				"machine_id":      "server",
				"session_id":      "s-existing",
				"of":              groupStateTestLast,
				"processing_turn": "turn-task-follow",
			},
		})
		svc, _ := newGroupStateTestService(t, st, true)

		// Non-conclusion actionable suggestion preserves FollowTargetTask.
		argsTodo, _ := json.Marshal(map[string]any{
			"kind":            assistant.SuggestTodo,
			"text":            "Check linked task output",
			"recap":           "Keeping task wait while offering follow-up to-do",
			"processing_turn": "turn-task-follow",
		})
		if res := svc.Tool(t.Context(), assistant.ToolCall{
			MachineID: "server", SessionID: "s-existing", Name: "inbox_suggest", Arguments: argsTodo,
		}); res.IsError {
			t.Fatalf("SuggestTodo failed: %+v", res)
		}
		mid := readStoredInboxItem(t, st, itemID)
		if mid.Follow == nil || mid.Follow.TargetKind != w.FollowTargetTask || mid.Follow.TaskID != "todo_1" {
			t.Fatalf("non-conclusion suggestion dropped FollowTargetTask: %+v", mid.Follow)
		}

		// Conclusion clears FollowTargetTask as well.
		argsDone, _ := json.Marshal(map[string]any{
			"kind":            assistant.SuggestConclusion,
			"outcome":         "done",
			"text":            "Task finished and matter settled",
			"recap":           "Done",
			"processing_turn": "turn-task-follow",
		})
		if res := svc.Tool(t.Context(), assistant.ToolCall{
			MachineID: "server", SessionID: "s-existing", Name: "inbox_suggest", Arguments: argsDone,
		}); res.IsError {
			t.Fatalf("SuggestConclusion(done) failed: %+v", res)
		}
		after := readStoredInboxItem(t, st, itemID)
		if after.Follow != nil {
			t.Fatalf("conclusion did not clear FollowTargetTask: %+v", after.Follow)
		}
	})

	t.Run("handoff_session_suggestion_preserves_waiting_follow_across_reject", func(t *testing.T) {
		st := &failingReconcileStore{}
		itemID := "event-handoff-keeps-follow"
		checkAt := now.Add(18 * time.Hour)
		seedOpenGroupedStateItem(t, st, itemID, assistant.KindDM, assistant.TierAction, map[string]any{
			"handling": map[string]any{
				"owner":      assistant.HandlingOwner,
				"state":      assistant.HandlingWaiting,
				"machine_id": "server",
				"session_id": "s-existing",
				"since":      now,
			},
			"follow": map[string]any{
				"who":         "Teammate",
				"next":        "Wait for confirmation",
				"check_at":    checkAt,
				"target_kind": w.FollowTargetCounterparty,
			},
			"handoffs": []map[string]any{{
				"machine_id":         "server",
				"session_id":         "s-handoff",
				"at":                 now,
				"pending_suggestion": true,
			}},
		})
		svc, _ := newGroupStateTestService(t, st, true)

		argsHandoff, _ := json.Marshal(map[string]any{
			"item":  itemID,
			"kind":  assistant.SuggestReply,
			"text":  "Proposed reply from handed-off session",
			"recap": "Handed-off session drafted a reply",
		})
		if res := svc.Tool(t.Context(), assistant.ToolCall{
			MachineID: "server", SessionID: "s-handoff", Name: "inbox_suggest", Arguments: argsHandoff,
		}); res.IsError {
			t.Fatalf("handoff inbox_suggest failed: %+v", res)
		}
		mid := readStoredInboxItem(t, st, itemID)
		if mid.Suggestion == nil || mid.Suggestion.Kind != assistant.SuggestReply {
			t.Fatalf("handoff suggestion not recorded: %+v", mid.Suggestion)
		}
		if mid.Handling == nil || mid.Handling.State != assistant.HandlingWaiting {
			t.Fatalf("handoff suggestion altered waiting handling: %+v", mid.Handling)
		}
		if mid.Follow == nil || mid.Follow.CheckAt == nil || !mid.Follow.CheckAt.Equal(checkAt) {
			t.Fatalf("handoff suggestion cleared waiting Follow: %+v", mid.Follow)
		}

		// Rejecting the handoff suggestion must leave HandlingWaiting with its Follow intact (not orphaned).
		code, out := postInboxSuggestionHTTP(t, svc, itemID, map[string]any{"version": mid.Suggestion.Version, "action": "reject"})
		if code != http.StatusOK {
			t.Fatalf("reject handoff suggestion failed: %d %v", code, out)
		}
		after := readStoredInboxItem(t, st, itemID)
		if after.Suggestion != nil {
			t.Fatalf("rejected suggestion remained: %+v", after.Suggestion)
		}
		if after.Handling == nil || after.Handling.State != assistant.HandlingWaiting {
			t.Fatalf("handling after reject = %+v, want waiting", after.Handling)
		}
		if after.Follow == nil || after.Follow.CheckAt == nil || !after.Follow.CheckAt.Equal(checkAt) {
			t.Fatalf("waiting item lost Follow after rejecting handoff suggestion: %+v", after.Follow)
		}
	})
}
