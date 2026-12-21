package assistant

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Regression for #18751 (1): forward after_seq catch-up with turns (as used by
// WS sendBacklog) must keep from_seq == after_seq even when non-item lines
// (such as queue-operation or compact_boundary) precede the first returned item.
func TestLogicalHistoryAfterSeqWithTurnsPreservesCursorAcrossNonItemRecords(t *testing.T) {
	t.Run("single_segment_non_item_gap", func(t *testing.T) {
		s, f, d, _ := historyFixture(t, func(string, ...any) {})
		ctx := t.Context()
		if err := d.AdoptConversation(ctx, "server", "side-chat", "one", "claude", "h1"); err != nil {
			t.Fatal(err)
		}
		c, err := d.LogicalConversation(ctx, "server", "side-chat")
		if err != nil || c == nil {
			t.Fatalf("load logical conversation: %+v %v", c, err)
		}
		// Lines 11..16 are non-item records (queue-operation / compact_boundary);
		// the next visible item appears at seq 17 (= after_seq + 7).
		f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
			var p historyParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			if p.After != nil {
				if *p.After != 10 {
					t.Fatalf("unexpected after_seq=%d", *p.After)
				}
				return map[string]any{
					"history":    "h1",
					"from_seq":   10,
					"to_seq":     18,
					"has_more":   false,
					"more_after": false,
					"items": []proto.Item{
						{ID: "u17#0", Seq: 17, Role: "user", Kind: proto.KindText, Text: "after non-item lines"},
						{ID: "a18#0", Seq: 18, Role: "assistant", Kind: proto.KindText, Text: "reply"},
					},
				}, nil
			}
			// Backward turns page returns the latest 2 turns starting at seq 17.
			return map[string]any{
				"history":  "h1",
				"from_seq": 16,
				"to_seq":   18,
				"has_more": true,
				"items": []proto.Item{
					{ID: "u17#0", Seq: 17, Role: "user", Kind: proto.KindText, Text: "after non-item lines"},
					{ID: "a18#0", Seq: 18, Role: "assistant", Kind: proto.KindText, Text: "reply"},
				},
			}, nil
		})

		after := 10
		page, err := s.logicalHistory().Page(ctx, d, c, historyParams{After: &after, Turns: 2, LazyImages: true})
		if err != nil {
			t.Fatalf("forward catch-up failed: %v", err)
		}
		if page.FromSeq == nil || *page.FromSeq != 10 {
			t.Fatalf("forward after_seq=10 with turns=2 fabricated from_seq=%v, want 10", page.FromSeq)
		}
		if page.ToSeq == nil || *page.ToSeq != 18 || page.Partial || page.MoreAfter {
			t.Fatalf("unexpected forward page metadata: %+v", page)
		}
		if len(page.Items) != 2 || page.Items[0].Seq != 17 || page.Items[1].Seq != 18 {
			t.Fatalf("unexpected forward items: %+v", page.Items)
		}

		// Non-strict newest pages omit from_seq while preserving has_more=true; strict reads retain from_seq=16.
		back, err := s.logicalHistory().Page(ctx, d, c, historyParams{Turns: 2, LazyImages: true})
		if err != nil {
			t.Fatalf("backward turns page failed: %v", err)
		}
		if back.FromSeq != nil || back.ToSeq == nil || *back.ToSeq != 18 || back.HasMore == nil || !*back.HasMore || back.Partial {
			t.Fatalf("backward turns page should omit from_seq and report has_more=true: %+v", back)
		}
		strictBack, err := s.logicalHistory().Page(ctx, d, c, historyParams{Turns: 2, LazyImages: true, Strict: true})
		if err != nil {
			t.Fatalf("strict backward turns page failed: %v", err)
		}
		if strictBack.FromSeq == nil || *strictBack.FromSeq != 16 || strictBack.HasMore == nil || !*strictBack.HasMore {
			t.Fatalf("strict backward turns page should report from_seq=16 with has_more=true: %+v", strictBack)
		}
	})

	t.Run("multi_segment_forward_ignores_turns_cutoff", func(t *testing.T) {
		s, _, d, _ := logicalPair(t, "pi")
		ctx := t.Context()
		// Segment 1 (offset 0, frozen at 6) has two turns after seq 1; segment 2 (offset 6) has newer items.
		first := []proto.Item{
			{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "old"},
			{ID: "u3#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "a4#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "reply 1"},
			{ID: "u5#0", Seq: 5, Role: "user", Kind: proto.KindText, Text: "turn 2"},
			{ID: "a6#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "reply 2"},
		}
		second := []proto.Item{
			{ID: "u4#0", Seq: 4, Role: "user", Kind: proto.KindText, Text: "segment 2 turn"},
			{ID: "a5#0", Seq: 5, Role: "assistant", Kind: proto.KindText, Text: "segment 2 reply"},
		}
		for _, p := range []db.ConversationPage{
			{MachineID: "server", SessionID: "side-chat", History: "h1", Revision: 100, ThroughSeq: 6, Tail: true, Items: first},
			{MachineID: "server", SessionID: "target-chat", History: "h2", Revision: 100, ThroughSeq: 5, Tail: true, Items: second},
		} {
			if err := d.PutConversationPage(ctx, p); err != nil {
				t.Fatal(err)
			}
		}
		c := activatePair(t, d)
		// seq 2 is a non-item line in segment 1; after_seq=1 + turns=2 must keep from_seq=1 and include segment 2.
		after := 1
		page, err := s.logicalHistory().Page(ctx, d, c, historyParams{After: &after, Turns: 2, LazyImages: true})
		if err != nil {
			t.Fatalf("multi-segment forward catch-up failed: %v", err)
		}
		if page.FromSeq == nil || *page.FromSeq != 1 {
			t.Fatalf("got from_seq=%v, want 1", page.FromSeq)
		}
		if page.ToSeq == nil || *page.ToSeq != 11 || page.MoreAfter || page.Partial {
			t.Fatalf("unexpected multi-segment span: %+v", page)
		}
		if len(page.Items) != 6 || page.Items[0].Seq != 3 || page.Items[5].Seq != 11 {
			t.Fatalf("forward catch-up missed items across segments: %+v", page.Items)
		}
	})
}

// Regression for #18751 (2): historyPage must slice rows to the final turns window
// before evaluating payloadIncomplete or lazy-image completeness so older
// incomplete images do not permanently poison the latest complete turns.
func TestDurableHistoryTurnsSliceChecksIncompleteOnlyInFinalWindow(t *testing.T) {
	s, _, database, rt := historyFixture(t)
	ctx := t.Context()

	items := []proto.Item{
		// Earlier turn (outside latest 2 turns): lazy image (complete=false) and clipped text (complete=false).
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "old question with photo"},
		{ID: "u1#1", Seq: 1, Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png", Lazy: true}},
		{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "clipped old answer", FullSize: 100000},
		// Latest 2 turns: completely stored text items.
		{ID: "u2#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "recent question one"},
		{ID: "a2#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "recent answer one"},
		{ID: "u3#0", Seq: 5, Role: "user", Kind: proto.KindText, Text: "recent question two"},
		{ID: "a3#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "recent answer two"},
	}
	if err := database.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "main-chat", History: "h1", Revision: 100,
		FromSeq: 0, ThroughSeq: 6, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	rt.mu.Lock()
	rt.offline = true
	readsBefore := rt.reads
	rt.mu.Unlock()

	// Latest 2 turns are complete: partial must be false even with an older incomplete image in the 2000-row scan.
	page := readHistory(t, s, "main-chat", map[string]any{"turns": 2, "fold_work": true, "lazy_images": true})
	if page.Partial {
		t.Fatalf("latest complete 2 turns mislabeled partial=true due to earlier lazy image: %+v", page)
	}
	if len(page.Items) != 4 || page.Items[0].ID != "u2#0" || page.Items[3].ID != "a3#0" || page.HasMore == nil || !*page.HasMore {
		t.Fatalf("unexpected 2-turn window: %+v", page)
	}

	// Non-lazy image request on the same complete 2-turn tail must also hit DB without being rejected by earlier lazy image.
	nonLazy := readHistory(t, s, "main-chat", map[string]any{"turns": 2, "lazy_images": false})
	if nonLazy.Partial || len(nonLazy.Items) != 4 {
		t.Fatalf("non-lazy 2-turn window failed DB hit or mislabeled partial: %+v", nonLazy)
	}

	// Including turn 1 keeps complete coverage and marks its incomplete image and text individually.
	allThree := readHistory(t, s, "main-chat", map[string]any{"turns": 3, "fold_work": true, "lazy_images": true})
	if allThree.Partial || len(allThree.Items) != 7 || allThree.Items[1].Stored == nil || allThree.Items[1].Stored.Complete || allThree.Items[2].Stored == nil || allThree.Items[2].Stored.Complete {
		t.Fatalf("complete coverage must preserve per-item incompleteness: %+v", allThree)
	}

	// An incomplete item inside the latest 2 turns must not make the page partial.
	itemsWithRecentLazy := append(slices.Clone(items),
		proto.Item{ID: "u4#0", Seq: 7, Role: "user", Kind: proto.KindText, Text: "recent question with photo"},
		proto.Item{ID: "u4#1", Seq: 7, Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png", Lazy: true}},
		proto.Item{ID: "a4#0", Seq: 8, Role: "assistant", Kind: proto.KindText, Text: "saw recent photo"},
	)
	if err := database.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "lead-chat", History: "h1", Revision: 100,
		FromSeq: 0, ThroughSeq: 8, Tail: true, Items: itemsWithRecentLazy,
	}); err != nil {
		t.Fatal(err)
	}
	recentIncomplete := readHistory(t, s, "lead-chat", map[string]any{"turns": 2, "fold_work": true, "lazy_images": true})
	if recentIncomplete.Partial || len(recentIncomplete.Items) != 5 || recentIncomplete.Items[0].ID != "u3#0" || recentIncomplete.Items[3].Stored == nil || recentIncomplete.Items[3].Stored.Complete {
		t.Fatalf("latest 2 turns must retain complete coverage and the incomplete image: %+v", recentIncomplete)
	}

	// Coverage gap ([2, 6] without [0, 2]) must still report partial=true even when returned items are complete.
	if err := database.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "side-chat", History: "h1", Revision: 100,
		FromSeq: 2, ThroughSeq: 6, Tail: true, Items: items[3:],
	}); err != nil {
		t.Fatal(err)
	}
	gapPage := readHistory(t, s, "side-chat", map[string]any{"turns": 2, "fold_work": true, "lazy_images": true})
	if !gapPage.Partial || len(gapPage.Items) != 4 {
		t.Fatalf("coverage gap must still report partial=true: %+v", gapPage)
	}

	rt.mu.Lock()
	readsAfter := rt.reads
	rt.mu.Unlock()
	if readsAfter != readsBefore {
		t.Fatalf("covered DB reads unexpectedly hit runtime: %d -> %d", readsBefore, readsAfter)
	}
}

// Regression for #18751 (3): multi-segment logical conversations with ?strict=1
// must preserve strict_read: true when every queried segment acknowledges strict_read,
// and omit it whenever any queried segment does not acknowledge strict_read.
func TestLogicalHistoryStrictReadPreservesAckAcrossSegments(t *testing.T) {
	for _, tc := range []struct {
		name    string
		strict  bool
		seg1Ack bool
		seg2Ack bool
		wantAck bool
	}{
		{name: "all_segments_strict_ack", strict: true, seg1Ack: true, seg2Ack: true, wantAck: true},
		{name: "one_segment_missing_strict_ack", strict: true, seg1Ack: true, seg2Ack: false, wantAck: false},
		{name: "non_strict_request_does_not_emit_ack", strict: false, seg1Ack: true, seg2Ack: true, wantAck: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, d, _ := logicalPair(t, "pi")
			c := activatePair(t, d)
			ctx := t.Context()

			var seen []string
			f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
				var p historyParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if p.Strict != tc.strict {
					t.Fatalf("segment %s received strict_read=%v, want %v", p.SessionID, p.Strict, tc.strict)
				}
				seen = append(seen, p.SessionID)
				if p.SessionID == "side-chat" {
					return map[string]any{
						"history":     "h1",
						"from_seq":    0,
						"to_seq":      6,
						"has_more":    false,
						"strict_read": tc.seg1Ack,
						"items": []proto.Item{
							{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "seg1 q"},
							{ID: "a1#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "seg1 a"},
						},
					}, nil
				}
				return map[string]any{
					"history":     "h2",
					"from_seq":    0,
					"to_seq":      2,
					"has_more":    false,
					"strict_read": tc.seg2Ack,
					"items": []proto.Item{
						{ID: "u2#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "seg2 q"},
						{ID: "a2#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "seg2 a"},
					},
				}, nil
			})

			reqRaw, _ := json.Marshal(map[string]any{
				"session_id":  c.SessionID,
				"limit":       100,
				"strict_read": tc.strict,
			})
			raw, handled, err := s.logicalCall(ctx, "server", DeviceSessionItems, reqRaw)
			if !handled || err != nil {
				t.Fatalf("logicalCall strict=%v failed: handled=%v err=%v", tc.strict, handled, err)
			}
			var page historyPage
			if err := json.Unmarshal(raw, &page); err != nil {
				t.Fatalf("unmarshal page: %v (%s)", err, raw)
			}
			if len(seen) != 2 {
				t.Fatalf("expected both segments queried, got %v", seen)
			}
			if page.StrictRead != tc.wantAck {
				t.Fatalf("StrictRead=%v, want %v (raw=%s)", page.StrictRead, tc.wantAck, raw)
			}
			if tc.wantAck && !strings.Contains(string(raw), `"strict_read":true`) {
				t.Fatalf("serialized page missing strict_read:true: %s", raw)
			}
			if !tc.wantAck && strings.Contains(string(raw), `"strict_read":true`) {
				t.Fatalf("serialized page unexpectedly emitted strict_read:true: %s", raw)
			}
			if len(page.Items) != 4 || page.Items[0].ID != "u1#0" || page.Items[2].ID != "segment:two:u2#0" {
				t.Fatalf("unexpected combined items: %+v", page.Items)
			}
		})
	}
}

// Regression for #18751 (4): user_inputs=1 is served directly from durable
// conversation_items when coverage is complete, fresh, and semantically safe,
// and falls back cleanly to the node otherwise.
func TestDurableHistoryUserInputsServedFromDBWhenFreshAndComplete(t *testing.T) {
	s, f, database, _ := historyFixture(t)
	ctx := t.Context()

	items := []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "First question"},
		{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "**First** answer"},
		{ID: "auto#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Patrol prompt", Source: &proto.MessageSource{Kind: proto.SourcePatrol}},
		{ID: "auto-a#0", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "Patrol reply"},
		// Lazy user image: complete=false in DB only because Image.Data is empty, metadata is intact.
		{ID: "u2#0", Seq: 5, Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png", Lazy: true}},
		// Oversized tool_result truncated in DB: does not affect user input index.
		{ID: "tr#0", Seq: 6, Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: strings.Repeat("x", logwire.MaxItemBytes+100)},
		{ID: "a2#0", Seq: 7, Role: "assistant", Kind: proto.KindText, Text: "Saw the photo."},
	}
	if err := database.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "main-chat", History: "h1", Revision: 100,
		FromSeq: 0, ThroughSeq: 7, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}

	nodeCalls := 0
	f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
		nodeCalls++
		var p historyParams
		_ = json.Unmarshal(raw, &p)
		if p.MetaOnly {
			var compact transcript.CompactInputIndex
			compact.Add(items)
			return compact.Index("h-node"), nil
		}
		positions := transcript.UserInputPositions(items)
		return proto.UserInputIndex{Total: len(positions), Inputs: positions, History: "h-node"}, nil
	})

	// 1. Fresh + complete DB serves meta_only=1 without touching the node.
	var compactIdx proto.UserInputIndex
	if err := s.call(ctx, "server", DeviceSessionItems, map[string]any{
		"session_id": "main-chat", "user_inputs": true, "meta_only": true,
	}, &compactIdx); err != nil {
		t.Fatalf("meta_only user_inputs from DB failed: %v", err)
	}
	wantCompact := []proto.UserInputPosition{{ID: "u1#0", Seq: 1}, {ID: "u2#0", Seq: 5}}
	if nodeCalls != 0 || compactIdx.History != "h1" || compactIdx.Total != 2 || !slices.EqualFunc(compactIdx.Inputs, wantCompact, proto.UserInputPosition.Equal) {
		t.Fatalf("meta_only DB hit mismatch: nodeCalls=%d idx=%+v", nodeCalls, compactIdx)
	}

	// 2. Fresh + complete DB serves full user_inputs (with excerpts) without touching the node.
	var fullIdx proto.UserInputIndex
	if err := s.call(ctx, "server", DeviceSessionItems, map[string]any{
		"session_id": "main-chat", "user_inputs": true,
	}, &fullIdx); err != nil {
		t.Fatalf("full user_inputs from DB failed: %v", err)
	}
	wantFull := []proto.UserInputPosition{
		{ID: "u1#0", Seq: 1, Preview: "First question", Answer: "First answer"},
		{ID: "u2#0", Seq: 5, Attachments: 1, Answer: "Saw the photo."},
	}
	if nodeCalls != 0 || fullIdx.History != "h1" || fullIdx.Total != 2 || !slices.EqualFunc(fullIdx.Inputs, wantFull, proto.UserInputPosition.Equal) {
		t.Fatalf("full DB hit mismatch: nodeCalls=%d idx=%+v want=%+v", nodeCalls, fullIdx, wantFull)
	}

	// 3. Stale revision falls back to node.
	f.setSessions("server", proto.Session{SessionID: "main-chat", Assistant: true, Rev: 101})
	var staleIdx proto.UserInputIndex
	if err := s.call(ctx, "server", DeviceSessionItems, map[string]any{
		"session_id": "main-chat", "user_inputs": true, "meta_only": true,
	}, &staleIdx); err != nil {
		t.Fatalf("stale fallback failed: %v", err)
	}
	if nodeCalls != 1 || staleIdx.History != "h-node" {
		t.Fatalf("stale revision must fall back to node: nodeCalls=%d idx=%+v", nodeCalls, staleIdx)
	}

	// 4. Truncated assistant text: meta_only=1 still hits DB, full user_inputs falls back to node.
	f.setSessions("server", proto.Session{SessionID: "lead-chat", Assistant: true, Rev: 100})
	clippedAssistant := []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Question"},
		{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "truncated", FullSize: 90000},
	}
	if err := database.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "lead-chat", History: "h1", Revision: 100,
		FromSeq: 0, ThroughSeq: 2, Tail: true, Items: clippedAssistant,
	}); err != nil {
		t.Fatal(err)
	}
	var metaClipped proto.UserInputIndex
	if err := s.call(ctx, "server", DeviceSessionItems, map[string]any{
		"session_id": "lead-chat", "user_inputs": true, "meta_only": true,
	}, &metaClipped); err != nil {
		t.Fatalf("meta_only with clipped assistant failed: %v", err)
	}
	if nodeCalls != 1 || metaClipped.History != "h1" || metaClipped.Total != 1 {
		t.Fatalf("meta_only should hit DB despite clipped assistant: nodeCalls=%d idx=%+v", nodeCalls, metaClipped)
	}
	var fullClipped proto.UserInputIndex
	if err := s.call(ctx, "server", DeviceSessionItems, map[string]any{
		"session_id": "lead-chat", "user_inputs": true,
	}, &fullClipped); err != nil {
		t.Fatalf("full with clipped assistant fallback failed: %v", err)
	}
	if nodeCalls != 2 || fullClipped.History != "h-node" {
		t.Fatalf("full user_inputs with clipped assistant must fall back to node: nodeCalls=%d idx=%+v", nodeCalls, fullClipped)
	}

	// 5. Truncated user text: even meta_only=1 must fall back to node.
	f.setSessions("server", proto.Session{SessionID: "side-chat", Assistant: true, Rev: 100})
	clippedUser := []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "truncated user", FullSize: 90000},
	}
	if err := database.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "side-chat", History: "h1", Revision: 100,
		FromSeq: 0, ThroughSeq: 1, Tail: true, Items: clippedUser,
	}); err != nil {
		t.Fatal(err)
	}
	var metaClippedUser proto.UserInputIndex
	if err := s.call(ctx, "server", DeviceSessionItems, map[string]any{
		"session_id": "side-chat", "user_inputs": true, "meta_only": true,
	}, &metaClippedUser); err != nil {
		t.Fatalf("clipped user fallback failed: %v", err)
	}
	if nodeCalls != 3 || metaClippedUser.History != "h-node" {
		t.Fatalf("truncated user text must fall back to node: nodeCalls=%d idx=%+v", nodeCalls, metaClippedUser)
	}
}

func TestLogicalUserInputsServedFromDBAcrossFrozenAndActiveSegments(t *testing.T) {
	s, f, d, _ := logicalPair(t, "pi")
	ctx := t.Context()

	first := []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Seg 1 question"},
		{ID: "a1#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "Seg 1 visible reply"},
		{ID: "late#0", Seq: 7, Role: "user", Kind: proto.KindText, Text: "Private retired input"},
	}
	second := []proto.Item{
		{ID: "u2#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Seg 2 question"},
		{ID: "a2#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Seg 2 reply"},
	}
	for _, p := range []db.ConversationPage{
		{MachineID: "server", SessionID: "side-chat", History: "h1", Revision: 100, FromSeq: 0, ThroughSeq: 7, Tail: true, Items: first},
		{MachineID: "server", SessionID: "target-chat", History: "h2", Revision: 100, FromSeq: 0, ThroughSeq: 2, Tail: true, Items: second},
	} {
		if err := d.PutConversationPage(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	c := activatePair(t, d)

	nodeCalls := 0
	f.answerNode(DeviceSessionItems, func(_ string, _ json.RawMessage) (any, error) {
		nodeCalls++
		return nil, nil
	})

	raw, handled, err := s.logicalCall(ctx, "server", DeviceSessionItems, json.RawMessage(`{"session_id":"side-chat","user_inputs":true,"meta_only":true}`))
	if !handled || err != nil {
		t.Fatalf("logical meta_only user_inputs from DB failed: handled=%v err=%v", handled, err)
	}
	var idx proto.UserInputIndex
	if err := json.Unmarshal(raw, &idx); err != nil {
		t.Fatalf("unmarshal: %v (%s)", err, raw)
	}
	want := []proto.UserInputPosition{
		{ID: "u1#0", Seq: 1},
		{ID: "segment:two:u2#0", Seq: 7},
	}
	if nodeCalls != 0 || idx.Total != 2 || idx.History != c.History || !slices.EqualFunc(idx.Inputs, want, proto.UserInputPosition.Equal) {
		t.Fatalf("logical DB user_inputs mismatch: nodeCalls=%d idx=%+v want=%+v", nodeCalls, idx, want)
	}
}
