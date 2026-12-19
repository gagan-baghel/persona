package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestConversationBranchesLifecycleAndPruning(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	mid := wireids.MachineID("m1")
	sid := wireids.SessionID("chat-1")
	gid := proto.BranchGroupID("bg_001")
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	// 1. Pending branch is invisible to committed reads and cleanly rolled back by DeletePendingBranch.
	pending, err := d.CreatePendingBranch(ctx, ConversationBranchSnapshot{
		ID:             "br_rollback",
		GroupID:        gid,
		MachineID:      mid,
		SessionID:      sid,
		AnchorItemID:   "a1#0",
		ReplacedItemID: "u2_fail#0",
		Kind:           proto.BranchKindEdit,
		Preview:        "failed rewind draft",
		FeedIDs:        []proto.FeedID{"feed_pending"},
		SourceHistory:  "h1",
		Items: []proto.Item{
			{ID: "u2_fail#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "failed rewind draft"},
		},
		CreatedAt: base,
	})
	if err != nil {
		t.Fatalf("CreatePendingBranch: %v", err)
	}
	if pending.State != proto.BranchStatePending || pending.VersionIndex != 1 {
		t.Fatalf("unexpected pending branch: %+v", pending)
	}
	if list, err := d.ListCommittedBranches(ctx, mid, sid); err != nil || len(list) != 0 {
		t.Fatalf("pending branch leaked into ListCommittedBranches: %+v err=%v", list, err)
	}
	if got, _, err := d.GetCommittedBranch(ctx, mid, sid, "br_rollback"); err != nil || got != nil {
		t.Fatalf("pending branch leaked into GetCommittedBranch: %+v err=%v", got, err)
	}
	if archived, err := d.FindArchivedBranchItem(ctx, mid, sid, "u2_fail#0"); err != nil || archived != nil {
		t.Fatalf("pending branch leaked into FindArchivedBranchItem: %+v err=%v", archived, err)
	}
	if feedSet, err := d.ArchivedFeedIDs(ctx, sid); err != nil || len(feedSet) != 0 {
		t.Fatalf("pending branch leaked into ArchivedFeedIDs: %+v err=%v", feedSet, err)
	}
	if err := d.DeletePendingBranch(ctx, "br_rollback"); err != nil {
		t.Fatalf("DeletePendingBranch: %v", err)
	}

	// 2. Commit v1, bind replacement u2_v2#0, then commit v2 in the same group (version_index 2).
	if _, err := d.CreatePendingBranch(ctx, ConversationBranchSnapshot{
		ID:             "br_v1",
		GroupID:        gid,
		MachineID:      mid,
		SessionID:      sid,
		AnchorItemID:   "a1#0",
		ReplacedItemID: "u2_v1#0",
		Kind:           proto.BranchKindEdit,
		Preview:        "Plan a 2-day Osaka trip",
		FeedIDs:        []proto.FeedID{"f_old_1"},
		SourceHistory:  "h1",
		Items: []proto.Item{
			{ID: "u2_v1#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Plan a 2-day Osaka trip"},
			{ID: "a2_v1#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Osaka plan"},
		},
		CreatedAt: base,
	}); err != nil {
		t.Fatalf("CreatePendingBranch v1: %v", err)
	}
	v1, err := d.CommitBranch(ctx, "br_v1")
	if err != nil {
		t.Fatalf("CommitBranch v1: %v", err)
	}
	if v1.State != proto.BranchStateCommitted || v1.VersionIndex != 1 {
		t.Fatalf("unexpected committed v1: %+v", v1)
	}
	// DeletePendingBranch must never delete an already-committed branch.
	if err := d.DeletePendingBranch(ctx, "br_v1"); err != nil {
		t.Fatalf("DeletePendingBranch on committed: %v", err)
	}
	// Detached branch total is 1 before replacement binds.
	archivedDetached, err := d.FindArchivedBranchItem(ctx, mid, sid, "u2_v1#0")
	if err != nil || archivedDetached == nil {
		t.Fatalf("FindArchivedBranchItem detached: got=%+v err=%v", archivedDetached, err)
	}
	if archivedDetached.Ref.BranchID != "br_v1" || archivedDetached.Ref.VersionIndex != 1 || archivedDetached.Ref.Total != 1 {
		t.Fatalf("unexpected detached branch_ref: %+v", archivedDetached.Ref)
	}

	// Bind replacement u2_v2#0 -> total becomes 2.
	if n, err := d.BindBranchReplacement(ctx, mid, sid, gid, "u2_v2#0"); err != nil || n != 1 {
		t.Fatalf("BindBranchReplacement v1: n=%d err=%v", n, err)
	}
	// Commit v2 in the same group.
	if _, err := d.CreatePendingBranch(ctx, ConversationBranchSnapshot{
		ID:             "br_v2",
		GroupID:        gid,
		MachineID:      mid,
		SessionID:      sid,
		AnchorItemID:   "a1#0",
		ReplacedItemID: "u2_v2#0",
		Kind:           proto.BranchKindEdit,
		Preview:        "Plan a 3-day Kyoto trip",
		SourceHistory:  "h2",
		Items: []proto.Item{
			{ID: "u2_v2#0", Seq: 5, Role: "user", Kind: proto.KindText, Text: "Plan a 3-day Kyoto trip"},
			{ID: "a2_v2#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "Kyoto plan"},
		},
		CreatedAt: base.Add(time.Minute),
	}); err != nil {
		t.Fatalf("CreatePendingBranch v2: %v", err)
	}
	v2, err := d.CommitBranch(ctx, "br_v2")
	if err != nil {
		t.Fatalf("CommitBranch v2: %v", err)
	}
	if v2.VersionIndex != 2 {
		t.Fatalf("expected v2 version_index=2, got %d", v2.VersionIndex)
	}
	if n, err := d.BindBranchReplacement(ctx, mid, sid, gid, "u2_v3#0"); err != nil || n != 1 {
		t.Fatalf("BindBranchReplacement v2: n=%d err=%v", n, err)
	}
	archived, err := d.FindArchivedBranchItem(ctx, mid, sid, "u2_v1#0")
	if err != nil || archived == nil {
		t.Fatalf("FindArchivedBranchItem v1 after v2: got=%+v err=%v", archived, err)
	}
	if archived.Ref.VersionIndex != 1 || archived.Ref.Total != 3 || archived.Item.Text != "Plan a 2-day Osaka trip" {
		t.Fatalf("unexpected archived item/ref: %+v", archived)
	}

	// Verify ArchivedFeedIDs and FeedRowsByIDs.
	if err := d.AppendFeed(ctx, FeedRow{ID: "f_old_1", Conversation: string(sid), At: base.Add(5 * time.Second), Kind: "conclusion", Body: []byte(`{"text":"old"}`)}); err != nil {
		t.Fatalf("AppendFeed: %v", err)
	}
	feedSet, err := d.ArchivedFeedIDs(ctx, sid)
	if err != nil || !feedSet["f_old_1"] {
		t.Fatalf("expected f_old_1 in ArchivedFeedIDs, got %+v err=%v", feedSet, err)
	}
	feedRows, err := d.FeedRowsByIDs(ctx, string(sid), []proto.FeedID{"f_old_1"})
	if err != nil || len(feedRows) != 1 || feedRows[0].ID != "f_old_1" {
		t.Fatalf("FeedRowsByIDs: got=%+v err=%v", feedRows, err)
	}

	// 3. Pruning beyond MaxConversationBranches (50): add 53 more committed branches (total 55).
	for i := 0; i < 53; i++ {
		id := proto.BranchID(fmt.Sprintf("br_prune_%03d", i))
		if _, err := d.CreatePendingBranch(ctx, ConversationBranchSnapshot{
			ID:             id,
			GroupID:        proto.BranchGroupID(fmt.Sprintf("bg_prune_%03d", i)),
			MachineID:      mid,
			SessionID:      sid,
			ReplacedItemID: proto.ItemID(fmt.Sprintf("u_p_%03d#0", i)),
			Kind:           proto.BranchKindRewind,
			Preview:        fmt.Sprintf("msg %d", i),
			Items:          []proto.Item{{ID: fmt.Sprintf("u_p_%03d#0", i), Seq: i + 10, Role: "user", Kind: proto.KindText, Text: "x"}},
			CreatedAt:      base.Add(time.Duration(i+2) * time.Minute),
		}); err != nil {
			t.Fatalf("CreatePendingBranch %s: %v", id, err)
		}
		if _, err := d.CommitBranch(ctx, id); err != nil {
			t.Fatalf("CommitBranch %s: %v", id, err)
		}
	}
	list, err := d.ListCommittedBranches(ctx, mid, sid)
	if err != nil {
		t.Fatalf("ListCommittedBranches after prune: %v", err)
	}
	if len(list) != MaxConversationBranches {
		t.Fatalf("expected %d committed branches after pruning, got %d", MaxConversationBranches, len(list))
	}
	// The oldest branches (br_v1, br_v2, br_prune_000..002) must be gone along with their items.
	if got, _, err := d.GetCommittedBranch(ctx, mid, sid, "br_v1"); err != nil || got != nil {
		t.Fatalf("expected br_v1 pruned, got=%+v err=%v", got, err)
	}
	if got, _, err := d.GetCommittedBranch(ctx, mid, sid, "br_prune_052"); err != nil || got == nil {
		t.Fatalf("expected newest branch br_prune_052 kept, got=%+v err=%v", got, err)
	}
}

func TestConversationBranchesItemBoundsAndLargePayloads(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	mid := wireids.MachineID("m1")
	sid := wireids.SessionID("chat-bounds")

	// Build 2,500 items including one oversized (>64KB) payload.
	items := make([]proto.Item, 2500)
	for i := range items {
		text := fmt.Sprintf("turn-%04d", i)
		if i == 0 {
			text = strings.Repeat("A", logwire.MaxItemBytes+4096)
		}
		items[i] = proto.Item{
			ID:   fmt.Sprintf("item-%04d#0", i),
			Seq:  i + 1,
			Role: "user",
			Kind: proto.KindText,
			Text: text,
		}
	}
	if _, err := d.CreatePendingBranch(ctx, ConversationBranchSnapshot{
		ID:             "br_big",
		GroupID:        "bg_big",
		MachineID:      mid,
		SessionID:      sid,
		ReplacedItemID: "item-0000#0",
		Kind:           proto.BranchKindRewind,
		Preview:        "oversized snapshot",
		SourceHistory:  "h_big",
		Items:          items,
	}); err != nil {
		t.Fatalf("CreatePendingBranch big: %v", err)
	}
	if _, err := d.CommitBranch(ctx, "br_big"); err != nil {
		t.Fatalf("CommitBranch big: %v", err)
	}
	br, stored, err := d.GetCommittedBranch(ctx, mid, sid, "br_big")
	if err != nil || br == nil {
		t.Fatalf("GetCommittedBranch big: br=%+v err=%v", br, err)
	}
	if !br.Partial || br.ItemCount != 2500 {
		t.Fatalf("expected partial=true item_count=2500, got partial=%v count=%d", br.Partial, br.ItemCount)
	}
	if len(stored) != MaxBranchSnapshotItems {
		t.Fatalf("expected %d stored items (head+tail), got %d", MaxBranchSnapshotItems, len(stored))
	}
	// Head item 0 must be bounded (complete=false) and tail item 2499 must be retained verbatim.
	if stored[0].ID != "item-0000#0" || stored[0].Stored == nil || stored[0].Stored.Complete {
		t.Fatalf("expected item-0000 bounded incomplete, got %+v", stored[0].Stored)
	}
	if stored[len(stored)-1].ID != "item-2499#0" || stored[len(stored)-1].Text != "turn-2499" {
		t.Fatalf("expected tail item-2499 preserved, got %+v", stored[len(stored)-1])
	}
}

func TestConversationBranchesDeletedWithConversation(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	mid := wireids.MachineID("m1")
	sid := wireids.SessionID("chat-del")

	if _, err := d.CreatePendingBranch(ctx, ConversationBranchSnapshot{
		ID:             "br_del",
		GroupID:        "bg_del",
		MachineID:      mid,
		SessionID:      sid,
		ReplacedItemID: "u1#0",
		Kind:           proto.BranchKindEdit,
		Items:          []proto.Item{{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "bye"}},
	}); err != nil {
		t.Fatalf("CreatePendingBranch: %v", err)
	}
	if _, err := d.CommitBranch(ctx, "br_del"); err != nil {
		t.Fatalf("CommitBranch: %v", err)
	}
	if err := d.PutConversationDeletion(ctx, string(mid), string(sid), json.RawMessage(`{"deleted_at":"2026-12-01T10:00:00Z"}`)); err != nil {
		t.Fatalf("PutConversationDeletion: %v", err)
	}
	if list, err := d.ListCommittedBranches(ctx, mid, sid); err != nil || len(list) != 0 {
		t.Fatalf("expected branches deleted with conversation, got %+v err=%v", list, err)
	}
}
