//go:build !assistant_shard || assistant_conversation

package topics

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/conversationtopics"
	"github.com/nwverse/persona/server/internal/assistant/conversationtopics/conversationtopicsadapt"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The topics' tests that need no Service: the board's reducer, the model's history materials and source refs, and
// the empty failed board.

func TestConversationTopicsFirstAutomaticOrganization(t *testing.T) {
	got, err := reconcileConversationTopics(nil, []db.AssistantConversationTopicRow{
		conversationTopicRow("topic-a", "Choose a launch date", "needs_action"),
	}, map[string]string{"topic-a": "none"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "topic-a" || got[0].Status != "needs_action" {
		t.Fatalf("first organization = %+v", got)
	}
}

func TestConversationTopicsIncrementalOrganizationAddsAMissedTopic(t *testing.T) {
	current := []db.AssistantConversationTopicRow{conversationTopicRow("topic-a", "Choose a launch date", "resolved")}
	got, err := reconcileConversationTopics(current, []db.AssistantConversationTopicRow{
		conversationTopicRow("topic-b", "Confirm the release owner", "needs_action"),
	}, map[string]string{"topic-b": "none"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].ID != "topic-a" || got[1].ID != "topic-b" {
		t.Fatalf("incremental organization = %+v", got)
	}
	if got[0].Status != "resolved" {
		t.Fatal("an unrelated resolved topic was rewritten")
	}
}

func TestConversationTopicsLateModelWritePreservesOwnerCorrectionAndTombstone(t *testing.T) {
	deletedAt := conversationTopicTestAt.Add(time.Minute)
	resolved := conversationTopicRow("topic-a", "Owner wording", "resolved")
	resolved.Resolution = "The owner decided not to proceed."
	resolved.UserOverride = true
	deleted := conversationTopicRow("topic-b", "Deleted topic", "needs_action")
	deleted.DeletedAt = &deletedAt
	current := []db.AssistantConversationTopicRow{resolved, deleted}
	got, err := reconcileConversationTopics(current, []db.AssistantConversationTopicRow{
		conversationTopicRow("topic-a", "Model replacement", "needs_action"),
		conversationTopicRow("topic-b", "Resurrected topic", "needs_action"),
	}, map[string]string{"topic-a": "none", "topic-b": "none"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Title != "Owner wording" || got[0].Status != "resolved" || got[0].Resolution != resolved.Resolution {
		t.Fatalf("late model write replaced the owner correction: %+v", got)
	}
	if got[1].DeletedAt == nil || !got[1].DeletedAt.Equal(deletedAt) || got[1].Title != "Deleted topic" {
		t.Fatalf("late model write resurrected a tombstone: %+v", got[1])
	}
}

func TestConversationTopicsQueuedConversationSendStaysNeedsAction(t *testing.T) {
	queued := conversationTopicRow("topic-a", "Ask another conversation", "handed_off")
	queued.TargetConversationID = "conversation-b"
	got, err := reconcileConversationTopics(nil, []db.AssistantConversationTopicRow{queued}, map[string]string{"topic-a": "queued"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != "needs_action" {
		t.Fatalf("queued handoff = %+v", got)
	}
	queued.ID = "topic-b"
	got, err = reconcileConversationTopics(nil, []db.AssistantConversationTopicRow{queued}, map[string]string{"topic-b": "delivered"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Status != "handed_off" {
		t.Fatalf("confirmed delivery = %+v", got)
	}
}

func TestConversationTopicsNewMessageMarksBoardStale(t *testing.T) {
	got, err := conversationtopicsadapt.Stale("fresh")
	if err != nil {
		t.Fatal(err)
	}
	if got.Freshness != "stale" {
		t.Fatalf("freshness = %q", got.Freshness)
	}
	if conversationtopics.FreshnessAfterMessage(conversationtopics.FreshnessFresh()) != conversationtopics.FreshnessStale() {
		t.Fatal("new content did not invalidate the coverage watermark")
	}
}

func TestConversationTopicsReducerKeepsTheThirtyTopicLimit(t *testing.T) {
	proposed := make([]db.AssistantConversationTopicRow, 31)
	evidence := map[string]string{}
	for i := range proposed {
		id := string(rune('a'+i/26)) + string(rune('a'+i%26))
		proposed[i] = conversationTopicRow(id, "Topic", "needs_action")
		evidence[id] = "none"
	}
	if _, err := reconcileConversationTopics(nil, proposed, evidence); err == nil {
		t.Fatal("31 topics exceeded the per-conversation limit")
	}
}

func TestConversationTopicsReconcileAtLimitEvictsOldestAutomaticResolvedAndPreservesOverrides(t *testing.T) {
	deletedAt := conversationTopicTestAt.Add(10 * time.Minute)
	current := make([]db.AssistantConversationTopicRow, 0, db.AssistantConversationTopicsMost+3)

	// 2 owner-overridden resolved topics (oldest timestamps — must NEVER be evicted).
	for i := range 2 {
		row := conversationTopicRow(fmt.Sprintf("owner-resolved-%d", i), "Owner resolved", "resolved")
		row.Resolution = "Owner decided."
		row.UserOverride = true
		row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(i) * time.Second)
		current = append(current, row)
	}
	// 10 automatic resolved topics with ascending UpdatedAt.
	for i := range 10 {
		row := conversationTopicRow(fmt.Sprintf("auto-resolved-%02d", i), "Auto resolved", "resolved")
		row.Resolution = "Done."
		row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(10+i) * time.Second)
		current = append(current, row)
	}
	// 18 automatic active topics (total 30 live).
	for i := range 18 {
		row := conversationTopicRow(fmt.Sprintf("auto-active-%02d", i), "Active work", "needs_action")
		row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(30+i) * time.Second)
		current = append(current, row)
	}
	// 3 deletion tombstones (must stay persisted and must not consume live slots).
	for i := range 3 {
		row := conversationTopicRow(fmt.Sprintf("tombstone-%d", i), "Deleted", "needs_action")
		row.DeletedAt = &deletedAt
		row.UserOverride = true
		current = append(current, row)
	}

	proposed := []db.AssistantConversationTopicRow{
		conversationTopicRow("new-topic-1", "New decision 1", "needs_action"),
		conversationTopicRow("new-topic-2", "New decision 2", "needs_action"),
	}
	res, err := reconcileConversationTopicsWithRemovals(current, proposed, nil, map[string]string{
		"new-topic-1": "none",
		"new-topic-2": "none",
	})
	if err != nil {
		t.Fatalf("reconcile at limit failed: %v", err)
	}
	if len(res.pruned) != 2 || res.pruned[0] != "auto-resolved-00" || res.pruned[1] != "auto-resolved-01" {
		t.Fatalf("pruned = %v, want [auto-resolved-00 auto-resolved-01]", res.pruned)
	}
	liveCount, tombstones := 0, 0
	byID := map[string]db.AssistantConversationTopicRow{}
	for _, row := range res.Topics {
		byID[row.ID] = row
		if row.DeletedAt != nil {
			tombstones++
		} else {
			liveCount++
		}
	}
	if liveCount != db.AssistantConversationTopicsMost || tombstones != 3 {
		t.Fatalf("live=%d tombstones=%d, want 30 and 3", liveCount, tombstones)
	}
	for _, want := range []string{"owner-resolved-0", "owner-resolved-1", "auto-resolved-02", "auto-active-00", "new-topic-1", "new-topic-2"} {
		if _, ok := byID[want]; !ok {
			t.Fatalf("expected topic %q to be preserved", want)
		}
	}
	for _, gone := range []string{"auto-resolved-00", "auto-resolved-01"} {
		if _, ok := byID[gone]; ok {
			t.Fatalf("expected evicted topic %q to be removed", gone)
		}
	}
}

func TestConversationTopicsReconcileModelMergeShrinksAndProtectsOverrides(t *testing.T) {
	deletedAt := conversationTopicTestAt.Add(time.Minute)
	owner := conversationTopicRow("topic-owner", "Owner topic", "needs_action")
	owner.UserOverride = true
	tombstone := conversationTopicRow("topic-tombstone", "Deleted topic", "needs_action")
	tombstone.DeletedAt = &deletedAt
	current := []db.AssistantConversationTopicRow{
		conversationTopicRow("topic-a", "Release checklist part 1", "needs_action"),
		conversationTopicRow("topic-b", "Release checklist part 2", "needs_action"),
		conversationTopicRow("topic-c", "Unrelated topic", "needs_action"),
		owner,
		tombstone,
	}
	proposed := []db.AssistantConversationTopicRow{
		conversationTopicRow("topic-a", "Consolidated release checklist", "needs_action"),
	}
	// Model requests removing duplicate topic-b, plus erroneously lists topic-a (kept), topic-owner, and tombstone.
	removed := []string{"topic-b", "topic-a", "topic-owner", "topic-tombstone", "nonexistent-id"}
	res, err := reconcileConversationTopicsWithRemovals(current, proposed, removed, map[string]string{"topic-a": "none"})
	if err != nil {
		t.Fatalf("merge shrink failed: %v", err)
	}
	if len(res.pruned) != 1 || res.pruned[0] != "topic-b" {
		t.Fatalf("pruned = %v, want [topic-b]", res.pruned)
	}
	byID := map[string]db.AssistantConversationTopicRow{}
	for _, row := range res.Topics {
		byID[row.ID] = row
	}
	if _, exists := byID["topic-b"]; exists {
		t.Fatal("merged duplicate topic-b should have been removed")
	}
	if byID["topic-a"].Title != "Consolidated release checklist" {
		t.Fatalf("topic-a not updated: %+v", byID["topic-a"])
	}
	if _, exists := byID["topic-c"]; !exists {
		t.Fatal("untouched topic-c was unexpectedly dropped")
	}
	if !byID["topic-owner"].UserOverride || byID["topic-tombstone"].DeletedAt == nil {
		t.Fatalf("protected rows altered: owner=%+v tombstone=%+v", byID["topic-owner"], byID["topic-tombstone"])
	}
}

func TestConversationTopicsReconcileAllUserOverridesAndActiveFallback(t *testing.T) {
	t.Run("30 user_override topics cannot be evicted automatically", func(t *testing.T) {
		current := make([]db.AssistantConversationTopicRow, db.AssistantConversationTopicsMost)
		for i := range current {
			row := conversationTopicRow(fmt.Sprintf("owner-%02d", i), "Owner pinned", "resolved")
			row.Resolution = "Owner decision."
			row.UserOverride = true
			current[i] = row
		}
		_, err := reconcileConversationTopicsWithRemovals(current, []db.AssistantConversationTopicRow{
			conversationTopicRow("auto-overflow", "New auto topic", "needs_action"),
		}, nil, map[string]string{"auto-overflow": "none"})
		if !errors.Is(err, db.ErrAssistantConversationTopicLimit) {
			t.Fatalf("overflow against 30 user_override rows = %v, want ErrAssistantConversationTopicLimit", err)
		}
	})

	t.Run("30 automatic active topics evict oldest omitted active so long conversations still advance", func(t *testing.T) {
		current := make([]db.AssistantConversationTopicRow, db.AssistantConversationTopicsMost)
		for i := range current {
			row := conversationTopicRow(fmt.Sprintf("active-%02d", i), "Active", "needs_action")
			row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(i) * time.Second)
			current[i] = row
		}
		res, err := reconcileConversationTopicsWithRemovals(current, []db.AssistantConversationTopicRow{
			conversationTopicRow("new-active", "Recent active topic", "needs_action"),
		}, nil, map[string]string{"new-active": "none"})
		if err != nil {
			t.Fatalf("active eviction failed: %v", err)
		}
		if len(res.pruned) != 1 || res.pruned[0] != "active-00" || len(res.Topics) != db.AssistantConversationTopicsMost {
			t.Fatalf("pruned=%v len=%d", res.pruned, len(res.Topics))
		}
	})

	t.Run("full-board proposal over 30 echoes existing topics and evicts oldest automatic rows", func(t *testing.T) {
		deletedAt := conversationTopicTestAt.Add(10 * time.Minute)
		later := conversationTopicTestAt.Add(30 * time.Minute)
		current := make([]db.AssistantConversationTopicRow, 0, db.AssistantConversationTopicsMost+2)

		// 2 owner-overridden resolved topics (oldest timestamps — must NEVER be evicted).
		for i := range 2 {
			row := conversationTopicRow(fmt.Sprintf("owner-resolved-%d", i), "Owner resolved", "resolved")
			row.Resolution = "Owner decided."
			row.UserOverride = true
			row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(i) * time.Second)
			current = append(current, row)
		}
		// 6 automatic resolved topics with ascending UpdatedAt.
		for i := range 6 {
			row := conversationTopicRow(fmt.Sprintf("auto-resolved-%02d", i), "Auto resolved", "resolved")
			row.Resolution = "Done."
			row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(10+i) * time.Second)
			current = append(current, row)
		}
		// 22 automatic active topics (total 30 live).
		for i := range 22 {
			row := conversationTopicRow(fmt.Sprintf("auto-active-%02d", i), "Active work", "needs_action")
			row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(30+i) * time.Second)
			current = append(current, row)
		}
		// 2 deletion tombstones (must stay persisted and must not consume live capacity).
		for i := range 2 {
			row := conversationTopicRow(fmt.Sprintf("tombstone-%d", i), "Deleted", "needs_action")
			row.DeletedAt = &deletedAt
			row.UserOverride = true
			current = append(current, row)
		}

		// Model echoes all 30 live topics (updating one active topic and newly resolving another) plus 5 brand-new topics (35 total).
		proposed := make([]db.AssistantConversationTopicRow, 0, db.AssistantConversationTopicsMost+5)
		evidence := map[string]string{}
		for _, row := range current {
			if row.DeletedAt != nil {
				continue
			}
			echo := row
			echo.UpdatedAt = later
			if echo.ID == "auto-active-00" {
				echo.Title = "Updated active work"
			}
			if echo.ID == "auto-active-01" {
				echo.Status = "resolved"
				echo.Resolution = "Resolved during this pass."
			}
			proposed = append(proposed, echo)
			evidence[echo.ID] = "none"
		}
		for i := range 5 {
			id := fmt.Sprintf("new-topic-%d", i+1)
			row := conversationTopicRow(id, fmt.Sprintf("New topic %d", i+1), "needs_action")
			row.UpdatedAt = later
			proposed = append(proposed, row)
			evidence[id] = "none"
		}
		if len(proposed) != 35 {
			t.Fatalf("precondition failed: len(proposed) = %d, want 35", len(proposed))
		}

		res, err := reconcileConversationTopicsWithRemovals(current, proposed, nil, evidence)
		if err != nil {
			t.Fatalf("full-board over-cap proposal failed: %v", err)
		}
		wantPruned := []string{"auto-resolved-00", "auto-resolved-01", "auto-resolved-02", "auto-resolved-03", "auto-resolved-04"}
		if len(res.pruned) != len(wantPruned) {
			t.Fatalf("pruned = %v, want %v", res.pruned, wantPruned)
		}
		for i, want := range wantPruned {
			if res.pruned[i] != want {
				t.Fatalf("pruned[%d] = %q, want %q (all=%v)", i, res.pruned[i], want, res.pruned)
			}
		}
		liveCount, tombstones := 0, 0
		byID := map[string]db.AssistantConversationTopicRow{}
		for _, row := range res.Topics {
			byID[row.ID] = row
			if row.DeletedAt != nil {
				tombstones++
			} else {
				liveCount++
			}
		}
		if liveCount != db.AssistantConversationTopicsMost || tombstones != 2 {
			t.Fatalf("live=%d tombstones=%d, want 30 and 2", liveCount, tombstones)
		}
		if byID["auto-active-00"].Title != "Updated active work" {
			t.Fatalf("updated topic lost edit: %+v", byID["auto-active-00"])
		}
		if byID["auto-active-01"].Status != "resolved" || byID["auto-active-01"].Resolution != "Resolved during this pass." {
			t.Fatalf("newly resolved topic lost resolution: %+v", byID["auto-active-01"])
		}
		for _, want := range []string{"owner-resolved-0", "owner-resolved-1", "auto-resolved-05", "tombstone-0", "tombstone-1", "new-topic-1", "new-topic-5"} {
			if _, ok := byID[want]; !ok {
				t.Fatalf("expected topic %q to be preserved", want)
			}
		}
	})

	t.Run("full-board proposal over 30 with all active topics evicts by original UpdatedAt", func(t *testing.T) {
		later := conversationTopicTestAt.Add(time.Hour)
		current := make([]db.AssistantConversationTopicRow, db.AssistantConversationTopicsMost)
		proposed := make([]db.AssistantConversationTopicRow, 0, db.AssistantConversationTopicsMost+3)
		evidence := map[string]string{}
		for i := range current {
			row := conversationTopicRow(fmt.Sprintf("active-%02d", i), "Active", "needs_action")
			row.UpdatedAt = conversationTopicTestAt.Add(time.Duration(i) * time.Second)
			current[i] = row
			echo := row
			echo.UpdatedAt = later
			proposed = append(proposed, echo)
			evidence[echo.ID] = "none"
		}
		for i := range 3 {
			id := fmt.Sprintf("fresh-%d", i)
			row := conversationTopicRow(id, "Fresh active", "needs_action")
			row.UpdatedAt = later
			proposed = append(proposed, row)
			evidence[id] = "none"
		}
		res, err := reconcileConversationTopicsWithRemovals(current, proposed, nil, evidence)
		if err != nil {
			t.Fatalf("echoed active eviction failed: %v", err)
		}
		if len(res.pruned) != 3 || res.pruned[0] != "active-00" || res.pruned[1] != "active-01" || res.pruned[2] != "active-02" || len(res.Topics) != db.AssistantConversationTopicsMost {
			t.Fatalf("pruned=%v len=%d", res.pruned, len(res.Topics))
		}
	})

	t.Run("full-board proposal echoing 30 user_override rows plus 1 new topic still returns limit error", func(t *testing.T) {
		current := make([]db.AssistantConversationTopicRow, db.AssistantConversationTopicsMost)
		proposed := make([]db.AssistantConversationTopicRow, 0, db.AssistantConversationTopicsMost+1)
		evidence := map[string]string{}
		for i := range current {
			row := conversationTopicRow(fmt.Sprintf("owner-%02d", i), "Owner pinned", "resolved")
			row.Resolution = "Owner decision."
			row.UserOverride = true
			current[i] = row
			proposed = append(proposed, row)
			evidence[row.ID] = "none"
		}
		overflow := conversationTopicRow("auto-overflow", "New auto topic", "needs_action")
		proposed = append(proposed, overflow)
		evidence[overflow.ID] = "none"
		_, err := reconcileConversationTopicsWithRemovals(current, proposed, nil, evidence)
		if !errors.Is(err, db.ErrAssistantConversationTopicLimit) {
			t.Fatalf("echoed overflow against 30 user_override rows = %v, want ErrAssistantConversationTopicLimit", err)
		}
	})

	t.Run("more than 30 brand-new topics in a single proposal still returns limit error", func(t *testing.T) {
		current := []db.AssistantConversationTopicRow{conversationTopicRow("existing-00", "Existing", "resolved")}
		current[0].Resolution = "Done."
		proposed := make([]db.AssistantConversationTopicRow, db.AssistantConversationTopicsMost+1)
		evidence := map[string]string{}
		for i := range proposed {
			id := fmt.Sprintf("brand-new-%02d", i)
			proposed[i] = conversationTopicRow(id, "Brand new", "needs_action")
			evidence[id] = "none"
		}
		_, err := reconcileConversationTopicsWithRemovals(current, proposed, nil, evidence)
		if !errors.Is(err, db.ErrAssistantConversationTopicLimit) {
			t.Fatalf("31 brand-new topics against existing board = %v, want ErrAssistantConversationTopicLimit", err)
		}
	})
}

func TestConversationTopicsInputBudgetDoesNotCoverTheUnreadTail(t *testing.T) {
	items := make([]proto.Item, 14)
	for i := range items {
		items[i] = proto.Item{ID: fmt.Sprintf("item-%d", i+1), Seq: i + 1, Role: "user", Kind: proto.KindText,
			Text: strings.Repeat("x", conversationTopicItemRunes)}
	}
	materials, truncated, cutoff := conversationTopicMaterials(items)
	if !truncated || cutoff == 0 || len(materials) == 0 {
		t.Fatalf("budget result: materials=%d truncated=%v cutoff=%d", len(materials), truncated, cutoff)
	}
	history := ConversationTopicHistory{Items: items, Materials: materials, ThroughID: "item-14", ThroughSeq: 14}
	history.excludeFrom(cutoff, "previous", 7)
	if history.ThroughID != fmt.Sprintf("item-%d", cutoff-1) || history.ThroughSeq != cutoff-1 {
		t.Fatalf("coverage advanced over unread input: %+v", history)
	}
	for _, item := range history.Items {
		if item.Seq >= cutoff {
			t.Fatalf("unread item %d remained in the model batch", item.Seq)
		}
	}
}

func TestConversationTopicsMaterialsAttachConversationSendResult(t *testing.T) {
	items := []proto.Item{
		{ID: "u1", Seq: 1, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu-sent", ToolName: "mcp__persona__conversation_send",
			ToolInput: []byte(`{"id":"conv-alpha-00000001","text":"Please take item 1"}`)},
		{ID: "r1", Seq: 2, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu-sent",
			Text: "Sent to 「Alpha」 (conv-alpha-00000001)."},
		{ID: "u2", Seq: 3, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu-queued", ToolName: "mcp__persona__conversation_send",
			ToolInput: []byte(`{"id":"conv-alpha-00000001","text":"Please take item 2"}`)},
		{ID: "r2", Seq: 4, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu-queued",
			Text: `"Alpha" is running: the message is queued (1 waiting) and goes in when its current turn ends.`},
		{ID: "u3", Seq: 5, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "tu-other", ToolName: "bash",
			ToolInput: []byte(`{"cmd":"echo hi"}`)},
		{ID: "r3", Seq: 6, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tu-other",
			Text: "unrelated tool output"},
	}
	materials, truncated, cutoff := conversationTopicMaterials(items)
	if truncated || cutoff != 0 || len(materials) != 3 {
		t.Fatalf("materials = %d truncated=%v cutoff=%d", len(materials), truncated, cutoff)
	}
	if !strings.Contains(materials[0].Text, "result: Sent to 「Alpha」 (conv-alpha-00000001).") {
		t.Fatalf("sent tool_result missing from material: %q", materials[0].Text)
	}
	if !strings.Contains(materials[1].Text, "result: \"Alpha\" is running: the message is queued (1 waiting)") {
		t.Fatalf("queued tool_result missing from material: %q", materials[1].Text)
	}
	if strings.Contains(materials[2].Text, "unrelated tool output") {
		t.Fatalf("non-send tool_result leaked into material: %q", materials[2].Text)
	}
}

func TestConversationTopicsSourceIndexShortRefsAndCompatibility(t *testing.T) {
	const (
		segOneID   = "0123456789abcdef0123456789abcdef"
		segTwoID   = "fedcba9876543210fedcba9876543210"
		uuidItem   = "11111111-2222-4333-8444-555555555555#0"
		segItemRaw = "93@aaaaaaaaaaaaaaaaaaaa#1"
		segItem    = "segment:" + segOneID + ":" + segItemRaw
		sendItem   = "segment:" + segOneID + ":93@aaaaaaaaaaaaaaaaaaaa#2"
		currOldID  = "segment:" + segTwoID + ":138@bbbbbbbbbbbbbbbbbbbb#0"
		sharedRaw  = "dup-raw#0"
		dupSegOne  = "segment:" + segOneID + ":" + sharedRaw
		dupSegTwo  = "segment:" + segTwoID + ":" + sharedRaw
	)
	deletedAt := conversationTopicTestAt
	current := []db.AssistantConversationTopicRow{
		{ID: "topic-existing", Title: "Old topic", Status: "needs_action", SourceItemID: currOldID},
		{ID: "topic-owner", Title: "Owner manual topic", Status: "needs_action", SourceItemID: "", UserOverride: true},
		{ID: "topic-deleted", Title: "Deleted topic", Status: "needs_action", SourceItemID: "deleted-src", DeletedAt: &deletedAt},
		{ID: "topic-overlap", Title: "Overlaps new history", Status: "needs_action", SourceItemID: uuidItem},
	}
	history := ConversationTopicHistory{
		Items: []proto.Item{
			{ID: uuidItem, Seq: 91, Role: "user", Kind: proto.KindText, Text: "Choose release date"},
			{ID: segItem, Seq: 93, Role: "assistant", Kind: proto.KindText, Text: "Handing off now"},
			{ID: sendItem, Seq: 93, Role: "assistant", Kind: proto.KindToolUse, ToolName: "mcp__persona__conversation_send"},
			{ID: dupSegOne, Seq: 95, Role: "user", Kind: proto.KindText, Text: "Seg one"},
			{ID: dupSegTwo, Seq: 96, Role: "user", Kind: proto.KindText, Text: "Seg two"},
		},
		Materials: []ConversationTopicMaterial{
			{ItemID: uuidItem, Seq: 91, Role: "user", Kind: proto.KindText, Text: "Choose release date"},
			{ItemID: segItem, Seq: 93, Role: "assistant", Kind: proto.KindText, Text: "Handing off now"},
			{ItemID: sendItem, Seq: 93, Role: "assistant", Kind: proto.KindToolUse, Text: "conversation_send"},
			{ItemID: dupSegOne, Seq: 95, Role: "user", Kind: proto.KindText, Text: "Seg one"},
			{ItemID: dupSegTwo, Seq: 96, Role: "user", Kind: proto.KindText, Text: "Seg two"},
		},
	}

	idx := newConversationTopicSourceIndex(current, history)

	// 1. Model-facing new_history and current_topics use short monotonic refs instead of long opaque IDs.
	if len(idx.modelNew) != 5 || idx.modelNew[0].ItemID != "m1" || idx.modelNew[1].ItemID != "m2" || idx.modelNew[2].ItemID != "m3" {
		t.Fatalf("modelNew refs = %+v", idx.modelNew)
	}
	if len(idx.modelCurrent) != 3 {
		t.Fatalf("modelCurrent count = %d, want 3 (deleted topic excluded)", len(idx.modelCurrent))
	}
	if idx.modelCurrent[0].SourceItemID != "c1" {
		t.Fatalf("existing topic ref = %q, want c1", idx.modelCurrent[0].SourceItemID)
	}
	if idx.modelCurrent[1].SourceItemID != "" {
		t.Fatalf("owner topic without source got ref %q", idx.modelCurrent[1].SourceItemID)
	}
	if idx.modelCurrent[2].SourceItemID != "m1" {
		t.Fatalf("overlapping topic ref = %q, want m1", idx.modelCurrent[2].SourceItemID)
	}

	// 2. Short refs, canonical IDs, unique unprefixed segment IDs, and bare seq numbers resolve cleanly.
	cases := []struct {
		name      string
		candidate ModelTopic
		want      string
		ok        bool
	}{
		{"short ref new UUID", ModelTopic{SourceItemID: "m1"}, uuidItem, true},
		{"short ref new segment", ModelTopic{SourceItemID: "m2"}, segItem, true},
		{"short ref current", ModelTopic{ID: "topic-existing", SourceItemID: "c1"}, currOldID, true},
		{"empty source inherits existing", ModelTopic{ID: "topic-existing", SourceItemID: ""}, currOldID, true},
		{"canonical UUID compat", ModelTopic{SourceItemID: uuidItem}, uuidItem, true},
		{"canonical segment compat", ModelTopic{SourceItemID: segItem}, segItem, true},
		{"canonical current compat", ModelTopic{ID: "topic-existing", SourceItemID: currOldID}, currOldID, true},
		{"unprefixed unique segment suffix", ModelTopic{SourceItemID: segItemRaw}, segItem, true},
		{"ambiguous unprefixed segment suffix rejected", ModelTopic{SourceItemID: sharedRaw}, "", false},
		{"bare seq unique", ModelTopic{SourceItemID: "91"}, uuidItem, true},
		{"bare seq multi-item prefers conversation_send for handoff", ModelTopic{Status: "handed_off", TargetConversationID: "conv-b", SourceItemID: "93"}, sendItem, true},
		{"bare seq multi-item default first material", ModelTopic{Status: "needs_action", SourceItemID: "93"}, segItem, true},
		{"dropped hex char rejected", ModelTopic{SourceItemID: "138@bbbbbbbbbbbbbbbbbbb#0"}, "", false},
		{"mistyped UUID rejected", ModelTopic{SourceItemID: "11111111-2222-4333-8444-555555555556#0"}, "", false},
		{"placeholder rejected", ModelTopic{SourceItemID: "1016-placeholder"}, "", false},
		{"unknown seq rejected", ModelTopic{SourceItemID: "9999"}, "", false},
		{"deleted source rejected for new topic id", ModelTopic{ID: "topic-new", SourceItemID: "deleted-src"}, "", false},
		{"deleted source matches tombstone when id empty", ModelTopic{ID: "", SourceItemID: "deleted-src"}, "deleted-src", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := idx.Resolve(tc.candidate)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("resolve(%+v) = (%q, %v), want (%q, %v)", tc.candidate, got, ok, tc.want, tc.ok)
			}
		})
	}
	if !idx.NonWritableExisting("topic-owner") || !idx.NonWritableExisting("topic-deleted") || idx.NonWritableExisting("topic-existing") {
		t.Fatal("non-writable existing topic classification failed")
	}
}

// TestConversationTopics22454EmptyFailedBoardPredicate pins the exact cold-start failure shape the route guard uses.
func TestConversationTopics22454EmptyFailedBoardPredicate(t *testing.T) {
	live := conversationTopicRow("topic-a", "Existing", "needs_action")
	tombstone := live
	deletedAt := conversationTopicTestAt.Add(time.Minute)
	tombstone.DeletedAt = &deletedAt
	emptyError := &db.AssistantConversationTopicSnapshot{Board: db.AssistantConversationTopicBoardRow{
		Freshness: "error", CoveredThroughSeq: 0, Goal: "",
	}}
	cases := []struct {
		name     string
		snapshot *db.AssistantConversationTopicSnapshot
		want     bool
	}{
		{"nil", nil, false},
		{"empty error cold start", emptyError, true},
		{"error with goal", &db.AssistantConversationTopicSnapshot{Board: db.AssistantConversationTopicBoardRow{Freshness: "error", CoveredThroughSeq: 0, Goal: "Plan"}}, false},
		{"error with covered seq", &db.AssistantConversationTopicSnapshot{Board: db.AssistantConversationTopicBoardRow{Freshness: "error", CoveredThroughSeq: 3}}, false},
		{"stale empty with last error", &db.AssistantConversationTopicSnapshot{Board: db.AssistantConversationTopicBoardRow{Freshness: "stale", LastError: "model_error"}}, false},
		{"error with a live topic", &db.AssistantConversationTopicSnapshot{Board: emptyError.Board, Topics: []db.AssistantConversationTopicRow{live}}, false},
		{"error with only tombstones", &db.AssistantConversationTopicSnapshot{Board: emptyError.Board, Topics: []db.AssistantConversationTopicRow{tombstone}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := conversationTopicsEmptyFailedBoard(tc.snapshot); got != tc.want {
				t.Fatalf("conversationTopicsEmptyFailedBoard = %v, want %v", got, tc.want)
			}
		})
	}
}
