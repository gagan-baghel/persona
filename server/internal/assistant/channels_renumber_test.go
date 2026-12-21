//go:build !assistant_shard || assistant_channels_ext

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// renumberHub simulates a transcript whose history generation, items, and optional committed_to_seq evolve across an
// active synthetic turn and its shorter exported transcript.
type renumberHub struct {
	Hub            Hub
	mu             sync.Mutex
	history        string
	items          []proto.Item
	committedToSeq *int
	clampToSeq     bool // simulates logicalHistoryPage clamping to_seq >= after_seq
	page           int
	afterCalls     []int
	interrupted    int
}

func (h *renumberHub) deviceCall(ctx context.Context, p assistantwire.DeviceCall) (json.RawMessage, error) {
	if p.Method == "session.interrupt" {
		h.mu.Lock()
		h.interrupted++
		h.mu.Unlock()
		return json.Marshal(map[string]any{"ok": true})
	}
	if p.Method != DeviceSessionItems {
		return h.Hub.DeviceCall(ctx, p)
	}
	var a struct {
		SessionID string `json:"session_id"`
		After     *int   `json:"after_seq"`
		Limit     int    `json:"limit"`
	}
	_ = json.Unmarshal(p.Params, &a)
	if a.SessionID != "s1" {
		return h.Hub.DeviceCall(ctx, p)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	toSeq := 0
	for _, it := range h.items {
		if it.Seq > toSeq {
			toSeq = it.Seq
		}
	}
	if a.After != nil {
		after := *a.After
		h.afterCalls = append(h.afterCalls, after)
		limit := h.page
		if limit <= 0 {
			limit = 500
		}
		var page []proto.Item
		more := false
		for _, it := range h.items {
			if it.Seq <= after {
				continue
			}
			if len(page) == limit {
				more = true
				break
			}
			page = append(page, it)
		}
		outTo := toSeq
		if more {
			outTo = page[len(page)-1].Seq
		} else if h.clampToSeq && outTo < after {
			outTo = after
		}
		return json.Marshal(map[string]any{
			"items":      page,
			"more_after": more,
			"history":    h.history,
			"from_seq":   after,
			"to_seq":     outTo,
		})
	}
	limit := a.Limit
	if limit <= 0 {
		limit = 80
	}
	start := max(0, len(h.items)-limit)
	res := map[string]any{
		"items":    h.items[start:],
		"has_more": start > 0,
		"history":  h.history,
		"to_seq":   toSeq,
	}
	if h.committedToSeq != nil && *h.committedToSeq < toSeq {
		res["committed_to_seq"] = *h.committedToSeq
	}
	return json.Marshal(res)
}

func renumberChannelService(t *testing.T, h *renumberHub, sendFn func(map[string]any) error) (*Service, *[]map[string]any) {
	t.Helper()
	var sent []map[string]any
	h.Hub.(*fakeHub).answerApp(AppChannels, ChannelsList, func(json.RawMessage) (any, error) {
		return map[string]any{"channels": []channel.View{{
			ID: "examplechat", Name: "Example Chat", Kind: channel.KindIM, Source: channel.SourcePlugin,
			Installed: true, State: channel.StateConnected, Capabilities: channel.Capabilities{MaxText: 200},
		}}}, nil
	})
	h.Hub.(*fakeHub).answerApp(AppChannels, ChannelsSend, func(p json.RawMessage) (any, error) {
		var m map[string]any
		_ = json.Unmarshal(p, &m)
		sent = append(sent, m)
		if sendFn != nil {
			if err := sendFn(m); err != nil {
				return nil, err
			}
		}
		return map[string]any{}, nil
	})
	h.Hub.(*fakeHub).answerNode(DeviceSessionSendOnce, func(string, json.RawMessage) (any, error) {
		return map[string]any{"ok": true, "queued": true}, nil
	})
	st := &memStore{}
	h.Hub.(*fakeHub).settings = &Settings{MachineID: "server", Main: "s1"}
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusWorking})
	s := withSettings(t, h.Hub.(*fakeHub), New(Options{Hub: &hubOver{Hub: h.Hub, deviceCall: h.deviceCall}, Store: func() Store { return st }, Logf: testLogf(t)}))
	return s, &sent
}

func registerLiveRun(s *Service, r *channel.Run) *chanLive {
	prog := &chanLive{mu: newChanMutex(), checking: newChanMutex(), done: make(chan struct{})}
	s.chans.mu.Lock()
	s.loadChannelStateLocked(context.Background())
	s.chans.st.Runs = append(s.chans.st.Runs, r)
	if s.chans.live == nil {
		s.chans.live = map[string]*chanLive{}
	}
	s.chans.live[r.ID] = prog
	s.chans.mu.Unlock()
	return prog
}

// Reproduces the Antigravity liveSteps inflation bug with an older companion (no committed_to_seq):
// Turn 1's synthetic steps inflate to_seq to 14; a queued channel message captures Base=14 and BaseHistory;
// Turn 1 exports into fewer steps and the queued message + reply land at seq 6..7 (<= 14).
// checkChannelRun recovers the queued reply instead of misreporting not_delivered, keeps the idempotency ref
// stable across send retries, and never false-matches an older same-text turn before the queued message lands.
func TestChannelRunRecoversQueuedMessageAfterAgyExportShrinksSeq(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	liveItems := []proto.Item{
		{ID: "i1", Seq: 1, TS: now.Add(-10 * time.Minute), Role: "user", Kind: proto.KindText, Text: "same text"},
		{ID: "i2", Seq: 2, TS: now.Add(-10 * time.Minute), Role: "assistant", Kind: proto.KindText, Text: "old turn reply"},
		{ID: "i3", Seq: 3, TS: now.Add(-time.Minute), Role: "user", Kind: proto.KindText, Text: "turn 1 prompt"},
		{ID: "i4", Seq: 4, Role: "assistant", Kind: proto.KindThinking, Text: "step 1"},
		{ID: "i5", Seq: 5, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read"},
		{ID: "i6", Seq: 6, Role: "user", Kind: proto.KindToolResult, Text: "ok"},
		{ID: "i7", Seq: 7, Role: "assistant", Kind: proto.KindThinking, Text: "step 2"},
		{ID: "i8", Seq: 8, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash"},
		{ID: "i9", Seq: 9, Role: "user", Kind: proto.KindToolResult, Text: "ok"},
		{ID: "i14", Seq: 14, Role: "assistant", Kind: proto.KindText, Text: "turn 1 draft"},
	}
	h := &renumberHub{Hub: newFakeHub().withMachine(), page: 4, history: "agy:s1:projected:live1", items: liveItems}
	attempts := 0
	s, sent := renumberChannelService(t, h, func(map[string]any) error {
		attempts++
		if attempts == 1 {
			return errors.New("temporary send failure")
		}
		return nil
	})
	s.chans.now = func() time.Time { return now }

	v, _, err := s.pluginChannelNow(context.Background(), "examplechat")
	if err != nil {
		t.Fatal(err)
	}
	turn, err := s.prepareChannelTurn(context.Background(), threadBindingRef{channel: "examplechat"}, v, channel.Message{
		ID: "m2", Text: "same text",
	})
	if err != nil || turn == nil {
		t.Fatalf("prepareChannelTurn: %+v %v", turn, err)
	}
	if turn.Run.Base != 14 || turn.Run.BaseHistory != "agy:s1:projected:live1" {
		t.Fatalf("captured base=%d history=%q, want 14 and live1", turn.Run.Base, turn.Run.BaseHistory)
	}
	r := &turn.Run
	r.Started = now
	r.Seen = true
	registerLiveRun(s, r)

	// Turn 1 finishes and exports into 5 steps (shrunk from 14), before queued m2 has landed: must NOT match old "same text".
	h.mu.Lock()
	h.history = "agy:s1:projected:export1"
	h.items = []proto.Item{
		{ID: "i1", Seq: 1, TS: now.Add(-10 * time.Minute), Role: "user", Kind: proto.KindText, Text: "same text"},
		{ID: "i2", Seq: 2, TS: now.Add(-10 * time.Minute), Role: "assistant", Kind: proto.KindText, Text: "old turn reply"},
		{ID: "i3", Seq: 3, TS: now.Add(-time.Minute), Role: "user", Kind: proto.KindText, Text: "turn 1 prompt"},
		{ID: "i4", Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read"},
		{ID: "i5", Seq: 5, Role: "assistant", Kind: proto.KindText, Text: "turn 1 exported reply"},
	}
	h.mu.Unlock()
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusDone})
	s.checkChannelRun(r.ID)
	if len(*sent) != 0 {
		t.Fatalf("falsely answered with an older turn before queued message landed: %v", *sent)
	}

	// Queued m2 runs and exports at seq 6..7 (still <= r.Base=14).
	now = now.Add(15 * time.Second)
	h.mu.Lock()
	h.items = append(h.items,
		proto.Item{ID: "i6", Seq: 6, TS: now, Role: "user", Kind: proto.KindText, Text: "same text", ClientMsgID: "examplechat-m2"},
		proto.Item{ID: "i7", Seq: 7, TS: now, Role: "assistant", Kind: proto.KindText, Text: "queued reply after export"},
	)
	h.mu.Unlock()

	// First send fails transiently; second retry must reuse the exact same idempotency ref based on original r.Base (14).
	s.checkChannelRun(r.ID)
	now = now.Add(time.Second)
	s.checkChannelRun(r.ID)
	if len(*sent) != 2 {
		t.Fatalf("expected 1 failed attempt + 1 successful retry, got %d: %v", len(*sent), *sent)
	}
	for i, msg := range *sent {
		if msg["ref"] != "examplechat_m2:14" {
			t.Fatalf("attempt %d ref = %v, want stable examplechat_m2:14", i, msg["ref"])
		}
		text, _ := msg["text"].(string)
		if text != "queued reply after export" || strings.Contains(text, i18n.T("", "assistant-channels_runs.not_delivered")) {
			t.Fatalf("attempt %d text = %q, want queued reply after export", i, text)
		}
	}
	if n := len(s.channelRuns("examplechat")); n != 0 {
		t.Fatalf("expected run finished, still have %d", n)
	}
}

// Even when the renumbered transcript later grows past the inflated r.Base (to_seq > r.Base), the history change still
// triggers rescanning and recovers the queued message at seq <= r.Base.
func TestChannelRunRecoversQueuedMessageWhenHistoryChangesAndSeqGrowsPastBase(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	h := &renumberHub{
		Hub:     newFakeHub().withMachine(),
		page:    5,
		history: "agy:s1:projected:export2",
		items: []proto.Item{
			{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "i2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "turn 1 reply"},
			{ID: "i3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "queued prompt", ClientMsgID: "examplechat-m3"},
			{ID: "i4", Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read"},
			{ID: "i5", Seq: 5, Role: "user", Kind: proto.KindToolResult, Text: "ok"},
			{ID: "i6", Seq: 6, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Bash"},
			{ID: "i7", Seq: 7, Role: "user", Kind: proto.KindToolResult, Text: "ok"},
			{ID: "i8", Seq: 8, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Edit"},
			{ID: "i9", Seq: 9, Role: "user", Kind: proto.KindToolResult, Text: "ok"},
			{ID: "i10", Seq: 10, Role: "assistant", Kind: proto.KindText, Text: "grown past base reply"},
		},
	}
	s, sent := renumberChannelService(t, h, nil)
	s.chans.now = func() time.Time { return now }
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusDone})
	r := &channel.Run{
		ID: "examplechat_m3", Channel: "examplechat", MachineID: "server", SessionID: "s1", ReplyTo: "m3",
		Base: 8, BaseHistory: "agy:s1:projected:live1", MsgIDs: []string{"examplechat-m3"}, Probe: "queued prompt",
		Started: now.Add(-time.Minute), Seen: true,
	}
	registerLiveRun(s, r)

	s.checkChannelRun(r.ID)
	if len(*sent) != 1 || (*sent)[0]["text"] != "grown past base reply" || (*sent)[0]["ref"] != "examplechat_m3:8" {
		t.Fatalf("unexpected sent messages: %v", *sent)
	}
}

// When the Antigravity companion reports committed_to_seq during an active synthetic turn, incoming channel runs anchor
// Base at committed_to_seq (clearing Probe so Turn 1 cannot false-match) and read the queued reply in a single page
// without scanning from seq 0.
func TestChannelRunAnchorsToCommittedToSeqDuringActiveAgyTurn(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	committed := 2
	h := &renumberHub{
		Hub:            newFakeHub().withMachine(),
		page:           50,
		history:        "agy:s1:projected:live1",
		committedToSeq: &committed,
		items: []proto.Item{
			{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "earlier"},
			{ID: "i2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "earlier reply"},
			{ID: "i3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "same text"}, // active Turn 1, no ClientMsgID
			{ID: "i14", Seq: 14, Role: "assistant", Kind: proto.KindText, Text: "turn 1 live draft"},
		},
	}
	s, sent := renumberChannelService(t, h, nil)
	s.chans.now = func() time.Time { return now }

	v, _, err := s.pluginChannelNow(context.Background(), "examplechat")
	if err != nil {
		t.Fatal(err)
	}
	turn, err := s.prepareChannelTurn(context.Background(), threadBindingRef{channel: "examplechat"}, v, channel.Message{
		ID: "m4", Text: "same text",
	})
	if err != nil || turn == nil {
		t.Fatalf("prepareChannelTurn: %+v %v", turn, err)
	}
	if turn.Run.Base != 2 || turn.Run.Probe != "" {
		t.Fatalf("expected committed_to_seq anchor Base=2 and empty Probe, got Base=%d Probe=%q", turn.Run.Base, turn.Run.Probe)
	}
	r := &turn.Run
	r.Started = now
	r.Seen = true
	registerLiveRun(s, r)

	// Turn 1 exports (seq 3..4) while m4 has not landed yet: Turn 1 has identical text "same text" and no ClientMsgID,
	// yet must NOT false-match m4.
	h.mu.Lock()
	h.committedToSeq = nil
	h.history = "agy:s1:projected:export1"
	h.items = []proto.Item{
		{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "earlier"},
		{ID: "i2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "earlier reply"},
		{ID: "i3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "same text"},
		{ID: "i4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "turn 1 reply"},
	}
	h.mu.Unlock()
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusDone})
	s.checkChannelRun(r.ID)
	if len(*sent) != 0 {
		t.Fatalf("active turn 1 with same text falsely answered m4: %v", *sent)
	}

	// Now m4 lands at seq 5 and replies at seq 6. Clear call log and confirm single-page read from after_seq=2.
	now = now.Add(15 * time.Second)
	h.mu.Lock()
	h.afterCalls = nil
	h.items = append(h.items,
		proto.Item{ID: "i5", Seq: 5, Role: "user", Kind: proto.KindText, Text: "same text", ClientMsgID: "examplechat-m4"},
		proto.Item{ID: "i6", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "m4 real answer"},
	)
	h.mu.Unlock()

	s.checkChannelRun(r.ID)
	if len(*sent) != 1 || (*sent)[0]["text"] != "m4 real answer" {
		t.Fatalf("unexpected sent messages: %v", *sent)
	}
	h.mu.Lock()
	calls := slices.Clone(h.afterCalls)
	h.mu.Unlock()
	if !slices.Equal(calls, []int{2}) {
		t.Fatalf("expected single page read from committed_to_seq=2 without rescanning from 0, got %v", calls)
	}
}

// Progress tracking (locateRun + noteRunItems) and recall (runMessageIn) also recover when a renumbered message
// lands at seq <= r.Base.
func TestChannelRunLocateAndRecallAfterSeqRenumber(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	h := &renumberHub{
		Hub:     newFakeHub().withMachine(),
		page:    4,
		history: "agy:s1:projected:export1",
		items: []proto.Item{
			{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "old"},
			{ID: "i2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "old reply"},
			{ID: "i3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "queued", ClientMsgID: "examplechat-m5"},
			{ID: "i4", Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Read", ToolUseID: "c1", ToolInput: json.RawMessage(`{"file_path":"a.go"}`)},
		},
	}
	s, _ := renumberChannelService(t, h, nil)
	s.chans.now = func() time.Time { return now }
	r := &channel.Run{
		ID: "examplechat_m5", Channel: "examplechat", MachineID: "server", SessionID: "s1", ReplyTo: "m5",
		Base: 14, BaseHistory: "agy:s1:projected:live1", MsgIDs: []string{"examplechat-m5"}, Started: now.Add(-time.Minute),
	}
	prog := registerLiveRun(s, r)

	s.locateRun(context.Background(), r, prog)
	s.chans.mu.Lock()
	from, upTo, steps := prog.from, prog.upTo, len(prog.steps)
	s.chans.mu.Unlock()
	if from != 3 || upTo != 4 || steps != 1 {
		t.Fatalf("locateRun after renumber: from=%d upTo=%d steps=%d, want 3, 4, 1", from, upTo, steps)
	}

	// Follow-up live items at seq 5 (still <= r.Base=14) must continue updating progress once lp.from is set.
	s.SessionItems(context.Background(), SessionItems{
		MachineID: "server", SessionID: "s1",
		Items: []proto.Item{{ID: "i5", Seq: 5, Role: "assistant", Kind: proto.KindToolUse, ToolName: "Edit", ToolUseID: "c2", ToolInput: json.RawMessage(`{"file_path":"b.go"}`)}},
	})
	s.chans.mu.Lock()
	upTo, steps = prog.upTo, len(prog.steps)
	s.chans.mu.Unlock()
	if upTo != 5 || steps != 2 {
		t.Fatalf("noteRunItems after locate below Base: upTo=%d steps=%d, want 5, 2", upTo, steps)
	}

	// Recall must also detect that the message is already in the renumbered conversation even if prog.from was 0.
	if !s.runMessageIn(context.Background(), r) {
		t.Fatal("runMessageIn returned false for a message located at seq <= r.Base after history change")
	}
}

// When a renumbered run finishes its first answer with background work still running (Held), HoldIn updates r.Base to
// the real end seq in the new history so the background continuation below the old inflated Base is read cleanly and
// sent with a distinct idempotency ref.
func TestChannelRunHeldAfterRenumberAdvancesBaseToNewHistory(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	h := &renumberHub{
		Hub:     newFakeHub().withMachine(),
		page:    10,
		history: "agy:s1:projected:export1",
		items: []proto.Item{
			{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "i2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "turn 1 reply"},
			{ID: "i3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "start task", ClientMsgID: "examplechat-m6"},
			{ID: "i4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "started background work"},
		},
	}
	s, sent := renumberChannelService(t, h, nil)
	s.chans.now = func() time.Time { return now }
	h.Hub.(*fakeHub).setSessions("server", proto.Session{
		SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusDone,
		Background: []proto.BackgroundTask{{ID: "bg-1", Kind: "shell"}},
	})
	r := &channel.Run{
		ID: "examplechat_m6", Channel: "examplechat", MachineID: "server", SessionID: "s1", ReplyTo: "m6",
		Base: 14, BaseHistory: "agy:s1:projected:live1", MsgIDs: []string{"examplechat-m6"}, Started: now.Add(-time.Minute), Seen: true,
	}
	registerLiveRun(s, r)

	s.checkChannelRun(r.ID)
	if len(*sent) != 1 || (*sent)[0]["ref"] != "examplechat_m6:14" {
		t.Fatalf("first held answer: %v", *sent)
	}
	s.chans.mu.Lock()
	heldBase, heldHistory, held := r.Base, r.BaseHistory, r.Held
	s.chans.mu.Unlock()
	if !held || heldBase != 4 || heldHistory != "agy:s1:projected:export1" {
		t.Fatalf("after HoldIn: held=%v base=%d history=%q, want true, 4, export1", held, heldBase, heldHistory)
	}

	// Background continuation lands at seq 5..6 (still <= old Base=14, now > new Base=4).
	now = now.Add(30 * time.Second)
	h.mu.Lock()
	h.items = append(h.items,
		proto.Item{ID: "i5", Seq: 5, Role: "system", Kind: proto.KindNotice, Wake: true, Text: "background update"},
		proto.Item{ID: "i6", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "background work finished"},
	)
	h.mu.Unlock()
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusDone})
	s.chans.mu.Lock()
	r.Seen = true
	s.chans.mu.Unlock()

	s.checkChannelRun(r.ID)
	if len(*sent) != 2 {
		t.Fatalf("expected continuation answer, got %d: %v", len(*sent), *sent)
	}
	if (*sent)[1]["text"] != "background work finished" || (*sent)[1]["ref"] == (*sent)[0]["ref"] {
		t.Fatalf("continuation answer: %v (first ref %v)", (*sent)[1], (*sent)[0]["ref"])
	}
}

// Switched logical conversation (Claude Code -> Antigravity) where logicalHistoryPage clamps to_seq = from when
// after_seq lies past the shrunk export: BaseHistory detects the logical history change and recovers the queued turn.
func TestReadTurnRecoversSwitchedLogicalAgyRenumber(t *testing.T) {
	x := agyTurnFixture(t)
	ctx := t.Context()

	// Capture Base and BaseHistory during the live synthetic agy turn (logical seq 14 = offset 6 + 8 live steps).
	base := x.s.lastBase(ctx, "server", "side-chat")
	if base.seq != 14 || base.history == "" {
		t.Fatalf("live logical base = %+v, want seq 14 with history", base)
	}
	run := &channel.Run{
		ID:          "examplechat_m7",
		Channel:     "examplechat",
		MachineID:   "server",
		SessionID:   "side-chat",
		Base:        base.seq,
		BaseHistory: base.history,
		MsgIDs:      []string{"examplechat-m7"},
		Probe:       "And the way back?",
		Started:     time.Now().UTC(),
	}

	// Turn 1 exports into 5 steps (logical seq 11), then queued Turn 2 lands at local seq 6..7 (logical seq 12..13 <= 14).
	x.agy.mu.Lock()
	x.agy.history = "h2:export"
	x.agy.items = append(slices.Clone(agyExportedSteps),
		proto.Item{ID: "step6", Seq: 6, Role: "user", Kind: proto.KindText, Text: "And the way back?", ClientMsgID: "examplechat-m7"},
		proto.Item{ID: "step7", Seq: 7, Role: "assistant", Kind: proto.KindText, Text: "The return ferry leaves at five."},
	)
	x.agy.mu.Unlock()
	x.f.setSessions("server",
		proto.Session{SessionID: "side-chat", Assistant: true, Agent: "claude", Rev: 100},
		proto.Session{SessionID: "target-chat", Assistant: true, Agent: "agy", Rev: 102},
	)

	rd, err := x.s.readTurn(ctx, run)
	if err != nil || !rd.Found || !rd.Rescanned || rd.Answer != "The return ferry leaves at five." || rd.Last != 13 {
		t.Fatalf("logical renumbered ReadTurn: %+v err=%v", rd, err)
	}
	if rd.History == "" || rd.History == base.history {
		t.Fatalf("expected updated logical history, got %q (base %q)", rd.History, base.history)
	}
}

// Even without Postgres, simulate logicalHistoryPage clamping to_seq=after_seq when after_seq lies past the shrunk
// export: BaseHistory alone still detects the rewrite and recovers the queued channel reply.
func TestChannelRunRecoversWhenClampedToSeqMatchesBaseButHistoryChanged(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	h := &renumberHub{
		Hub:        newFakeHub().withMachine(),
		page:       10,
		history:    "logical:export1",
		clampToSeq: true,
		items: []proto.Item{
			{ID: "i1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "turn 1"},
			{ID: "i2", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "turn 1 reply"},
			{ID: "i3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "queued", ClientMsgID: "examplechat-m8"},
			{ID: "i4", Seq: 4, Role: "assistant", Kind: proto.KindText, Text: "recovered with clamped to_seq"},
		},
	}
	s, sent := renumberChannelService(t, h, nil)
	s.chans.now = func() time.Time { return now }
	h.Hub.(*fakeHub).setSessions("server", proto.Session{SessionID: "s1", MachineID: "server", Assistant: true, Status: proto.StatusDone})
	r := &channel.Run{
		ID: "examplechat_m8", Channel: "examplechat", MachineID: "server", SessionID: "s1", ReplyTo: "m8",
		Base: 14, BaseHistory: "logical:live1", MsgIDs: []string{"examplechat-m8"}, Probe: "queued",
		Started: now.Add(-time.Minute), Seen: true,
	}
	registerLiveRun(s, r)

	s.checkChannelRun(r.ID)
	if len(*sent) != 1 || (*sent)[0]["text"] != "recovered with clamped to_seq" || (*sent)[0]["ref"] != "examplechat_m8:14" {
		t.Fatalf("unexpected sent messages: %v", *sent)
	}
}
