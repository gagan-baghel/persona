//go:build !assistant_shard || assistant_conversation

package topics

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type topicAliasHost struct{ *tp1Host }

func (topicAliasHost) PhysicalAliases(machine string) []string      { return []string{machine, "old"} }
func (topicAliasHost) IsGuest(context.Context, string, string) bool { return false }

type topicAliasStore struct {
	platform.Store
	conversationTopicStore
	rows map[[2]string]*db.LogicalConversation
}

func (s topicAliasStore) LogicalConversation(_ context.Context, machine, session string) (*db.LogicalConversation, error) {
	return s.rows[[2]string{machine, session}], nil
}

// A live match on the first machine must not hide a deletion or a different root on a later alias.
func TestConversationTopicsRejectUnsafeAliases(t *testing.T) {
	for _, tc := range []struct {
		name                string
		old                 db.LogicalConversation
		lookupErr, routeErr error
	}{
		{"deleted", db.LogicalConversation{MachineID: "old", SessionID: "chat", Deleted: true}, db.ErrConversationDeleted, errConversationTopicsNotFound},
		{"different machine", db.LogicalConversation{MachineID: "old", SessionID: "chat"}, db.ErrConversationEpoch, ErrUnavailable},
		{"different session", db.LogicalConversation{MachineID: "current", SessionID: "other"}, db.ErrConversationEpoch, ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := topicAliasHost{newTP1Host(t)}
			st := topicAliasStore{rows: map[[2]string]*db.LogicalConversation{
				{"current", "chat"}: {MachineID: "current", SessionID: "chat"},
				{"old", "chat"}:     &tc.old,
			}}
			h.SetStore(st)
			c := New(h)
			ctx := t.Context()
			if row, err := c.ReadPhysicalLogicalConversation(ctx, st, "current", "chat"); row != nil || !errors.Is(err, tc.lookupErr) {
				t.Fatalf("alias lookup = %+v, %v", row, err)
			}
			if _, err := c.resolveConversationTopicsEnsuringLogical(ctx, "current", "chat"); !errors.Is(err, tc.routeErr) {
				t.Fatalf("board resolution = %v, want %v", err, tc.routeErr)
			}
			if snap, id := c.conversationTopicsForContext(ctx, "current", "chat", ""); snap != nil || id != "" {
				t.Fatalf("unsafe context returned %+v for %q", snap, id)
			}
		})
	}
}

func TestConversationTopicsOversizeGoalCommitsFailure(t *testing.T) {
	s, f, d, runtime, model := conversationTopicIntegrationFixtureTP1(t)
	topic := ModelTopic{ID: "topic-a", Title: "Choose the release date", Status: "needs_action", SourceItemID: "item-1"}
	model.results = []ConversationTopicModelResult{
		{Goal: "Keep the existing goal", Topics: []ModelTopic{topic}},
		{Goal: strings.Repeat("界", 501), Topics: []ModelTopic{topic}},
	}
	resolved, err := s.resolveConversationTopics(t.Context(), "server", "side-chat")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.organizeConversationTopics(t.Context(), resolved); err != nil {
		t.Fatal(err)
	}
	runtime.items = append(runtime.items, proto.Item{ID: "item-2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "New work arrived"})
	f.setSessions("server", proto.Session{SessionID: "side-chat", Assistant: true, Archived: true, Rev: 101})
	if err := s.organizeConversationTopics(t.Context(), resolved); err != nil {
		t.Fatal(err)
	}
	snapshot, err := d.AssistantConversationTopics(t.Context(), resolved.Key)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Board.Freshness != "error" || snapshot.Board.LastError != string(assistantwire.ConversationTopicBoardInvalid) || snapshot.Board.Goal != "Keep the existing goal" || snapshot.Board.Version != 2 {
		t.Fatalf("oversize goal did not commit a recoverable failure: %+v", snapshot.Board)
	}
}

func TestConversationTopicsFailureKeepsTheOldHistoryGeneration(t *testing.T) {
	s, _, d, _, _ := conversationTopicIntegrationFixtureTP1(t)
	ctx := t.Context()
	resolved, err := s.resolveConversationTopics(ctx, "server", "side-chat")
	if err != nil {
		t.Fatal(err)
	}
	board := db.AssistantConversationTopicBoardRow{LogicalConversationID: resolved.Key.LogicalConversationID,
		MachineID: resolved.Key.MachineID, Space: resolved.Key.Space, History: "old-history", Epoch: 4, ProjectionVersion: 9,
		CoveredThroughItemID: "old-item", CoveredThroughSeq: 12, Freshness: "stale", UpdatedAt: conversationTopicTestAt}
	snapshot, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, resolved.Key, 0, board, nil)
	if err != nil {
		t.Fatal(err)
	}
	resolved.Logical.History = "new-history"
	resolved.Logical.Epoch = 5
	resolved.Logical.ProjectionVersion = 10
	if err := s.commitConversationTopicFailure(ctx, resolved, snapshot, assistantwire.ConversationTopicModelError, errors.New("upstream timeout"), conversationTopicWatermark{}); err != nil {
		t.Fatal(err)
	}
	got, err := d.AssistantConversationTopics(ctx, resolved.Key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Board.History != "old-history" || got.Board.Epoch != 4 || got.Board.ProjectionVersion != 9 || got.Board.CoveredThroughSeq != 12 {
		t.Fatalf("failure rebound an old cursor to a new generation: %+v", got.Board)
	}
	if got.Board.Freshness != "error" || got.Board.LastError != string(assistantwire.ConversationTopicModelError) {
		t.Fatalf("failure did not persist its stable diagnostic: %+v", got.Board)
	}
}

func TestConversationTopicsModelRequestOptionsAndFailureCauses(t *testing.T) {
	s, f, d, runtime, model := conversationTopicIntegrationFixtureTP1(t)
	ctx := t.Context()
	resolved, err := s.resolveConversationTopics(ctx, "server", "side-chat")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Truncation records model_truncated, preserves watermark 0, and sends DisableThinking + BoundOutput.
	model.errs = []error{fmt.Errorf("%w (max_tokens 8000)", ai.ErrTruncated)}
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	req := model.LastRequest()
	if !req.DisableThinking || !req.BoundOutput || req.MaxTokens != conversationTopicMaxTokens {
		t.Fatalf("model request = %+v, want DisableThinking=true BoundOutput=true MaxTokens=%d", req, conversationTopicMaxTokens)
	}
	snap, err := d.AssistantConversationTopics(ctx, resolved.Key)
	if err != nil || snap == nil || snap.Board.Freshness != "error" || snap.Board.LastError != string(assistantwire.ConversationTopicModelTruncated) || snap.Board.CoveredThroughSeq != 0 {
		t.Fatalf("truncated failure board = %+v, %v", snap, err)
	}

	// 2. Non-truncation model error records model_error.
	s.conversationTopicsClearBackoff(resolved.Key)
	model.errs = []error{nil, errors.New("upstream 502")}
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	snap, err = d.AssistantConversationTopics(ctx, resolved.Key)
	if err != nil || snap.Board.LastError != string(assistantwire.ConversationTopicModelError) {
		t.Fatalf("model_error board = %+v, %v", snap, err)
	}

	// 3. Invalid source_item_id records invalid_source.
	s.conversationTopicsClearBackoff(resolved.Key)
	model.errs = nil
	model.results = []ConversationTopicModelResult{
		{}, {},
		{Goal: "Plan", Topics: []ModelTopic{{ID: "t1", Title: "Bad source", Status: "needs_action", SourceItemID: "missing-item"}}},
	}
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	snap, err = d.AssistantConversationTopics(ctx, resolved.Key)
	if err != nil || snap.Board.LastError != string(assistantwire.ConversationTopicInvalidSource) {
		t.Fatalf("invalid_source board = %+v, %v", snap, err)
	}

	// 4. A proposal with an invalid status records reconcile.
	s.conversationTopicsClearBackoff(resolved.Key)
	model.results = append(model.results, ConversationTopicModelResult{
		Goal:   "Plan",
		Topics: []ModelTopic{{ID: "t1", Title: "Invalid status", Status: "unknown", SourceItemID: "item-1"}},
	})
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	snap, err = d.AssistantConversationTopics(ctx, resolved.Key)
	if err != nil || snap.Board.LastError != string(assistantwire.ConversationTopicReconcileFailed) {
		t.Fatalf("reconcile board = %+v, %v", snap, err)
	}

	// 5. History read failure records read_history.
	s.conversationTopicsClearBackoff(resolved.Key)
	runtime.mu.Lock()
	runtime.offline = true
	runtime.mu.Unlock()
	f.setSessions("server", proto.Session{SessionID: "side-chat", Assistant: true, Archived: true, Rev: 101})
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	snap, err = d.AssistantConversationTopics(ctx, resolved.Key)
	if err != nil || snap.Board.LastError != string(assistantwire.ConversationTopicReadHistoryFailed) {
		t.Fatalf("read_history board = %+v, %v", snap, err)
	}
}

func TestConversationTopicsErrorBackoffAndImmediateWake(t *testing.T) {
	s, _, d, runtime, model := conversationTopicIntegrationFixtureTP1(t)
	ctx := t.Context()
	now := conversationTopicTestAt
	s.conversationTopicWorkers.Now = func() time.Time { return now }

	resolved, err := s.resolveConversationTopics(ctx, "server", "side-chat")
	if err != nil {
		t.Fatal(err)
	}

	// First failure arms 30s backoff.
	model.errs = []error{fmt.Errorf("%w (max_tokens 8000)", ai.ErrTruncated)}
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 1 {
		t.Fatalf("calls = %d, want 1", model.Calls())
	}

	// Repeated settled pass during backoff window does not call the model.
	now = now.Add(15 * time.Second)
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 1 {
		t.Fatalf("backoff did not skip retry: calls = %d", model.Calls())
	}

	// After 30s, second failure doubles backoff to 1m.
	now = now.Add(20 * time.Second)
	model.errs = []error{nil, fmt.Errorf("%w (max_tokens 8000)", ai.ErrTruncated)}
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 2 {
		t.Fatalf("after first backoff elapsed: calls = %d, want 2", model.Calls())
	}
	now = now.Add(45 * time.Second)
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 2 {
		t.Fatalf("second doubled backoff did not hold at 45s: calls = %d", model.Calls())
	}

	// A new message advances the input watermark and immediately wakes the next pass.
	runtime.mu.Lock()
	runtime.items = append(runtime.items, proto.Item{ID: "item-2", Seq: 2, Role: "user", Kind: proto.KindText, Text: "Confirm the release owner"})
	runtime.mu.Unlock()
	s.ItemsChanged("server", []byte(`{"session_id":"side-chat"}`))
	model.errs = []error{nil, nil, fmt.Errorf("%w (max_tokens 8000)", ai.ErrTruncated)}
	if err := s.organizeConversationTopics(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 3 {
		t.Fatalf("stale board did not wake immediately: calls = %d, want 3", model.Calls())
	}

	// Manual force refresh wakes immediately even inside active error backoff and clears backoff on success.
	model.errs = nil
	model.results = []ConversationTopicModelResult{
		{}, {}, {},
		{Goal: "Recovered", Topics: []ModelTopic{{ID: "t1", Title: "Ship release", Status: "needs_action", SourceItemID: "item-1"}}},
	}
	if _, err := s.organizeConversationTopicsWithOptions(ctx, resolved, true); err != nil {
		t.Fatal(err)
	}
	if model.Calls() != 4 {
		t.Fatalf("manual refresh did not wake immediately: calls = %d, want 4", model.Calls())
	}
	snap, err := d.AssistantConversationTopics(ctx, resolved.Key)
	if err != nil || snap.Board.Freshness != "fresh" || snap.Board.LastError != "" || len(snap.Topics) != 1 {
		t.Fatalf("recovered board = %+v, %v", snap, err)
	}
}

func TestConversationTopicsErrorBackoffSchedule(t *testing.T) {
	var c Component
	c.conversationTopicWorkers.Now = func() time.Time { return conversationTopicTestAt }
	key := db.AssistantConversationTopicKey{MachineID: "server", LogicalConversationID: "conversation-a"}
	for i, want := range []time.Duration{conversationTopicErrorBackoffBase, 2 * conversationTopicErrorBackoffBase} {
		_, delay := c.conversationTopicsRecordError(key, "sig", 0, false, conversationTopicWatermark{})
		if delay != want {
			t.Fatalf("failure %d delay = %s, want %s", i+1, delay, want)
		}
	}
	c.conversationTopicsClearBackoff(key)
	_, delay := c.conversationTopicsRecordError(key, "sig", 0, false, conversationTopicWatermark{})
	if delay != conversationTopicErrorBackoffBase {
		t.Fatalf("delay after clearing backoff = %s, want %s", delay, conversationTopicErrorBackoffBase)
	}
	if delay := conversationTopicBackoffDelay(10); delay != conversationTopicErrorBackoffMax {
		t.Fatalf("backoff cap = %s, want %s", delay, conversationTopicErrorBackoffMax)
	}
}

func TestConversationTopicsDeterministicLimitBackoff(t *testing.T) {
	var c Component
	now := conversationTopicTestAt
	c.conversationTopicWorkers.Now = func() time.Time { return now }
	key := db.AssistantConversationTopicKey{MachineID: "server", LogicalConversationID: "conversation-a"}

	// Only live owner overrides count toward the limit.
	snapshot := &db.AssistantConversationTopicSnapshot{
		Board: db.AssistantConversationTopicBoardRow{Freshness: "error", LastError: string(assistantwire.ConversationTopicReconcileFailed)},
	}
	for i := range db.AssistantConversationTopicsMost {
		row := conversationTopicRow(fmt.Sprintf("owner-%02d", i), "Owner pinned", "resolved")
		row.Resolution = "Owner decision."
		row.UserOverride = true
		snapshot.Topics = append(snapshot.Topics, row)
	}
	deletedAt := now
	tombstone := conversationTopicRow("owner-deleted", "Deleted", "needs_action")
	tombstone.DeletedAt = &deletedAt
	tombstone.UserOverride = true
	snapshot.Topics = append(snapshot.Topics, tombstone)
	if !conversationTopicsAllUserOverridesAtLimit(snapshot.Topics) {
		t.Fatal("live owner overrides should pin the board at the limit")
	}

	// A new turn cannot free a slot on a board full of owner overrides.
	_, delay := c.conversationTopicsRecordError(key, "sig-1", conversationTopicErrorBackoffMax, true, conversationTopicWatermark{})
	if delay != conversationTopicErrorBackoffMax {
		t.Fatalf("pinned limit delay = %s, want %s", delay, conversationTopicErrorBackoffMax)
	}
	now = now.Add(5 * time.Minute)
	signatures := []string{"sig-1", "sig-2-new-turn"}
	for _, signature := range signatures {
		if !c.conversationTopicsBackoffActive(key, signature, snapshot, false, nil) {
			t.Fatalf("pinned limit backoff did not hold at 5m for %q", signature)
		}
	}
	if c.conversationTopicsBackoffActive(key, "sig-1", snapshot, true, nil) {
		t.Fatal("force refresh did not bypass pinned limit backoff")
	}
	if c.conversationTopicsBackoffActive(key, "sig-1", snapshot, false, nil) {
		t.Fatal("force refresh did not clear stored backoff")
	}

	// Deleting an owner topic frees a slot even with both tombstones still present.
	c.conversationTopicsRecordError(key, "sig-1", conversationTopicErrorBackoffMax, true, conversationTopicWatermark{})
	snapshot.Topics[0].DeletedAt = &now
	if conversationTopicsAllUserOverridesAtLimit(snapshot.Topics) {
		t.Fatal("deleted owner overrides still counted toward the limit")
	}
	for _, signature := range signatures {
		if c.conversationTopicsBackoffActive(key, signature, snapshot, false, nil) {
			t.Fatalf("backoff still active for %q after deleting an owner topic", signature)
		}
	}

	// Without a pinned board, a new history signature can resolve the limit error.
	c.conversationTopicsClearBackoff(key)
	_, delay = c.conversationTopicsRecordError(key, "sig-1", conversationTopicErrorBackoffMax, false, conversationTopicWatermark{})
	if delay != conversationTopicErrorBackoffMax {
		t.Fatalf("non-pinned limit delay = %s, want %s", delay, conversationTopicErrorBackoffMax)
	}
	if !c.conversationTopicsBackoffActive(key, "sig-1", snapshot, false, nil) {
		t.Fatal("non-pinned limit backoff did not hold for identical signature")
	}
	if c.conversationTopicsBackoffActive(key, "sig-2-new-turn", snapshot, false, nil) {
		t.Fatal("non-pinned limit backoff should release on a new signature")
	}
}

func TestConversationTopicsSanitizeRecoverableFieldsAndReconcile(t *testing.T) {
	ctx := context.Background()
	s := newTestServiceTP1(t)
	now := conversationTopicTestAt
	resolved := ConversationTopicResolved{
		Key: db.AssistantConversationTopicKey{
			MachineID:             "server",
			Space:                 "",
			LogicalConversationID: "conversation-a",
		},
	}
	existing := []db.AssistantConversationTopicRow{
		conversationTopicRow("existing-1", "Original title", "needs_action"),
	}
	history := ConversationTopicHistory{
		Items: []proto.Item{
			{ID: "item-1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Topic one"},
			{ID: "item-2", Seq: 2, Role: "user", Kind: proto.KindText, Text: "Topic two"},
			{ID: "item-3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Topic three"},
		},
		Materials: []ConversationTopicMaterial{
			{ItemID: "item-1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Topic one"},
			{ItemID: "item-2", Seq: 2, Role: "user", Kind: proto.KindText, Text: "Topic two"},
			{ItemID: "item-3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Topic three"},
		},
	}
	sourceIdx := newConversationTopicSourceIndex(existing, history)

	exact160 := strings.Repeat("a", conversationTopicTitleMaxRunes)
	overTitle := "  Verify\n" + strings.Repeat("议题描述", 50) + "  "
	overID := "topic_" + strings.Repeat("long_hallucinated_slug_", 5) // > 64 runes
	overResolution := strings.Repeat("详情", 600)                       // > 1000 runes
	overRef := strings.Repeat("r", conversationTopicRefMaxRunes+20)

	rawTopics := []ModelTopic{
		{
			ID:           assistantwire.ConversationTopicID(overID),
			Title:        overTitle,
			Status:       "resolved",
			Resolution:   overResolution,
			SourceItemID: "m1",
		},
		{
			ID:                   "topic\nwith-newline",
			Title:                exact160,
			Status:               "handed_off",
			TodoID:               wireids.TodoID(overRef),
			TargetConversationID: wireids.ConversationID(overRef),
			SourceItemID:         "m2",
		},
		{
			ID:           "existing-1",
			Title:        strings.Repeat("x", conversationTopicTitleMaxRunes+40),
			Status:       "needs_action",
			SourceItemID: "m3",
		},
	}

	proposed, failCode, err := s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, rawTopics, now)
	if err != nil || failCode != "" {
		t.Fatalf("sanitizeConversationTopicProposals failed: code=%q err=%v", failCode, err)
	}
	if len(proposed) != 3 {
		t.Fatalf("len(proposed) = %d, want 3", len(proposed))
	}

	// Over-long and control-char brand-new IDs are replaced with valid deterministic topic_<hash> IDs.
	for i := range 2 {
		if !strings.HasPrefix(proposed[i].ID, "topic_") || utf8.RuneCountInString(proposed[i].ID) > conversationTopicIDMaxRunes {
			t.Fatalf("proposed[%d].ID = %q, want valid deterministic topic id <= 64 runes", i, proposed[i].ID)
		}
	}
	// Existing stored topic keeps its original ID.
	if proposed[2].ID != "existing-1" {
		t.Fatalf("existing topic ID changed to %q", proposed[2].ID)
	}

	// Over-long multibyte title is collapsed to one line and clipped to <= 160 runes with ellipsis.
	if r := utf8.RuneCountInString(proposed[0].Title); r != conversationTopicTitleMaxRunes || !strings.HasSuffix(proposed[0].Title, "…") || strings.ContainsAny(proposed[0].Title, "\r\n") || !utf8.ValidString(proposed[0].Title) {
		t.Fatalf("sanitized over-long title invalid: runes=%d title=%q", r, proposed[0].Title)
	}
	// Exact 160-rune title stays intact without truncation.
	if proposed[1].Title != exact160 {
		t.Fatalf("exact 160-rune title was altered: len=%d", utf8.RuneCountInString(proposed[1].Title))
	}
	// Over-long resolution is clipped to <= 1000 runes with ellipsis.
	if r := utf8.RuneCountInString(proposed[0].Resolution); r != conversationTopicResolutionMaxRunes || !strings.HasSuffix(proposed[0].Resolution, "…") || !utf8.ValidString(proposed[0].Resolution) {
		t.Fatalf("sanitized over-long resolution invalid: runes=%d", r)
	}
	// Over-512-rune refs are cleared.
	if proposed[1].TodoID != "" || proposed[1].TargetConversationID != "" {
		t.Fatalf("oversized refs were not cleared: todo=%q target=%q", proposed[1].TodoID, proposed[1].TargetConversationID)
	}

	// Reconcile succeeds end-to-end without invalid topic id or title length errors.
	evidence := map[string]string{}
	for _, row := range proposed {
		evidence[row.ID] = "none"
	}
	reconciled, err := reconcileConversationTopicsWithRemovals(existing, proposed, nil, evidence)
	if err != nil {
		t.Fatalf("reconcileConversationTopicsWithRemovals failed after sanitize: %v", err)
	}
	if len(reconciled.Topics) != 3 {
		t.Fatalf("reconciled topic count = %d, want 3", len(reconciled.Topics))
	}
	// Unverified handed_off with cleared oversized refs demotes cleanly to needs_action.
	byID := map[string]db.AssistantConversationTopicRow{}
	for _, row := range reconciled.Topics {
		byID[row.ID] = row
	}
	if byID[proposed[1].ID].Status != "needs_action" {
		t.Fatalf("unverified handed_off status = %q, want needs_action", byID[proposed[1].ID].Status)
	}
}

func TestConversationTopicsSanitizePartialInvalidItemsVsFailClosed(t *testing.T) {
	ctx := context.Background()
	s := newTestServiceTP1(t)
	now := conversationTopicTestAt
	resolved := ConversationTopicResolved{
		Key: db.AssistantConversationTopicKey{
			MachineID:             "server",
			Space:                 "",
			LogicalConversationID: "conversation-a",
		},
	}
	ownerRow := conversationTopicRow("owner-1", "Owner pinned", "needs_action")
	ownerRow.UserOverride = true
	current := []db.AssistantConversationTopicRow{ownerRow}
	history := ConversationTopicHistory{
		Items: []proto.Item{
			{ID: "item-1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "First task"},
			{ID: "item-2", Seq: 2, Role: "user", Kind: proto.KindText, Text: "Second task"},
		},
		Materials: []ConversationTopicMaterial{
			{ItemID: "item-1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "First task"},
			{ItemID: "item-2", Seq: 2, Role: "user", Kind: proto.KindText, Text: "Second task"},
		},
	}
	sourceIdx := newConversationTopicSourceIndex(current, history)

	t.Run("partial unknown source_item_id skips bad item and keeps valid topics", func(t *testing.T) {
		raw := []ModelTopic{
			{ID: "t1", Title: "Valid first", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t2", Title: "Valid second", Status: "needs_action", SourceItemID: "m2"},
			{ID: "t-bad", Title: "Hallucinated source", Status: "needs_action", SourceItemID: "m52"},
		}
		proposed, failCode, err := s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, raw, now)
		if err != nil || failCode != "" {
			t.Fatalf("partial invalid_source failed batch: code=%q err=%v", failCode, err)
		}
		if len(proposed) != 2 || proposed[0].ID != "t1" || proposed[1].ID != "t2" {
			t.Fatalf("proposed = %+v, want [t1 t2]", proposed)
		}
		if proposed[0].SourceItemID != "item-1" || proposed[1].SourceItemID != "item-2" {
			t.Fatalf("canonical sources = %q, %q", proposed[0].SourceItemID, proposed[1].SourceItemID)
		}
	})

	t.Run("one valid topic plus one bad source_item_id keeps the valid topic", func(t *testing.T) {
		raw := []ModelTopic{
			{ID: "t1", Title: "Valid only", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t-bad", Title: "Hallucinated source", Status: "needs_action", SourceItemID: "m52"},
		}
		proposed, failCode, err := s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, raw, now)
		if err != nil || failCode != "" || len(proposed) != 1 || proposed[0].ID != "t1" {
			t.Fatalf("50/50 valid+invalid_source: proposed=%+v code=%q err=%v", proposed, failCode, err)
		}
	})

	t.Run("partial malformed items (empty title, invalid status, resolution-less resolved) skip bad items", func(t *testing.T) {
		raw := []ModelTopic{
			{ID: "t1", Title: "Valid one", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t2", Title: "Valid two", Status: "needs_action", SourceItemID: "m2"},
			{ID: "t-empty", Title: "   \n  ", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t-status", Title: "Bad status", Status: "in_progress", SourceItemID: "m2"},
		}
		proposed, failCode, err := s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, raw, now)
		if err != nil || failCode != "" {
			t.Fatalf("partial malformed items failed batch: code=%q err=%v", failCode, err)
		}
		if len(proposed) != 2 || proposed[0].ID != "t1" || proposed[1].ID != "t2" {
			t.Fatalf("proposed = %+v, want [t1 t2]", proposed)
		}

		// Resolution-less resolved topic is skipped when accompanied by a valid topic.
		rawResolved := []ModelTopic{
			{ID: "t1", Title: "Valid one", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t-no-res", Title: "Resolved without note", Status: "resolved", Resolution: "   ", SourceItemID: "m2"},
		}
		proposed2, failCode2, err2 := s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, rawResolved, now)
		if err2 != nil || failCode2 != "" || len(proposed2) != 1 || proposed2[0].ID != "t1" {
			t.Fatalf("partial resolution-less resolved: proposed=%+v code=%q err=%v", proposed2, failCode2, err2)
		}
	})

	t.Run("all-invalid source_item_id fails closed even with owner-override echo", func(t *testing.T) {
		raw := []ModelTopic{
			{ID: "owner-1", Title: "Owner echo", Status: "needs_action", SourceItemID: "m99"},
			{ID: "t-bad", Title: "Hallucinated source", Status: "needs_action", SourceItemID: "m52"},
		}
		_, failCode, err := s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, raw, now)
		if err == nil || failCode != assistantwire.ConversationTopicInvalidSource {
			t.Fatalf("all-invalid batch = (code=%q, err=%v), want invalid_source error", failCode, err)
		}
	})

	t.Run("valid proposals survive even when most entries are invalid", func(t *testing.T) {
		raw := []ModelTopic{
			{ID: "t1", Title: "One valid", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t-bad-1", Title: "Bad source 1", Status: "needs_action", SourceItemID: "m52"},
			{ID: "t-bad-2", Title: "Bad source 2", Status: "needs_action", SourceItemID: "m53"},
		}
		proposed, failCode, err := s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, raw, now)
		if err != nil || failCode != "" || len(proposed) != 1 || proposed[0].ID != "t1" {
			t.Fatalf("batch with two unknown sources: proposed=%+v code=%q err=%v", proposed, failCode, err)
		}

		rawMalformed := []ModelTopic{
			{ID: "t1", Title: "One valid", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t-empty-1", Title: "", Status: "needs_action", SourceItemID: "m1"},
			{ID: "t-empty-2", Title: "   ", Status: "needs_action", SourceItemID: "m2"},
		}
		proposed, failCode, err = s.sanitizeConversationTopicProposals(ctx, resolved, sourceIdx, history, rawMalformed, now)
		if err != nil || failCode != "" || len(proposed) != 1 || proposed[0].ID != "t1" {
			t.Fatalf("batch with two empty titles: proposed=%+v code=%q err=%v", proposed, failCode, err)
		}
	})

}
