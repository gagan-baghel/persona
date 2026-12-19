package views

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestInlineTurnRegistersWithoutAnAppAndReadsFullText(t *testing.T) {
	connection := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if connection == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, connection, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	f := newNodeHubL5()
	conversation := "unwatched-" + randomHex(8)
	f.setSessions("server", proto.Session{SessionID: conversation, Assistant: true}, proto.Session{SessionID: "ordinary"})
	f.setItems(proto.Item{ID: "long#0", Role: "assistant", Kind: proto.KindText, Text: "A long conclusion before the card", FullSize: 100000})
	h := inlineFullHub{nodeHostL5: &nodeHostL5{nodeHubL5: f, store: database}, full: proto.Item{ID: "long#0", Role: "assistant", Kind: proto.KindText, Text: "Conclusion\n```persona-view\n{\"fallback\":\"Finished\",\"sections\":[]}\n```\n"}}
	s := New(h)
	ref := assistantwire.SessionRef{MachineID: "server", SessionID: conversation}
	s.RegisterInlineTurn(ctx, assistantwire.SessionRef{MachineID: "server", SessionID: "ordinary"})
	keys, err := database.AssistantViewBlockKeys(ctx, "ordinary")
	if err != nil || len(keys) != 0 {
		t.Fatalf("ordinary turn keys %v %v", keys, err)
	}
	s.RegisterInlineTurn(ctx, ref)
	keys, err = database.AssistantViewBlockKeys(ctx, conversation)
	if err != nil || len(keys) != 1 || keys[0] != "long#0/0" {
		t.Fatalf("full reply keys %v %v", keys, err)
	}
}

func TestInlineViewPageRepairsWithoutRecordingErrors(t *testing.T) {
	f := newNodeHubL5()
	st := newMemInlineViewStore()
	s := newNodeComponentL5(t, f, st)
	const sid = "history-with-invalid-view"
	f.setSessions("server", proto.Session{SessionID: sid, Assistant: true, Status: proto.StatusDone})
	full := proto.Item{
		ID: "reply#0", Role: "assistant", Kind: proto.KindText,
		Text: "```persona-view\ninvalid JSON\n```\n\n" + antigravityInlineCard,
	}
	f.answerNode("session.item", func(string, json.RawMessage) (any, error) { return full, nil })
	preview := full
	preview.FullSize = len(full.Text)
	preview.Text = ""
	p := assistantwire.SessionItems{MachineID: "server", SessionID: sid, Items: []proto.Item{preview}}
	s.RepairInlineViewPage(t.Context(), p)
	if got, _ := st.AssistantViewBlockKeys(t.Context(), sid); !slices.Equal(got, []string{"reply#0/1"}) {
		t.Fatalf("registered keys = %v, want the valid block at index 1", got)
	}
	if st.errorWrites != 0 {
		t.Fatalf("history repair wrote view errors %d times", st.errorWrites)
	}
	s.RegisterInlineViews(t.Context(), p)
	if got := st.pendingViewErrorItems(sid, "server"); !slices.Equal(got, []string{"reply#0"}) {
		t.Fatalf("live scan must still report the invalid full-text block: %v", got)
	}
}

func TestInlineViewPageSkipsKnownKeysAndRegistersMissingBlocks(t *testing.T) {
	f := newNodeHubL5()
	st := newMemInlineViewStore()
	s := newNodeComponentL5(t, f, st)
	const sid = "history-with-known-view"
	f.setSessions("server", proto.Session{SessionID: sid, Assistant: true, Status: proto.StatusInterrupted})
	p := assistantwire.SessionItems{MachineID: "server", SessionID: sid, Items: []proto.Item{{
		ID: "reply#0", Role: "assistant", Kind: proto.KindText, Text: antigravityInlineCard,
	}}}
	s.RepairInlineViewPage(t.Context(), p)
	p.Items[0].Text += "\n\n" + antigravityInlineCard
	s.RepairInlineViewPage(t.Context(), p)
	s.RepairInlineViewPage(t.Context(), p)
	want := []string{"reply#0/0", "reply#0/1"}
	if !slices.Equal(st.registrationAttempts, want) {
		t.Fatalf("registration attempts = %v, want %v", st.registrationAttempts, want)
	}
}

func TestInlineViewsNewestFirstAndSkipsRescannedFullText(t *testing.T) {
	ctx := context.Background()
	f := newNodeHubL5()
	st := newMemInlineViewStore()
	s := newNodeComponentL5(t, f, st)
	conversation := "inline-newest-first-full-cache"
	f.setSessions("server", proto.Session{SessionID: conversation, Assistant: true, Status: proto.StatusDone})
	ref := assistantwire.SessionRef{MachineID: "server", SessionID: conversation}

	card := "Conclusion\n```persona-view\n{\"fallback\":\"Finished\",\"sections\":[{\"items\":[{\"type\":\"button\",\"title\":\"OK\",\"action\":{\"id\":\"ok\",\"reply\":\"OK\"}}]}]}\n```\n"
	t0 := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Second)

	var mu sync.Mutex
	var transcript []proto.Item
	var fetched []string
	fullItems := map[string]proto.Item{
		"olderLong#0":       {ID: "olderLong#0", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0, Text: card},
		"essayLong#0":       {ID: "essayLong#0", Seq: 4, Role: "assistant", Kind: proto.KindText, TS: t0.Add(time.Minute), Text: "A long plain-text report without any card."},
		"newerLong#0":       {ID: "newerLong#0", Seq: 6, Role: "assistant", Kind: proto.KindText, TS: t0.Add(2 * time.Minute), Text: card},
		"olderLong@final#1": {ID: "olderLong@final#1", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0, Text: card},
		"retryLong#0":       {ID: "retryLong#0", Seq: 8, Role: "assistant", Kind: proto.KindText, TS: t0.Add(3 * time.Minute), Text: card},
	}
	failFetch := map[string]bool{"olderLong#0": true}
	setTranscript := func(items ...proto.Item) {
		mu.Lock()
		transcript = slices.Clone(items)
		mu.Unlock()
	}
	takeFetched := func() []string {
		mu.Lock()
		out := slices.Clone(fetched)
		fetched = nil
		mu.Unlock()
		return out
	}

	f.answerNode(assistantwire.DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
		var p struct {
			Turns int `json:"turns"`
		}
		_ = json.Unmarshal(raw, &p)
		mu.Lock()
		items := runtimePageTurns(transcript, p.Turns)
		mu.Unlock()
		return map[string]any{"items": items}, nil
	})
	f.answerNode("session.item", func(_ string, raw json.RawMessage) (any, error) {
		var p struct {
			ItemID string `json:"item_id"`
		}
		_ = json.Unmarshal(raw, &p)
		mu.Lock()
		fetched = append(fetched, p.ItemID)
		fail := failFetch[p.ItemID]
		item, ok := fullItems[p.ItemID]
		mu.Unlock()
		if fail {
			return nil, errors.New("slow node fetch failed")
		}
		if !ok {
			return nil, errors.New("item not found")
		}
		return item, nil
	})

	// Scan 1: newest-first fetches newerLong#0 before olderLong#0. Even though olderLong#0 fails, newerLong#0
	// is already registered and broadcast.
	u1 := proto.Item{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, TS: t0.Add(-time.Second), Text: "first"}
	olderTrunc := proto.Item{ID: "olderLong#0", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0, Text: "cut", FullSize: 100000}
	u2 := proto.Item{ID: "u2#0", Seq: 5, Role: "user", Kind: proto.KindText, TS: t0.Add(2*time.Minute - time.Second), Text: "second"}
	newerTrunc := proto.Item{ID: "newerLong#0", Seq: 6, Role: "assistant", Kind: proto.KindText, TS: t0.Add(2 * time.Minute), Text: "cut", FullSize: 100000}
	setTranscript(u1, olderTrunc, u2, newerTrunc)

	s.RegisterInlineTurn(ctx, ref)

	if got := takeFetched(); !slices.Equal(got, []string{"newerLong#0", "olderLong#0"}) {
		t.Fatalf("Scan 1 session.item order=%v, want [newerLong#0 olderLong#0]", got)
	}
	keys, err := st.AssistantViewBlockKeys(ctx, conversation)
	if err != nil || !slices.Equal(keys, []string{"newerLong#0/0"}) {
		t.Fatalf("Scan 1 keys=%v err=%v", keys, err)
	}

	// Scan 2: olderLong#0 recovers and a 0-card long essay is added in between.
	// newerLong#0 is already cached and must NOT be re-fetched; essayLong#0 and olderLong#0 are fetched newest-first.
	mu.Lock()
	delete(failFetch, "olderLong#0")
	mu.Unlock()
	uEssay := proto.Item{ID: "uEssay#0", Seq: 3, Role: "user", Kind: proto.KindText, TS: t0.Add(59 * time.Second), Text: "report"}
	essayTrunc := proto.Item{ID: "essayLong#0", Seq: 4, Role: "assistant", Kind: proto.KindText, TS: t0.Add(time.Minute), Text: "cut essay", FullSize: 100000}
	setTranscript(u1, olderTrunc, uEssay, essayTrunc, u2, newerTrunc)

	s.RegisterInlineTurn(ctx, ref)

	if got := takeFetched(); !slices.Equal(got, []string{"essayLong#0", "olderLong#0"}) {
		t.Fatalf("Scan 2 session.item calls=%v, want [essayLong#0 olderLong#0]", got)
	}
	keys, err = st.AssistantViewBlockKeys(ctx, conversation)
	if err != nil || !slices.Equal(keys, []string{"newerLong#0/0", "olderLong#0/0"}) {
		t.Fatalf("Scan 2 keys=%v err=%v", keys, err)
	}

	// Scan 3: rescanning all three already-scanned long replies triggers ZERO session.item round trips.
	s.RegisterInlineTurnSettled(ctx, "server", conversation)
	if got := takeFetched(); len(got) != 0 {
		t.Fatalf("Scan 3 unexpectedly refetched already-scanned full items: %v", got)
	}

	// Scan 4: olderLong#0 flushes to a new final item id AND essayLong#0 grows (FullSize changes):
	// both must be fetched while newerLong#0 stays skipped.
	olderFinalTrunc := proto.Item{ID: "olderLong@final#1", Seq: 2, Role: "assistant", Kind: proto.KindText, TS: t0, Text: "cut", FullSize: 100000}
	essayGrown := proto.Item{ID: "essayLong#0", Seq: 4, Role: "assistant", Kind: proto.KindText, TS: t0.Add(time.Minute), Text: "cut essay", FullSize: 120000}
	setTranscript(u1, olderFinalTrunc, uEssay, essayGrown, u2, newerTrunc)

	s.RegisterInlineTurn(ctx, ref)

	if got := takeFetched(); !slices.Equal(got, []string{"essayLong#0", "olderLong@final#1"}) {
		t.Fatalf("Scan 4 session.item calls=%v, want [essayLong#0 olderLong@final#1]", got)
	}
	keys, err = st.AssistantViewBlockKeys(ctx, conversation)
	if err != nil || !slices.Equal(keys, []string{"newerLong#0/0", "olderLong#0/0", "olderLong@final#1/0"}) {
		t.Fatalf("Scan 4 keys=%v err=%v", keys, err)
	}

	// Scan 5: a transient RegisterAssistantViewBlock error must NOT cache the FullSize > 0 item, so the next scan
	// retries session.item and registers it cleanly.
	st.vmu.Lock()
	st.failRegisterKey = "retryLong#0/0"
	st.vmu.Unlock()
	uRetry := proto.Item{ID: "uRetry#0", Seq: 7, Role: "user", Kind: proto.KindText, TS: t0.Add(3*time.Minute - time.Second), Text: "retry"}
	retryTrunc := proto.Item{ID: "retryLong#0", Seq: 8, Role: "assistant", Kind: proto.KindText, TS: t0.Add(3 * time.Minute), Text: "cut", FullSize: 100000}
	setTranscript(u1, olderFinalTrunc, uEssay, essayGrown, u2, newerTrunc, uRetry, retryTrunc)

	s.RegisterInlineTurn(ctx, ref)
	if got := takeFetched(); !slices.Equal(got, []string{"retryLong#0"}) {
		t.Fatalf("Scan 5 first attempt session.item calls=%v, want [retryLong#0]", got)
	}
	keys, err = st.AssistantViewBlockKeys(ctx, conversation)
	if err != nil || slices.Contains(keys, "retryLong#0/0") {
		t.Fatalf("Scan 5 first attempt should have failed transiently: keys=%v err=%v", keys, err)
	}

	s.RegisterInlineTurnSettled(ctx, "server", conversation)
	if got := takeFetched(); !slices.Equal(got, []string{"retryLong#0"}) {
		t.Fatalf("Scan 5 retry session.item calls=%v, want [retryLong#0]", got)
	}
	keys, err = st.AssistantViewBlockKeys(ctx, conversation)
	if err != nil || !slices.Contains(keys, "retryLong#0/0") {
		t.Fatalf("Scan 5 retry failed to register retryLong#0/0: keys=%v err=%v", keys, err)
	}
	s.RegisterInlineTurnSettled(ctx, "server", conversation)
	if got := takeFetched(); len(got) != 0 {
		t.Fatalf("after retry succeeded, rescan unexpectedly refetched: %v", got)
	}
}

func TestInlineViewWorkingPaginatedHistoryVsMidTurnWindow(t *testing.T) {
	ctx := context.Background()
	f := newNodeHubL5()
	h := &recordingInlineHub{nodeHubL5: f}
	st := newMemInlineViewStore()
	// The root built its Service on a hub whose broadcast (h's) recorded the blocks; here h.viewBlocks reads the events
	// the views tell f's apps, so the component sits on f.
	s := newNodeComponentL5(t, f, st)

	const sid = "agy-paged-working"
	f.setSessions("server", proto.Session{SessionID: sid, Agent: "agy", Assistant: true, Status: proto.StatusWorking, Rev: 505})

	var mu sync.Mutex
	var tailReads int
	liveTail := []proto.Item{
		{ID: "u50#0", Seq: 500, Role: "user", Kind: proto.KindText, Text: "active turn 50"},
		{ID: "a50#0", Seq: 501, Role: "assistant", Kind: proto.KindText, Text: antigravityInlineCard},
		{ID: "u50q#0", Seq: 502, Role: "user", Kind: proto.KindText, Queued: true, Text: "mid-turn steer"},
		{ID: "tr50#0", Seq: 503, Role: "user", Kind: proto.KindToolResult, ToolUseID: "tool1", Text: "result"},
	}
	f.answerNode(assistantwire.DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
		mu.Lock()
		tailReads++
		items := slices.Clone(liveTail)
		mu.Unlock()
		return map[string]any{"items": items, "history": "h1"}, nil
	})
	reads := func() int {
		mu.Lock()
		defer mu.Unlock()
		return tailReads
	}

	// 1. Historical page before_seq=200: a19 is settled in-page, a20 is the last item on that old page.
	// Repair verifies a20 against the live tail (199 < 500, history matches) and unlocks both.
	oldPage := assistantwire.SessionItems{
		MachineID:    "server",
		SessionID:    sid,
		History:      "h1",
		SettledCount: 1,
		HasNewer:     true,
		Items: []proto.Item{
			{ID: "a19#0", Seq: 189, Role: "assistant", Kind: proto.KindText, Text: antigravityInlineCard},
			{ID: "a20#0", Seq: 199, Role: "assistant", Kind: proto.KindText, Text: antigravityInlineCard},
		},
	}
	s.RepairInlineViewPage(ctx, oldPage)
	if keys, _ := st.AssistantViewBlockKeys(ctx, sid); !slices.Equal(keys, []string{"a19#0/0", "a20#0/0"}) {
		t.Fatalf("after old historical page: keys=%v, want [a19#0/0 a20#0/0]", keys)
	}
	if got := reads(); got != 1 {
		t.Fatalf("live tail reads after first old page = %d, want 1", got)
	}
	if got := len(h.viewBlocks()); got != 2 {
		t.Fatalf("broadcasts after old page = %d, want 2", got)
	}

	// Repeating the same historical page hits knownKeys and issues ZERO live-tail RPCs or broadcasts.
	s.RepairInlineViewPage(ctx, oldPage)
	if got := reads(); got != 1 {
		t.Fatalf("repeat old page issued unexpected live tail read: %d", got)
	}
	if got := len(h.viewBlocks()); got != 2 {
		t.Fatalf("repeat old page emitted duplicate broadcast: %d", got)
	}

	// 2. Mid-turn page inside active Turn 50 (e.g., before_seq=550): Seq 549 >= active turn start 500 -> refused.
	midTurnPage := assistantwire.SessionItems{
		MachineID:    "server",
		SessionID:    sid,
		History:      "h1",
		SettledCount: 0,
		HasNewer:     true,
		Items: []proto.Item{
			{ID: "a50mid#0", Seq: 549, Role: "assistant", Kind: proto.KindText, Text: antigravityInlineCard},
		},
	}
	s.RepairInlineViewPage(ctx, midTurnPage)
	if keys, _ := st.AssistantViewBlockKeys(ctx, sid); slices.Contains(keys, "a50mid#0/0") {
		t.Fatalf("mid-turn active card must not be registered while StatusWorking: %v", keys)
	}

	// 3. Stale history generation mismatch on an older page must fail closed.
	stalePage := assistantwire.SessionItems{
		MachineID:    "server",
		SessionID:    sid,
		History:      "h0-rewound",
		SettledCount: 0,
		HasNewer:     true,
		Items: []proto.Item{
			{ID: "stale#0", Seq: 150, Role: "assistant", Kind: proto.KindText, Text: antigravityInlineCard},
		},
	}
	s.RepairInlineViewPage(ctx, stalePage)
	if keys, _ := st.AssistantViewBlockKeys(ctx, sid); slices.Contains(keys, "stale#0/0") {
		t.Fatalf("stale history card must fail closed: %v", keys)
	}

	// 4. Reconcile on live tail with mid-turn Queued interjection and tool_result must NOT settle a50#0.
	s.ReconcileInlineTurn(ctx, assistantwire.SessionRef{MachineID: "server", SessionID: sid})
	if keys, _ := st.AssistantViewBlockKeys(ctx, sid); slices.Contains(keys, "a50#0/0") {
		t.Fatalf("active turn card followed only by Queued/tool_result must not register: %v", keys)
	}

	// 5. Truncated (FullSize > 0) settled historical card fetches session.item and unlocks while StatusBlocked,
	// whereas a truncated mid-turn item (Seq >= 500) never even triggers session.item.
	var fetchedIDs []string
	f.answerNode("session.item", func(_ string, raw json.RawMessage) (any, error) {
		var req struct {
			ItemID string `json:"item_id"`
		}
		_ = json.Unmarshal(raw, &req)
		mu.Lock()
		fetchedIDs = append(fetchedIDs, req.ItemID)
		mu.Unlock()
		return proto.Item{ID: req.ItemID, Role: "assistant", Kind: proto.KindText, Text: antigravityInlineCard}, nil
	})
	f.setSessions("server", proto.Session{SessionID: sid, Agent: "agy", Assistant: true, Status: proto.StatusBlocked, Rev: 505})
	s.RepairInlineViewPage(ctx, assistantwire.SessionItems{
		MachineID: "server", SessionID: sid, History: "h1", HasNewer: true,
		Items: []proto.Item{
			{ID: "a21long#0", Seq: 210, Role: "assistant", Kind: proto.KindText, FullSize: 4096},
			{ID: "a50long#0", Seq: 510, Role: "assistant", Kind: proto.KindText, FullSize: 4096},
		},
	})
	mu.Lock()
	gotFetched := slices.Clone(fetchedIDs)
	mu.Unlock()
	if !slices.Equal(gotFetched, []string{"a21long#0"}) {
		t.Fatalf("session.item fetches while StatusBlocked = %v, want [a21long#0]", gotFetched)
	}
	if keys, _ := st.AssistantViewBlockKeys(ctx, sid); !slices.Contains(keys, "a21long#0/0") || slices.Contains(keys, "a50long#0/0") {
		t.Fatalf("truncated StatusBlocked keys = %v", keys)
	}
}
