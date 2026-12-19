//go:build !assistant_shard || assistant_cards_views

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

type stubTimelineChatModel struct {
	mu       sync.Mutex
	requests []ai.Request
	fn       func(call int, req ai.Request) (ai.Reply, error)
}

func (m *stubTimelineChatModel) Chat(_ context.Context, req ai.Request) (ai.Reply, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	call := len(m.requests)
	fn := m.fn
	m.mu.Unlock()
	return fn(call, req)
}

func (m *stubTimelineChatModel) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.requests)
}

func TestTimelineImportanceTurnSettledGatingCachingAndEvent(t *testing.T) {
	ctx := t.Context()
	t0 := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)

	rich := &highlightRichStore{memHistoryStore: newMemHistoryStore()}
	f := newFakeHub().withMachine()
	f.setSessions("server",
		proto.Session{SessionID: "asst-1", Assistant: true, Status: proto.StatusIdle, Rev: 10},
		proto.Session{SessionID: "agent-1", Assistant: false, Status: proto.StatusIdle, Rev: 10},
	)
	s := newServiceOn(t, f, rich)

	items := []proto.Item{
		{ID: "u1#0", Seq: 1, TS: t0, Role: "user", Kind: proto.KindText, Text: "Compare hotel A and hotel B"},
		{ID: "a1#0", Seq: 2, TS: t0.Add(time.Minute), Role: "assistant", Kind: proto.KindText, Text: "Hotel A is $120/night near station; Hotel B is $160/night."},
		{ID: "u2#0", Seq: 3, TS: t0.Add(2 * time.Minute), Role: "user", Kind: proto.KindText, Text: "<persona-context>hidden</persona-context>\nLet's pick Hotel A and keep total budget under $800."},
		{ID: "t2#0", Seq: 4, TS: t0.Add(2*time.Minute + 5*time.Second), Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "bash1", ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"echo secret"}`)},
		{ID: "r2#0", Seq: 5, TS: t0.Add(2*time.Minute + 6*time.Second), Role: "user", Kind: proto.KindToolResult, ToolUseID: "bash1", IsError: true, Text: "exit 1"},
		{ID: "a2#0", Seq: 6, TS: t0.Add(3 * time.Minute), Role: "assistant", Kind: proto.KindText, Text: "Locked in Hotel A with an $800 total budget."},
	}
	if err := rich.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "asst-1", History: "h1", Revision: 10,
		FromSeq: 0, ThroughSeq: 6, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	if err := rich.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "agent-1", History: "ha1", Revision: 10,
		FromSeq: 0, ThroughSeq: 6, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}

	stub := &stubTimelineChatModel{
		fn: func(_ int, req ai.Request) (ai.Reply, error) {
			if !req.DisableThinking || !req.BoundOutput {
				t.Errorf("expected DisableThinking=true and BoundOutput=true, got %+v", req)
			}
			body := req.Messages[0].Content
			if strings.Contains(body, "<persona-context>") || strings.Contains(body, "exit 1") {
				t.Errorf("payload leaked injected context or tool error: %s", body)
			}
			if !strings.Contains(body, "Compare hotel A") {
				t.Errorf("expected previous turn micro-summary in payload: %s", body)
			}
			// Include an illegal mark ("error") to verify strict mark filtering.
			return ai.Reply{Text: `{"marks":["decision","error"],"reason":"User locked in Hotel A and $800 budget."}`}, nil
		},
	}
	s.viewsComp().SetTimelineImportanceChat(stub)

	// 1. Toggle OFF: zero model calls.
	s.viewsComp().TimelineImportanceTurnSettled(ctx, "server", "asst-1")
	s.viewsComp().WaitTimelineImportance()
	if stub.callCount() != 0 {
		t.Fatalf("expected 0 model calls when toggle is off, got %d", stub.callCount())
	}

	// Enable timeline_highlights Labs toggle.
	w, _ := permissionSettingsRequest(t, s, "PUT", "/api/v1/assistant", s.managerIdentity(), "full", `{"timeline_highlights":true,"expected_timeline_highlights":false}`)
	if w.Code != 200 {
		t.Fatalf("enable toggle: %d %s", w.Code, w.Body.String())
	}

	// 2. Agent session (non-Assistant): Phase A skips model calls.
	s.viewsComp().TimelineImportanceTurnSettled(ctx, "server", "agent-1")
	s.viewsComp().WaitTimelineImportance()
	if stub.callCount() != 0 {
		t.Fatalf("expected 0 model calls for coding agent session in Phase A, got %d", stub.callCount())
	}

	// 3. Assistant session settled: calls model once, persists decision (filtering out "error").
	s.viewsComp().TimelineImportanceTurnSettled(ctx, "server", "asst-1")
	s.viewsComp().WaitTimelineImportance()
	if stub.callCount() != 1 {
		t.Fatalf("expected 1 model call for assistant turn, got %d", stub.callCount())
	}
	got, err := rich.TimelineTurnJudgments(ctx, "server", "asst-1", "h1")
	if err != nil {
		t.Fatal(err)
	}
	row, ok := got["u2#0"]
	if !ok {
		t.Fatalf("expected cached row for u2#0, got %+v", got)
	}
	if !slices.Equal(row.Marks, []string{proto.MarkDecision}) {
		t.Fatalf("u2#0 marks = %v, want [decision]", row.Marks)
	}

	// 4. Re-triggering on unchanged content hits cache with 0 additional calls.
	s.viewsComp().TimelineImportanceTurnSettled(ctx, "server", "asst-1")
	s.viewsComp().WaitTimelineImportance()
	if stub.callCount() != 1 {
		t.Fatalf("expected cache hit (still 1 call), got %d", stub.callCount())
	}
}

func TestTimelineImportanceOnDemandBackfillLast40Turns(t *testing.T) {
	ctx := t.Context()
	t0 := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)

	rich := &highlightRichStore{memHistoryStore: newMemHistoryStore()}
	f := newFakeHub().withMachine()
	f.setSessions("server", proto.Session{SessionID: "long-chat", Assistant: true, Status: proto.StatusIdle, Rev: 90})
	s := newServiceOn(t, f, rich)

	// Enable Labs toggle.
	w, _ := permissionSettingsRequest(t, s, "PUT", "/api/v1/assistant", s.managerIdentity(), "full", `{"timeline_highlights":true,"expected_timeline_highlights":false}`)
	if w.Code != 200 {
		t.Fatalf("enable toggle: %d %s", w.Code, w.Body.String())
	}

	// Seed 45 durable turns (turns 1..45). Backfill must judge ONLY turns 6..45 (last 40) in batches of 8 (5 calls).
	var items []proto.Item
	seq := 0
	for i := 1; i <= 45; i++ {
		seq++
		items = append(items, proto.Item{
			ID: fmt.Sprintf("u%d#0", i), Seq: seq, TS: t0.Add(time.Duration(i) * time.Minute),
			Role: "user", Kind: proto.KindText, Text: fmt.Sprintf("Turn %d question", i),
		})
		seq++
		items = append(items, proto.Item{
			ID: fmt.Sprintf("a%d#0", i), Seq: seq, TS: t0.Add(time.Duration(i)*time.Minute + 20*time.Second),
			Role: "assistant", Kind: proto.KindText, Text: fmt.Sprintf("Turn %d answer", i),
		})
	}
	if err := rich.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "long-chat", History: "h-long", Revision: 90,
		FromSeq: 0, ThroughSeq: seq, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}

	stub := &stubTimelineChatModel{
		fn: func(_ int, req ai.Request) (ai.Reply, error) {
			var in views.TimelineBatchInput
			if err := json.Unmarshal([]byte(req.Messages[0].Content), &in); err != nil {
				return ai.Reply{}, err
			}
			if len(in.Turns) > views.TimelineImportanceBatchSize {
				t.Errorf("batch exceeded limit: got %d, max %d", len(in.Turns), views.TimelineImportanceBatchSize)
			}
			var out views.TimelineBatchOutput
			for _, turn := range in.Turns {
				var marks []string
				reason := ""
				if turn.Turn == "u10#0" {
					marks = []string{proto.MarkDecision}
					reason = "Set direction."
				} else if turn.Turn == "u45#0" {
					marks = []string{proto.MarkConclusion}
					reason = "Final conclusion."
				}
				out.Results = append(out.Results, views.TimelineBatchItemOutput{Turn: turn.Turn, Marks: marks, Reason: reason})
			}
			raw, _ := json.Marshal(out)
			return ai.Reply{Text: string(raw)}, nil
		},
	}
	s.viewsComp().SetTimelineImportanceChat(stub)

	b := NewBusHub(BusOptions{Hub: "http://127.0.0.1:1", Token: "test-only", Devices: &fakeDevices{}})
	b.helloOnce.Do(func() { close(b.helloed) })
	b.svc = s

	hiReq, _ := json.Marshal(devicewire.NodeCall{
		MachineID: "server", Method: DeviceSessionItems,
		Params: json.RawMessage(`{"session_id":"long-chat","user_inputs":true,"meta_only":true,"highlights":true}`),
	})

	// First read returns immediately with highlights_pending=true and triggers async backfill.
	firstOut, err := b.request(ctx, devicewire.MethodReadCall, hiReq)
	if err != nil {
		t.Fatalf("first read: %v", err)
	}
	var firstIdx proto.UserInputIndex
	firstRaw, _ := json.Marshal(firstOut)
	if err := json.Unmarshal(firstRaw, &firstIdx); err != nil {
		t.Fatal(err)
	}
	if !firstIdx.HighlightsPending {
		t.Fatalf("expected highlights_pending=true on unjudged older conversation")
	}

	// Wait for background batched backfill to complete.
	s.viewsComp().WaitTimelineImportance()

	if stub.callCount() != 5 {
		t.Fatalf("expected 5 batches for 40 turns (8/batch), got %d calls", stub.callCount())
	}
	cached, err := rich.TimelineTurnJudgments(ctx, "server", "long-chat", "h-long")
	if err != nil {
		t.Fatal(err)
	}
	if len(cached) != 40 {
		t.Fatalf("expected exactly 40 cached turns (last 40), got %d", len(cached))
	}
	if _, earlyPresent := cached["u5#0"]; earlyPresent {
		t.Fatalf("turn u5#0 outside last-40 window must not be backfilled")
	}

	// Second read returns overlaid decision & conclusion marks with highlights_pending=false and 0 new model calls.
	secondOut, err := b.request(ctx, devicewire.MethodReadCall, hiReq)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	var secondIdx proto.UserInputIndex
	secondRaw, _ := json.Marshal(secondOut)
	if err := json.Unmarshal(secondRaw, &secondIdx); err != nil {
		t.Fatal(err)
	}
	if secondIdx.HighlightsPending {
		t.Fatalf("expected highlights_pending=false after backfill completed")
	}
	if stub.callCount() != 5 {
		t.Fatalf("expected 0 extra model calls on cached read, got %d total", stub.callCount())
	}
	byID := map[string][]string{}
	for _, pos := range secondIdx.Inputs {
		byID[pos.ID] = pos.Marks
	}
	if !slices.Equal(byID["u10#0"], []string{proto.MarkDecision}) {
		t.Fatalf("u10#0 marks = %v, want [decision]", byID["u10#0"])
	}
	if !slices.Equal(byID["u45#0"], []string{proto.MarkConclusion}) {
		t.Fatalf("u45#0 marks = %v, want [conclusion]", byID["u45#0"])
	}
	if len(byID["u20#0"]) != 0 {
		t.Fatalf("ordinary turn u20#0 marks = %v, want empty", byID["u20#0"])
	}
}

func TestTimelineImportanceRetriesDegradationAndRewindIsolation(t *testing.T) {
	ctx := t.Context()
	t0 := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)

	rich := &highlightRichStore{memHistoryStore: newMemHistoryStore()}
	f := newFakeHub().withMachine()
	f.setSessions("server", proto.Session{SessionID: "asst-r", Assistant: true, Status: proto.StatusIdle, Rev: 10})
	s := newServiceOn(t, f, rich)
	w, _ := permissionSettingsRequest(t, s, "PUT", "/api/v1/assistant", s.managerIdentity(), "full", `{"timeline_highlights":true,"expected_timeline_highlights":false}`)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	items := []proto.Item{
		{ID: "u1#0", Seq: 1, TS: t0, Role: "user", Kind: proto.KindText, Text: "Investigate timeout"},
		{ID: "a1#0", Seq: 2, TS: t0.Add(time.Minute), Role: "assistant", Kind: proto.KindText, Text: "Root cause: cache key missed locale prefix."},
	}
	if err := rich.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "asst-r", History: "h1", Revision: 10,
		FromSeq: 0, ThroughSeq: 2, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Paused error stops immediately without retrying.
	pausedStub := &stubTimelineChatModel{
		fn: func(_ int, _ ai.Request) (ai.Reply, error) {
			return ai.Reply{}, &ai.PausedError{Pause: ai.Pause{Reason: ai.ReasonQuota}}
		},
	}
	s.viewsComp().SetTimelineImportanceChat(pausedStub)
	s.viewsComp().TimelineImportanceTurnSettled(ctx, "server", "asst-r")
	s.viewsComp().WaitTimelineImportance()
	if pausedStub.callCount() != 1 {
		t.Fatalf("paused error must stop immediately without retry, got %d calls", pausedStub.callCount())
	}

	// 2. Invalid JSON retries up to 2 times and succeeds on attempt 2.
	retryStub := &stubTimelineChatModel{
		fn: func(call int, _ ai.Request) (ai.Reply, error) {
			if call == 1 {
				return ai.Reply{Text: "not valid json"}, nil
			}
			return ai.Reply{Text: `{"marks":["conclusion"],"reason":"Identified root cause of timeout."}`}, nil
		},
	}
	s.viewsComp().SetTimelineImportanceChat(retryStub)
	s.viewsComp().TimelineImportanceTurnSettled(ctx, "server", "asst-r")
	s.viewsComp().WaitTimelineImportance()
	if retryStub.callCount() != 2 {
		t.Fatalf("expected 2 calls (1 invalid JSON + 1 retry), got %d", retryStub.callCount())
	}
	gotH1, err := rich.TimelineTurnJudgments(ctx, "server", "asst-r", "h1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotH1["u1#0"].Marks, []string{proto.MarkConclusion}) {
		t.Fatalf("h1 u1#0 marks = %v, want [conclusion]", gotH1["u1#0"].Marks)
	}

	// 3. Rewind produces a new history token h2: h1 cache must NOT bleed into h2.
	gotH2, err := rich.TimelineTurnJudgments(ctx, "server", "asst-r", "h2")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotH2) != 0 {
		t.Fatalf("rewound history h2 unexpectedly inherited h1 cache: %+v", gotH2)
	}

	// 4. Non-transient error does not retry and triggers session cooldown.
	failStub := &stubTimelineChatModel{
		fn: func(_ int, _ ai.Request) (ai.Reply, error) {
			return ai.Reply{}, errors.New("bad request")
		},
	}
	s.viewsComp().SetTimelineImportanceChat(failStub)
	if err := rich.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "asst-r", History: "h2", Revision: 11,
		FromSeq: 0, ThroughSeq: 2, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	s.viewsComp().TimelineImportanceTurnSettled(ctx, "server", "asst-r")
	s.viewsComp().WaitTimelineImportance()
	if failStub.callCount() != 1 {
		t.Fatalf("non-transient error must not retry, got %d calls", failStub.callCount())
	}
	if !s.viewsComp().TimelineImportanceInCooldown(wireids.MachineID("server"), wireids.SessionID("asst-r"), time.Now()) {
		t.Fatalf("expected cooldown to be recorded after failure")
	}

	// 5. Ensure TimelineHighlightsChanged event type is recognized by assistantwire.
	if assistantwire.TimelineHighlightsChanged != "timeline_highlights" {
		t.Fatalf("unexpected event type: %q", assistantwire.TimelineHighlightsChanged)
	}
}

func TestTimelineImportanceBackfillDoesNotLoopOnUnreachableOrEmptyTurns(t *testing.T) {
	ctx := t.Context()
	t0 := time.Date(2026, 12, 2, 7, 0, 0, 0, time.UTC)

	rich := &highlightRichStore{memHistoryStore: newMemHistoryStore()}
	f := newFakeHub().withMachine()
	f.setSessions("server", proto.Session{SessionID: "loop-chat", Assistant: true, Status: proto.StatusIdle, Rev: 300})
	s := newServiceOn(t, f, rich)

	w, _ := permissionSettingsRequest(t, s, "PUT", "/api/v1/assistant", s.managerIdentity(), "full", `{"timeline_highlights":true,"expected_timeline_highlights":false}`)
	if w.Code != 200 {
		t.Fatalf("enable toggle: %d %s", w.Code, w.Body.String())
	}

	// Build a dense conversation where:
	// - Turn 1 is followed by 2,100 tool items (pushing Turn 1 outside the 10-page/2,000-item backfill read window).
	// - Turn 2 is an image-only user message with empty assistant text (skipped by extractTimelineImportanceTurns).
	// - Turn 3 is a normal text turn that the batch model omits from its response.
	// - Turn 4 is a normal text turn that the batch model marks as conclusion.
	var items []proto.Item
	seq := 0
	seq++
	items = append(items, proto.Item{ID: "u1_old#0", Seq: seq, TS: t0, Role: "user", Kind: proto.KindText, Text: "Old unreachable turn"})
	for k := 0; k < 2100; k++ {
		seq++
		items = append(items, proto.Item{
			ID: fmt.Sprintf("tool_%d#0", k), Seq: seq, TS: t0.Add(time.Duration(k+1) * time.Millisecond),
			Role: "assistant", Kind: proto.KindToolUse, ToolUseID: fmt.Sprintf("tu_%d", k), ToolName: "Read",
		})
	}
	seq++
	items = append(items, proto.Item{ID: "u2_img#0", Seq: seq, TS: t0.Add(time.Minute), Role: "user", Kind: proto.KindImage})
	seq++
	items = append(items, proto.Item{ID: "u3_omit#0", Seq: seq, TS: t0.Add(2 * time.Minute), Role: "user", Kind: proto.KindText, Text: "Turn omitted by model"})
	seq++
	items = append(items, proto.Item{ID: "a3_omit#0", Seq: seq, TS: t0.Add(2*time.Minute + time.Second), Role: "assistant", Kind: proto.KindText, Text: "Ordinary reply 3."})
	seq++
	items = append(items, proto.Item{ID: "u4_ok#0", Seq: seq, TS: t0.Add(3 * time.Minute), Role: "user", Kind: proto.KindText, Text: "Summarize root cause"})
	seq++
	items = append(items, proto.Item{ID: "a4_ok#0", Seq: seq, TS: t0.Add(3*time.Minute + time.Second), Role: "assistant", Kind: proto.KindText, Text: "Root cause confirmed and fixed."})

	if err := rich.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "loop-chat", History: "h-loop", Revision: 300,
		FromSeq: 0, ThroughSeq: seq, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}

	stub := &stubTimelineChatModel{
		fn: func(_ int, req ai.Request) (ai.Reply, error) {
			var in views.TimelineBatchInput
			if err := json.Unmarshal([]byte(req.Messages[0].Content), &in); err != nil {
				return ai.Reply{}, err
			}
			// Deliberately omit u3_omit#0 from the batch response and only return u4_ok#0.
			var out views.TimelineBatchOutput
			for _, turn := range in.Turns {
				if turn.Turn == "u4_ok#0" {
					out.Results = append(out.Results, views.TimelineBatchItemOutput{Turn: turn.Turn, Marks: []string{proto.MarkConclusion}, Reason: "Confirmed root cause."})
				}
			}
			raw, _ := json.Marshal(out)
			return ai.Reply{Text: string(raw)}, nil
		},
	}
	s.viewsComp().SetTimelineImportanceChat(stub)

	b := NewBusHub(BusOptions{Hub: "http://127.0.0.1:1", Token: "test-only", Devices: &fakeDevices{}})
	b.helloOnce.Do(func() { close(b.helloed) })
	b.svc = s

	hiReq, _ := json.Marshal(devicewire.NodeCall{
		MachineID: "server", Method: DeviceSessionItems,
		Params: json.RawMessage(`{"session_id":"loop-chat","user_inputs":true,"meta_only":true,"highlights":true}`),
	})

	// First read triggers backfill once.
	out1, err := b.request(ctx, devicewire.MethodReadCall, hiReq)
	if err != nil {
		t.Fatalf("first read: %v", err)
	}
	var idx1 proto.UserInputIndex
	raw1, _ := json.Marshal(out1)
	if err := json.Unmarshal(raw1, &idx1); err != nil {
		t.Fatal(err)
	}
	if !idx1.HighlightsPending {
		t.Fatalf("expected highlights_pending=true on first read")
	}
	s.viewsComp().WaitTimelineImportance()
	if stub.callCount() != 1 {
		t.Fatalf("expected 1 batch call, got %d", stub.callCount())
	}

	// Second read MUST settle with highlights_pending=false and enqueue ZERO further jobs (no infinite loop!).
	out2, err := b.request(ctx, devicewire.MethodReadCall, hiReq)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	var idx2 proto.UserInputIndex
	raw2, _ := json.Marshal(out2)
	if err := json.Unmarshal(raw2, &idx2); err != nil {
		t.Fatal(err)
	}
	if idx2.HighlightsPending {
		t.Fatalf("expected highlights_pending=false after unreachable/empty/omitted turns are skipped, got true")
	}
	s.viewsComp().WaitTimelineImportance()
	if stub.callCount() != 1 {
		t.Fatalf("second read must not trigger extra model calls, got %d", stub.callCount())
	}
	if !slices.Equal(idx2.Inputs[len(idx2.Inputs)-1].Marks, []string{proto.MarkConclusion}) {
		t.Fatalf("expected u4_ok#0 conclusion mark, got %+v", idx2.Inputs[len(idx2.Inputs)-1])
	}
}

func TestTimelineImportanceBackfillSettlesWhenAllTurnsImageOnly(t *testing.T) {
	ctx := t.Context()
	t0 := time.Date(2026, 12, 2, 7, 30, 0, 0, time.UTC)

	rich := &highlightRichStore{memHistoryStore: newMemHistoryStore()}
	f := newFakeHub().withMachine()
	f.setSessions("server", proto.Session{SessionID: "img-chat", Assistant: true, Status: proto.StatusIdle, Rev: 10})
	s := newServiceOn(t, f, rich)

	w, _ := permissionSettingsRequest(t, s, "PUT", "/api/v1/assistant", s.managerIdentity(), "full", `{"timeline_highlights":true,"expected_timeline_highlights":false}`)
	if w.Code != 200 {
		t.Fatalf("enable toggle: %d %s", w.Code, w.Body.String())
	}
	if err := rich.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "server", SessionID: "img-chat", History: "h-img", Revision: 10,
		FromSeq: 0, ThroughSeq: 1, Tail: true,
		Items: []proto.Item{{ID: "img1#0", Seq: 1, TS: t0, Role: "user", Kind: proto.KindImage}},
	}); err != nil {
		t.Fatal(err)
	}
	stub := &stubTimelineChatModel{
		fn: func(_ int, _ ai.Request) (ai.Reply, error) {
			return ai.Reply{Text: `{"results":[]}`}, nil
		},
	}
	s.viewsComp().SetTimelineImportanceChat(stub)

	b := NewBusHub(BusOptions{Hub: "http://127.0.0.1:1", Token: "test-only", Devices: &fakeDevices{}})
	b.helloOnce.Do(func() { close(b.helloed) })
	b.svc = s

	hiReq, _ := json.Marshal(devicewire.NodeCall{
		MachineID: "server", Method: DeviceSessionItems,
		Params: json.RawMessage(`{"session_id":"img-chat","user_inputs":true,"meta_only":true,"highlights":true}`),
	})
	out1, err := b.request(ctx, devicewire.MethodReadCall, hiReq)
	if err != nil {
		t.Fatalf("first read: %v", err)
	}
	var idx1 proto.UserInputIndex
	raw1, _ := json.Marshal(out1)
	_ = json.Unmarshal(raw1, &idx1)
	if !idx1.HighlightsPending {
		t.Fatal("expected highlights_pending=true on first read")
	}
	s.viewsComp().WaitTimelineImportance()

	out2, err := b.request(ctx, devicewire.MethodReadCall, hiReq)
	if err != nil {
		t.Fatalf("second read: %v", err)
	}
	var idx2 proto.UserInputIndex
	raw2, _ := json.Marshal(out2)
	_ = json.Unmarshal(raw2, &idx2)
	if idx2.HighlightsPending {
		t.Fatal("expected highlights_pending=false on second read after image-only turn skipped")
	}
	if stub.callCount() != 0 {
		t.Fatalf("expected 0 model calls for image-only chat, got %d", stub.callCount())
	}
}
