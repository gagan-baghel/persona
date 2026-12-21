//go:build !assistant_shard || assistant_supervise

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

type countingOwnerResultStore struct {
	*ownerResultDurableStore
	itemCalls atomic.Int32
}

func newCountingOwnerResultStore() *countingOwnerResultStore {
	return &countingOwnerResultStore{ownerResultDurableStore: newOwnerResultDurableStore()}
}

func (s *countingOwnerResultStore) ConversationItems(ctx context.Context, machine, sid, history string, from, through, limit int, newest bool) ([]logwire.Item, error) {
	s.itemCalls.Add(1)
	return s.ownerResultDurableStore.ConversationItems(ctx, machine, sid, history, from, through, limit, newest)
}

func appendFillerTurns(items []proto.Item, startSeq int, startTS time.Time, count int, prefix string) ([]proto.Item, int) {
	seq := startSeq
	for i := range count {
		ts := startTS.Add(time.Duration(i+1) * time.Second)
		items = append(items,
			proto.Item{ID: fmt.Sprintf("%s-u-%d", prefix, i), Seq: seq, TS: ts, Role: "user", Kind: proto.KindText, Text: fmt.Sprintf("turn %d", i), Source: &proto.MessageSource{Kind: proto.SourceSupervision, ConversationID: "conv1", TaskResultTurnID: proto.TaskResultTurnID(fmt.Sprintf("feed_turn_filler_%s_%d", prefix, i))}},
			proto.Item{ID: fmt.Sprintf("%s-a-%d", prefix, i), Seq: seq + 1, TS: ts.Add(100 * time.Millisecond), Role: "assistant", Kind: proto.KindText, Text: fmt.Sprintf("reply %d", i)},
			proto.Item{ID: fmt.Sprintf("%s-d-%d", prefix, i), Seq: seq + 2, TS: ts.Add(200 * time.Millisecond), Role: "system", Kind: "turn_duration"},
		)
		seq += 3
	}
	return items, seq
}

func makeOwnerResultWakeRound(startSeq int, ts time.Time, conv string, turnID proto.TaskResultTurnID, replyText string, extra ...proto.Item) ([]proto.Item, int) {
	seq := startSeq
	wakeID := fmt.Sprintf("wake-%d", startSeq)
	items := []proto.Item{{
		ID: wakeID, Seq: seq, TS: ts, Role: "user", Kind: proto.KindText, Text: "Review the finished investigation.",
		Source: &proto.MessageSource{
			Kind: proto.SourceSupervision, ConversationID: conv, TaskResultTurnID: turnID,
		},
	}}
	seq++
	for _, it := range extra {
		if it.Seq == 0 {
			it.Seq = seq
		}
		items = append(items, it)
		seq = max(seq+1, it.Seq+1)
	}
	items = append(items,
		proto.Item{ID: fmt.Sprintf("reply-%d", startSeq), Seq: seq, TS: ts.Add(3 * time.Second), Role: "assistant", Kind: proto.KindText, Text: replyText},
		proto.Item{ID: fmt.Sprintf("end-%d", startSeq), Seq: seq + 1, TS: ts.Add(4 * time.Second), Role: "system", Kind: "turn_duration", TurnDuration: &proto.TurnDuration{UserItemID: wakeID}},
	)
	return items, seq + 2
}

func TestOwnerResultHistoryOlderThan32TurnsDurable(t *testing.T) {
	t.Run("durable single-segment finds visible reply 45 turns earlier via targeted lookup", func(t *testing.T) {
		st := newCountingOwnerResultStore()
		s, f, todo, at := ownerDeliveryTask(t, st)
		turn, _ := s.turnOf(t.Context(), todo.ID)
		turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
		after := at.Add(time.Second)

		// Put a visible reply round at seq 1..6 (with a >4KB truncated non-supervision tool_result),
		// followed by 45 later ordinary turns (one intermediate turn outside the tail has truncated assistant text).
		items, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer,
			proto.Item{ID: "tu-read", TS: after.Add(time.Second), Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call-read", ToolName: "Read"},
			proto.Item{ID: "tr-read", TS: after.Add(2 * time.Second), Role: "user", Kind: proto.KindToolResult, ToolUseID: "call-read", Text: "truncated output preview", FullSize: 20000},
		)
		items, seq = appendFillerTurns(items, seq, after.Add(10*time.Second), 5, "mid1")
		// An unrelated intermediate turn with truncated assistant text (outside both tail and target round).
		items = append(items,
			proto.Item{ID: "mid-trunc-u", Seq: seq, TS: after.Add(20 * time.Second), Role: "user", Kind: proto.KindText, Text: "other question", Source: &proto.MessageSource{Kind: proto.SourceSupervision, ConversationID: "conv1", TaskResultTurnID: "feed_turn_filler_mid_trunc"}},
			proto.Item{ID: "mid-trunc-a", Seq: seq + 1, TS: after.Add(21 * time.Second), Role: "assistant", Kind: proto.KindText, Text: "clipped unrelated reply", FullSize: 90000},
			proto.Item{ID: "mid-trunc-d", Seq: seq + 2, TS: after.Add(22 * time.Second), Role: "system", Kind: "turn_duration"},
		)
		seq += 3
		items, seq = appendFillerTurns(items, seq, after.Add(30*time.Second), 40, "tail")
		seedDurableConversationSession(t, f, st, "server", todo.Origin, "h1", 200, 0, seq-1, items)

		st.itemCalls.Store(0)
		if _, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
		})); err != nil {
			t.Fatalf("visible reply 45 turns earlier must be found and accepted: %v", err)
		}
		assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
		// 4 tail pages + 1 targeted forward window read = 5 ConversationItems reads (not linear full-history scan).
		if got := st.itemCalls.Load(); got <= conversationAttentionScan || got > 6 {
			t.Fatalf("expected bounded targeted durable reads (%d<got<=6), got %d", conversationAttentionScan, got)
		}
	})

	t.Run("multiple historical wakes for same turn picks older visible reply when newer wake was silent", func(t *testing.T) {
		st := newCountingOwnerResultStore()
		s, f, todo, at := ownerDeliveryTask(t, st)
		turn, _ := s.turnOf(t.Context(), todo.ID)
		turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
		after := at.Add(time.Second)

		// Older wake has a visible reply; newer wake (still >32 turns old) ended silently.
		items, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer)
		silentRound, nextSeq := makeOwnerResultWakeRound(seq, after.Add(10*time.Second), todo.Origin, turnID, "silent summary",
			proto.Item{ID: "tu-fin", TS: after.Add(11 * time.Second), Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "fin-1", ToolName: "mcp__persona__supervision_finish"},
			proto.Item{ID: "tr-fin", TS: after.Add(12 * time.Second), Role: "user", Kind: proto.KindToolResult, ToolUseID: "fin-1", Text: `{"visibility":"silent"}`},
		)
		items = append(items, silentRound...)
		items, seq = appendFillerTurns(items, nextSeq, after.Add(30*time.Second), 40, "after")
		seedDurableConversationSession(t, f, st, "server", todo.Origin, "h1", 201, 0, seq-1, items)

		if _, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
		})); err != nil {
			t.Fatalf("older visible reply must still accept when a newer wake for the same turn ended silently: %v", err)
		}
		assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
	})
}

func TestOwnerResultHistoryOlderThan32TurnsLogicalRetiredSegment(t *testing.T) {
	for _, tc := range []struct {
		name          string
		relayEnvelope bool
		wakeAtSegEnd  bool
	}{
		{name: "retired frozen segment with explicit Source", relayEnvelope: false, wakeAtSegEnd: false},
		{name: "retired frozen segment with RelayMessageText provenance only", relayEnvelope: true, wakeAtSegEnd: false},
		{name: "wake is final turn of retired frozen segment followed by 40 active turns", relayEnvelope: false, wakeAtSegEnd: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hist := newCountingOwnerResultStore()

			retired := reloadSegment("seg-1", 1, "conv1-seg1", "claude", "claude", "retired")
			retired.SourceHistory = "h-seg1"
			active := reloadSegment("seg-2", 2, "conv1-seg2", "claude", "claude", "active")
			active.SourceHistory = "h-seg2"

			conv := &db.LogicalConversation{
				MachineID: "server", SessionID: "conv1", History: "logical-h2", Epoch: 2,
			}
			st := &durableLogicalTestStore{
				memLogicalStore: &memLogicalStore{
					Store: hist, convs: map[[2]string]*db.LogicalConversation{{"server", "conv1"}: conv},
				},
				hist: hist.ownerResultDurableStore,
			}
			s, f, todo, at := ownerDeliveryTask(t, st)
			turn, _ := s.turnOf(t.Context(), todo.ID)
			turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
			after := at.Add(time.Second)

			retiredItems, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer)
			if tc.relayEnvelope {
				// Simulate a runtime that persisted only RelayMessageText + ClientMsgID without echoing Source.
				src := retiredItems[0].Source
				retiredItems[0].Source = nil
				retiredItems[0].ClientMsgID = proto.SegmentOnceIDPrefix + "relay-old-1"
				retiredItems[0].Text = prompts.RelayMessageText(retiredItems[0].Text, src, "relay-old-1")
			}
			if !tc.wakeAtSegEnd {
				retiredItems, seq = appendFillerTurns(retiredItems, seq, after.Add(10*time.Second), 5, "ret")
			}
			frozenEnd := seq - 1
			retired.FrozenEnd = &frozenEnd
			active.Offset = frozenEnd
			conv.Segments = []logwire.Segment{retired, active}

			activeItems, activeSeq := appendFillerTurns(nil, 1, after.Add(time.Minute), 40, "act")
			f.setSessions("server",
				proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusIdle, Rev: 10},
				proto.Session{MachineID: "server", SessionID: "conv1-seg2", Assistant: true, Status: proto.StatusIdle, Rev: 30},
			)
			if err := hist.PutConversationPage(t.Context(), db.ConversationPage{
				MachineID: "server", SessionID: "conv1-seg1", History: "h-seg1", Revision: 10,
				FromSeq: 0, ThroughSeq: frozenEnd, Tail: true, Items: retiredItems,
			}); err != nil {
				t.Fatal(err)
			}
			if err := hist.PutConversationPage(t.Context(), db.ConversationPage{
				MachineID: "server", SessionID: "conv1-seg2", History: "h-seg2", Revision: 30,
				FromSeq: 0, ThroughSeq: activeSeq - 1, Tail: true, Items: activeItems,
			}); err != nil {
				t.Fatal(err)
			}

			if _, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
				"verdict": reviewAccepted,
			})); err != nil {
				t.Fatalf("%s: expected acceptance, got err=%v", tc.name, err)
			}
			assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
		})
	}

	t.Run("retired frozen segment durable while active segment is unsynced on live node", func(t *testing.T) {
		hist := newOwnerResultDurableStore()
		retired := reloadSegment("seg-1", 1, "conv1-seg1", "claude", "claude", "retired")
		retired.SourceHistory = "h-seg1"
		active := reloadSegment("seg-2", 2, "conv1-seg2", "claude", "claude", "active")
		active.SourceHistory = "h-seg2"
		conv := &db.LogicalConversation{
			MachineID: "server", SessionID: "conv1", History: "logical-h2", Epoch: 2,
		}
		st := &durableLogicalTestStore{
			memLogicalStore: &memLogicalStore{
				Store: hist, convs: map[[2]string]*db.LogicalConversation{{"server", "conv1"}: conv},
			},
			hist: hist,
		}
		s, f, todo, at := ownerDeliveryTask(t, st)
		turn, _ := s.turnOf(t.Context(), todo.ID)
		turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
		after := at.Add(time.Second)

		retiredItems, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer)
		retiredItems, seq = appendFillerTurns(retiredItems, seq, after.Add(10*time.Second), 5, "ret")
		frozenEnd := seq - 1
		retired.FrozenEnd = &frozenEnd
		active.Offset = frozenEnd
		conv.Segments = []logwire.Segment{retired, active}

		// Persist ONLY the retired frozen segment in durable DB; active segment lives only on the node.
		activeItems, _ := appendFillerTurns(nil, 1, after.Add(time.Minute), 40, "act-live")
		f.setSessions("server",
			proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusIdle, Rev: 10},
			proto.Session{MachineID: "server", SessionID: "conv1-seg2", Assistant: true, Status: proto.StatusIdle, Rev: 30},
		)
		if err := hist.PutConversationPage(t.Context(), db.ConversationPage{
			MachineID: "server", SessionID: "conv1-seg1", History: "h-seg1", Revision: 10,
			FromSeq: 0, ThroughSeq: frozenEnd, Tail: true, Items: retiredItems,
		}); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		sentSnap := make(map[string][]proto.Item, len(f.sentItems))
		for k, v := range f.sentItems {
			sentSnap[k] = slices.Clone(v)
		}
		f.mu.Unlock()
		f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
			var p historyParams
			_ = json.Unmarshal(raw, &p)
			if p.SessionID != "conv1-seg2" {
				return map[string]any{"items": sentSnap[p.SessionID]}, nil
			}
			end := len(activeItems)
			if p.Before != nil && *p.Before > 0 {
				for end > 0 && activeItems[end-1].Seq >= *p.Before {
					end--
				}
			}
			start := end
			seen := 0
			turns := max(p.Turns, 8)
			for start > 0 && seen < turns {
				start--
				if transcript.IsPagePrompt(activeItems[start]) {
					seen++
				}
			}
			return map[string]any{
				"history": "h-seg2", "items": activeItems[start:end], "has_more": start > 0,
			}, nil
		})

		if _, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
		})); err != nil {
			t.Fatalf("retired durable segment must be found even when active segment is live-only: %v", err)
		}
		assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
	})
}

func TestOwnerResultHistoryOlderThan32TurnsNonDurableFallbackAndEarlyStop(t *testing.T) {
	servePagedHistory := func(f *fakeHub, conv, hist string, allItems []proto.Item, partialBefore int, pageCalls *atomic.Int32) {
		f.mu.Lock()
		sentSnap := make(map[string][]proto.Item, len(f.sentItems))
		for k, v := range f.sentItems {
			sentSnap[k] = slices.Clone(v)
		}
		f.mu.Unlock()
		f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
			var p historyParams
			_ = json.Unmarshal(raw, &p)
			if p.SessionID != conv {
				return map[string]any{"items": sentSnap[p.SessionID]}, nil
			}
			if pageCalls != nil {
				pageCalls.Add(1)
			}
			end := len(allItems)
			if p.Before != nil && *p.Before > 0 {
				for end > 0 && allItems[end-1].Seq >= *p.Before {
					end--
				}
			}
			start := end
			seen := 0
			turns := max(p.Turns, 8)
			for start > 0 && seen < turns {
				start--
				if transcript.IsPagePrompt(allItems[start]) {
					seen++
				}
			}
			hasMore := start > 0
			partial := partialBefore > 0 && start < end && allItems[start].Seq <= partialBefore
			return map[string]any{
				"history": hist, "items": allItems[start:end], "has_more": hasMore, "partial": partial,
			}, nil
		})
	}

	t.Run("non-durable node fallback finds visible reply 40 turns earlier", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		turn, _ := s.turnOf(t.Context(), todo.ID)
		turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
		after := at.Add(time.Second)

		items, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer)
		items, _ = appendFillerTurns(items, seq, after.Add(10*time.Second), 40, "node")
		var calls atomic.Int32
		servePagedHistory(f, todo.Origin, "node-h1", items, 0, &calls)

		if _, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
		})); err != nil {
			t.Fatalf("non-durable fallback must find reply 40 turns earlier: %v", err)
		}
		assertOwnerResultClosed(t, s, todo.ID, assistantwire.TodoPhaseDone)
		if calls.Load() <= conversationAttentionScan {
			t.Fatalf("expected fallback to page past %d tail pages, got %d calls", conversationAttentionScan, calls.Load())
		}
	})

	t.Run("early stop avoids extra pages when turn ID is empty or history predates after", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		// All 40 turns happened 1 hour before after.
		items, _ := appendFillerTurns(nil, 1, at.Add(-time.Hour), 40, "old")
		var calls atomic.Int32
		servePagedHistory(f, todo.Origin, "node-h1", items, 0, &calls)

		replyID, supervising := s.ownerResultHistory(t.Context(), "server", todo.Origin, at, "feed_turn_missing")
		if replyID != "" || supervising {
			t.Fatalf("expected empty result for pre-after history, got replyID=%q supervising=%v", replyID, supervising)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("expected timestamp cutoff to stop after 1 page, got %d pages", got)
		}

		calls.Store(0)
		// Recent turns after 'after', but empty turn ID: must stop after page 1.
		recent, _ := appendFillerTurns(nil, 1, at.Add(time.Second), 40, "recent")
		servePagedHistory(f, todo.Origin, "node-h1", recent, 0, &calls)
		replyID, supervising = s.ownerResultHistory(t.Context(), "server", todo.Origin, at, "")
		if replyID != "" || supervising {
			t.Fatalf("expected empty result for empty turn ID, got replyID=%q supervising=%v", replyID, supervising)
		}
		if got := calls.Load(); got != 1 {
			t.Fatalf("expected empty turn ID to stop after 1 page, got %d pages", got)
		}
	})

	t.Run("non-durable external partial on older page still refuses", func(t *testing.T) {
		s, f, todo, at := ownerDeliveryTask(t, nil)
		turn, _ := s.turnOf(t.Context(), todo.ID)
		turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
		after := at.Add(time.Second)

		items, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer)
		items, _ = appendFillerTurns(items, seq, after.Add(10*time.Second), 40, "node")
		// Mark older page containing seq <= 5 as external partial: true.
		servePagedHistory(f, todo.Origin, "node-h1", items, 5, nil)

		_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
		}))
		assertOwnerResultRefused(t, s, todo.ID, err)
	})
}

func TestOwnerResultHistoryOlderThan32TurnsRefusalInvariants(t *testing.T) {
	t.Run("missing reply across 45 durable turns refuses without extra backward pages", func(t *testing.T) {
		st := newCountingOwnerResultStore()
		s, f, todo, at := ownerDeliveryTask(t, st)
		after := at.Add(time.Second)

		items, seq := appendFillerTurns(nil, 1, after, 45, "none")
		seedDurableConversationSession(t, f, st, "server", todo.Origin, "h1", 210, 0, seq-1, items)

		st.itemCalls.Store(0)
		_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
			"verdict": reviewAccepted,
		}))
		assertOwnerResultRefused(t, s, todo.ID, err)
		// Only the 4 tail pages should be read via ConversationItems; durableComplete skips Phase 2B.
		if got := st.itemCalls.Load(); got != conversationAttentionScan {
			t.Fatalf("expected exactly %d tail ConversationItems reads on complete durable miss, got %d", conversationAttentionScan, got)
		}
	})

	for _, tc := range []struct {
		name   string
		mutate func(items []proto.Item, at, after time.Time) []proto.Item
	}{
		{
			name: "other conversation wake older than 32 turns refuses",
			mutate: func(items []proto.Item, _, _ time.Time) []proto.Item {
				items[0].Source.ConversationID = "other-conv"
				return items
			},
		},
		{
			name: "truncated supervisor assistant reply older than 32 turns refuses",
			mutate: func(items []proto.Item, _, _ time.Time) []proto.Item {
				items[1].FullSize = 50000
				return items
			},
		},
		{
			name: "truncated wake text older than 32 turns refuses",
			mutate: func(items []proto.Item, _, _ time.Time) []proto.Item {
				items[0].FullSize = 50000
				return items
			},
		},
		{
			name: "truncated turn_duration older than 32 turns refuses",
			mutate: func(items []proto.Item, _, _ time.Time) []proto.Item {
				items[2].FullSize = 100
				return items
			},
		},
		{
			name: "truncated supervision_finish tool_result older than 32 turns refuses",
			mutate: func(items []proto.Item, _, after time.Time) []proto.Item {
				wake := items[0]
				reply := items[1]
				end := items[2]
				tu := proto.Item{ID: "tu-fin", Seq: 2, TS: after.Add(time.Second), Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call-fin", ToolName: "mcp__persona__supervision_finish"}
				tr := proto.Item{ID: "tr-fin", Seq: 3, TS: after.Add(2 * time.Second), Role: "user", Kind: proto.KindToolResult, ToolUseID: "call-fin", Text: `{"visibility":"silent"}`, FullSize: 9000}
				reply.Seq = 4
				end.Seq = 5
				out := []proto.Item{wake, tu, tr, reply, end}
				for _, it := range items[3:] {
					it.Seq += 2
					out = append(out, it)
				}
				return out
			},
		},
		{
			name: "silent supervision round older than 32 turns refuses",
			mutate: func(items []proto.Item, _, after time.Time) []proto.Item {
				wake := items[0]
				reply := items[1]
				end := items[2]
				tu := proto.Item{ID: "tu-fin", Seq: 2, TS: after.Add(time.Second), Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "call-fin", ToolName: "mcp__persona__supervision_finish"}
				tr := proto.Item{ID: "tr-fin", Seq: 3, TS: after.Add(2 * time.Second), Role: "user", Kind: proto.KindToolResult, ToolUseID: "call-fin", Text: `{"visibility":"silent"}`}
				reply.Seq = 4
				end.Seq = 5
				out := []proto.Item{wake, tu, tr, reply, end}
				for _, it := range items[3:] {
					it.Seq += 2
					out = append(out, it)
				}
				return out
			},
		},
		{
			name: "narration-only reply older than 32 turns refuses",
			mutate: func(items []proto.Item, _, _ time.Time) []proto.Item {
				items[1].Narration = true
				return items
			},
		},
		{
			name: "wake predating after older than 32 turns refuses",
			mutate: func(items []proto.Item, at, _ time.Time) []proto.Item {
				items[0].TS = at.Add(-time.Second)
				return items
			},
		},
		{
			name: "wrong task turn ID older than 32 turns refuses",
			mutate: func(items []proto.Item, _, _ time.Time) []proto.Item {
				items[0].Source.TaskResultTurnID = "feed_turn_00000000000000000000"
				return items
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newOwnerResultDurableStore()
			s, f, todo, at := ownerDeliveryTask(t, st)
			turn, _ := s.turnOf(t.Context(), todo.ID)
			turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
			after := at.Add(time.Second)

			items, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer)
			items, _ = appendFillerTurns(items, seq, after.Add(10*time.Second), 40, "tail")
			items = tc.mutate(items, at, after)
			lastSeq := items[len(items)-1].Seq
			seedDurableConversationSession(t, f, st, "server", todo.Origin, "h1", 220, 0, lastSeq, items)

			_, err := s.runTool(t.Context(), "server", todo.Origin, "task_review", reviewRaw(t, todo.ID, map[string]any{
				"verdict": reviewAccepted,
			}))
			assertOwnerResultRefused(t, s, todo.ID, err)
		})
	}

	t.Run("real coverage gap in retired segment refuses even when active tail is clean", func(t *testing.T) {
		hist := newOwnerResultDurableStore()
		retired := reloadSegment("seg-1", 1, "conv1-seg1", "claude", "claude", "retired")
		retired.SourceHistory = "h-seg1"
		active := reloadSegment("seg-2", 2, "conv1-seg2", "claude", "claude", "active")
		active.SourceHistory = "h-seg2"
		conv := &db.LogicalConversation{
			MachineID: "server", SessionID: "conv1", History: "logical-h2", Epoch: 2,
		}
		st := &durableLogicalTestStore{
			memLogicalStore: &memLogicalStore{
				Store: hist, convs: map[[2]string]*db.LogicalConversation{{"server", "conv1"}: conv},
			},
			hist: hist,
		}
		s, f, todo, at := ownerDeliveryTask(t, st)
		turn, _ := s.turnOf(t.Context(), todo.ID)
		turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
		after := at.Add(time.Second)

		// Put wake at seq 5..7 inside retired segment, but seed coverage ONLY for [3, frozenEnd] (gap in [0, 3]).
		retiredItems, seq := makeOwnerResultWakeRound(5, after, todo.Origin, turnID, investigationAnswer)
		retiredItems, seq = appendFillerTurns(retiredItems, seq, after.Add(10*time.Second), 8, "ret")
		frozenEnd := seq - 1
		retired.FrozenEnd = &frozenEnd
		active.Offset = frozenEnd
		conv.Segments = []logwire.Segment{retired, active}

		activeItems, activeSeq := appendFillerTurns(nil, 1, after.Add(time.Minute), 40, "act")
		f.setSessions("server",
			proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusIdle, Rev: 10},
			proto.Session{MachineID: "server", SessionID: "conv1-seg2", Assistant: true, Status: proto.StatusIdle, Rev: 30},
		)
		if err := hist.PutConversationPage(t.Context(), db.ConversationPage{
			MachineID: "server", SessionID: "conv1-seg1", History: "h-seg1", Revision: 10,
			FromSeq: 3, ThroughSeq: frozenEnd, Tail: true, Items: retiredItems,
		}); err != nil {
			t.Fatal(err)
		}
		if err := hist.PutConversationPage(t.Context(), db.ConversationPage{
			MachineID: "server", SessionID: "conv1-seg2", History: "h-seg2", Revision: 30,
			FromSeq: 0, ThroughSeq: activeSeq - 1, Tail: true, Items: activeItems,
		}); err != nil {
			t.Fatal(err)
		}

		delivery, err := s.checkOwnerResultBeforeAccept(t.Context(), todo.Origin, todoNow(s, todo.ID), conclusionInput{})
		if delivery != nil || !errors.Is(err, errOwnerResultNeedsReview) {
			t.Fatalf("coverage gap in retired segment must refuse: delivery=%+v err=%v", delivery, err)
		}
	})

	t.Run("offline machine refuses even when durable history holds historical visible reply", func(t *testing.T) {
		st := newOwnerResultDurableStore()
		s, f, todo, at := ownerDeliveryTask(t, st)
		turn, _ := s.turnOf(t.Context(), todo.ID)
		turnID := proto.TaskResultTurnID(receiptID(todo.ID, turn))
		after := at.Add(time.Second)

		items, seq := makeOwnerResultWakeRound(1, after, todo.Origin, turnID, investigationAnswer)
		items, seq = appendFillerTurns(items, seq, after.Add(10*time.Second), 40, "tail")
		seedDurableConversationSession(t, f, st, "server", todo.Origin, "h1", 230, 0, seq-1, items)
		f.mu.Lock()
		if f.down == nil {
			f.down = map[string]bool{}
		}
		f.down["server"] = true
		f.mu.Unlock()

		delivery, err := s.checkOwnerResultBeforeAccept(t.Context(), todo.Origin, todoNow(s, todo.ID), conclusionInput{})
		if delivery != nil || !errors.Is(err, errOwnerResultNeedsReview) {
			t.Fatalf("offline machine must refuse: delivery=%+v err=%v", delivery, err)
		}
	})
}
