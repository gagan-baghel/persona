package durablehistory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// deltaHost is a Host for durable history delta tests: one machine "pc" lists the sessions a test gives it.
type deltaHost struct {
	*platformtest.FakeBase
	mu       sync.Mutex
	sessions map[string]proto.Session
}

func (h *deltaHost) ConversationAvailable(context.Context, string, string) error { return nil }
func (h *deltaHost) Eligible(_ context.Context, _, sid string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.sessions[sid]
	return ok && c.Assistant && c.PaneID == "" && !c.IsDeleted()
}
func (h *deltaHost) ListedSession(_ context.Context, _, sid string) (proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.sessions[sid]
	return c, ok
}
func (h *deltaHost) ListedSessions(_ context.Context, _ string) ([]proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := make([]proto.Session, 0, len(h.sessions))
	for _, c := range h.sessions {
		list = append(list, c)
	}
	return list, true
}
func (h *deltaHost) LogicalConversation(context.Context, string, string) (*db.LogicalConversation, error) {
	return nil, nil
}
func (h *deltaHost) ObserveLogical(context.Context, string, string, string, string, int, int64) error {
	return nil
}
func (h *deltaHost) PhysicalAliases(machine string) []string { return []string{machine} }
func (h *deltaHost) SameMachine(a, b string) bool            { return a == b }
func (h *deltaHost) Shadows(context.Context) func(string, string) bool {
	return func(string, string) bool { return false }
}

func (h *deltaHost) setSession(c proto.Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sessions[c.SessionID] = c
}

type deltaNodeCall struct {
	method string
	params Params
	raw    map[string]any
}

// deltaNode answers session.items calls for a fixture with a per-test handler and records every call.
type deltaNode struct {
	mu        sync.Mutex
	calls     []deltaNodeCall
	fn        func(context.Context, Params) (any, error)
	itemFn    func(context.Context, Params) (any, error)
	handoffFn func(context.Context, Params) (any, error)
}

func (n *deltaNode) answer(ctx context.Context, _, method string, params any) (any, error) {
	rawBytes, _ := json.Marshal(params)
	var p Params
	if err := json.Unmarshal(rawBytes, &p); err != nil {
		return nil, err
	}
	var raw map[string]any
	_ = json.Unmarshal(rawBytes, &raw)
	n.mu.Lock()
	n.calls = append(n.calls, deltaNodeCall{method: method, params: p, raw: raw})
	fn, itemFn, handoffFn := n.fn, n.itemFn, n.handoffFn
	n.mu.Unlock()
	if method == "session.item" {
		if itemFn == nil {
			return nil, errors.New("no item handler")
		}
		return itemFn(ctx, p)
	}
	if method == assistantwire.DeviceAssistantHandoff {
		if handoffFn == nil {
			return nil, errors.New("no handoff handler")
		}
		return handoffFn(ctx, p)
	}
	if method != assistantwire.DeviceSessionItems {
		return nil, fmt.Errorf("unexpected method %s", method)
	}
	if fn == nil {
		return nil, errors.New("no node handler")
	}
	return fn(ctx, p)
}

func (n *deltaNode) setItemAnswer(fn func(context.Context, Params) (any, error)) {
	n.mu.Lock()
	n.itemFn = fn
	n.mu.Unlock()
}

func (n *deltaNode) setHandoffAnswer(fn func(context.Context, Params) (any, error)) {
	n.mu.Lock()
	n.handoffFn = fn
	n.mu.Unlock()
}

func (n *deltaNode) handoffCalls() int {
	count := 0
	for _, call := range n.snapshot() {
		if call.method == assistantwire.DeviceAssistantHandoff {
			count++
		}
	}
	return count
}

func (n *deltaNode) setAnswer(fn func(context.Context, Params) (any, error)) {
	n.mu.Lock()
	n.fn = fn
	n.mu.Unlock()
}

func (n *deltaNode) snapshot() []deltaNodeCall {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]deltaNodeCall(nil), n.calls...)
}

func (n *deltaNode) deltaCalls() []deltaNodeCall {
	var out []deltaNodeCall
	for _, call := range n.snapshot() {
		if call.method == assistantwire.DeviceSessionItems && call.params.After != nil {
			out = append(out, call)
		}
	}
	return out
}

func (n *deltaNode) fullCalls() []deltaNodeCall {
	var out []deltaNodeCall
	for _, call := range n.snapshot() {
		if call.method == assistantwire.DeviceSessionItems && call.params.After == nil {
			out = append(out, call)
		}
	}
	return out
}

func newDeltaFixture(t *testing.T) (*Component, *deltaHost, *deltaNode, *pageStore) {
	t.Helper()
	base := platformtest.NewBase(t)
	st := newPageStore()
	base.SetStore(st)
	base.SetDevices(assistantwire.Device{ID: "pc", Online: true, Reachable: true})
	host := &deltaHost{FakeBase: base, sessions: map[string]proto.Session{}}
	node := &deltaNode{}
	base.HandleCalls(node.answer)
	return New(host), host, node, st
}

func deltaItems(n int) []proto.Item {
	out := make([]proto.Item, 0, n)
	for seq := 1; seq <= n; seq++ {
		role := "assistant"
		if seq%2 == 1 {
			role = "user"
		}
		out = append(out, proto.Item{ID: fmt.Sprintf("i%d", seq), Seq: seq, Role: role, Kind: proto.KindText, Text: fmt.Sprintf("message %d", seq)})
	}
	return out
}

func deltaNewItem(seq int, text string) proto.Item {
	return proto.Item{ID: fmt.Sprintf("i%d", seq), Seq: seq, Role: "assistant", Kind: proto.KindText, Text: text}
}

func seedDeltaHistory(t *testing.T, st *pageStore, items []proto.Item, revision int64) {
	t.Helper()
	end := 0
	for _, it := range items {
		end = max(end, it.Seq)
	}
	if err := st.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "pc", SessionID: "s1", History: "h1", Revision: revision,
		FromSeq: 0, ThroughSeq: end, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
}

func deltaAnswer(ctx context.Context, c *Component, params map[string]any) (Page, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return Page{}, err
	}
	out, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw)
	if err != nil {
		return Page{}, err
	}
	if !handled {
		return Page{}, errors.New("read was not handled")
	}
	var page Page
	if err := json.Unmarshal(out, &page); err != nil {
		return Page{}, err
	}
	return page, nil
}

func deltaAnswerT(t *testing.T, c *Component, params map[string]any) Page {
	t.Helper()
	page, err := deltaAnswer(t.Context(), c, params)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func deltaStored(t *testing.T, st PageStore) *db.ConversationHistory {
	t.Helper()
	h, err := st.ConversationHistory(t.Context(), "pc", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if h == nil {
		t.Fatal("no stored durable history")
	}
	return h
}

func waitDelta(t *testing.T, what string, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	ticker := time.NewTicker(2 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		select {
		case <-ticker.C:
		case <-t.Context().Done():
			t.Fatalf("timed out waiting for %s: %v", what, t.Context().Err())
		}
	}
}

func waitDeltaWorkerIdle(t *testing.T, c *Component) {
	t.Helper()
	waitDelta(t, "background delta worker pass", func() bool {
		c.history.mu.Lock()
		defer c.history.mu.Unlock()
		return !c.history.deltaWorker && len(c.history.deltaPending) == 0
	})
}

func deltaGoroutinesWaitingInCatchUp() int {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	waiting := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		if strings.Contains(g, "[select") && strings.Contains(g, "catchUpHistoryDelta") {
			waiting++
		}
	}
	return waiting
}

func TestHistoryDeltaAfterSeqServesNewestPageFromPostgres(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		return map[string]any{
			"items":      []proto.Item{deltaNewItem(7, "new answer")},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     7,
			"has_more":   false,
			"more_after": false,
		}, nil
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	calls := node.snapshot()
	if len(calls) != 1 {
		t.Fatalf("node calls = %d, want one incremental delta call: %+v", len(calls), calls)
	}
	p := calls[0].params
	if p.After == nil || *p.After != 6 {
		t.Fatalf("delta after_seq = %v, want 6", p.After)
	}
	if p.Turns != 0 || p.FoldWork || !p.LazyImages || p.Limit <= 0 || p.Limit > 500 {
		t.Fatalf("delta params not bounded: %+v", p)
	}
	if _, ok := calls[0].raw["turns"]; ok {
		t.Fatalf("delta request carried turns: %v", calls[0].raw)
	}
	if _, ok := calls[0].raw["fold_work"]; ok {
		t.Fatalf("delta request carried fold_work: %v", calls[0].raw)
	}
	if len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "i7" || page.History != "h1" || page.Partial || page.Fallback {
		t.Fatalf("page not served folded from Postgres: %+v", page)
	}
	if page.ToSeq == nil || *page.ToSeq != 7 || page.FromSeq != nil {
		t.Fatalf("newest page bounds: from=%v to=%v", page.FromSeq, page.ToSeq)
	}
	stored := deltaStored(t, st)
	if stored.Revision != 101 || stored.TailSeq == nil || *stored.TailSeq != 7 || !logread.Covers(stored.Coverage, 0, 7) {
		t.Fatalf("stored delta = %+v", stored)
	}
	if c.Dirty("pc", "s1") {
		t.Fatal("dirty remained after delta catch-up")
	}

	before := len(node.snapshot())
	_ = deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if after := len(node.snapshot()); after != before {
		t.Fatalf("fresh Postgres read contacted the node: %d -> %d calls", before, after)
	}
}

func TestHistoryDeltaZeroDeltaRevBump(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 0 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "i6" || page.History != "h1" {
		t.Fatalf("zero-delta page = %+v", page)
	}
	stored := deltaStored(t, st)
	if stored.Revision != 101 || stored.TailSeq == nil || *stored.TailSeq != 6 || !logread.Covers(stored.Coverage, 0, 6) {
		t.Fatalf("stored zero-delta = %+v", stored)
	}
	if c.Dirty("pc", "s1") {
		t.Fatal("dirty remained after zero-delta rev bump")
	}
}

func TestHistoryDeltaGenerationChangeFallsBackToFullRead(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	replacement := proto.Item{ID: "rewritten", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "new generation"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			return map[string]any{
				"items":      []proto.Item{replacement},
				"history":    "h2",
				"from_seq":   *p.After,
				"to_seq":     1,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{replacement},
			"history":  "h2",
			"to_seq":   1,
			"has_more": false,
		}, nil
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 {
		t.Fatalf("delta calls = %d, want 1", len(node.deltaCalls()))
	}
	full := node.fullCalls()
	if len(full) != 1 || full[0].params.Turns != 2 || full[0].params.After != nil {
		t.Fatalf("full fallback reads = %+v", full)
	}
	if page.History != "h2" || len(page.Items) != 1 || page.Items[0].ID != "rewritten" {
		t.Fatalf("generation fallback page = %+v", page)
	}
}

func TestHistoryDeltaRewindFallsBackToFullRead(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	rewound := proto.Item{ID: "rewound", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "rewound"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			return map[string]any{
				"items":      []proto.Item{},
				"history":    "h1",
				"from_seq":   *p.After,
				"to_seq":     5,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{rewound},
			"history":  "h1",
			"to_seq":   5,
			"has_more": false,
		}, nil
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 1 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if len(page.Items) != 1 || page.Items[0].ID != "rewound" || page.ToSeq == nil || *page.ToSeq != 5 {
		t.Fatalf("rewind fallback page = %+v", page)
	}
}

func TestHistoryDeltaClearFloorSeqFallsBackToFullRead(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	floor := 7
	cleared := deltaNewItem(7, "after clear")
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			return map[string]any{
				"items":           []proto.Item{cleared},
				"history":         "h1",
				"from_seq":        *p.After,
				"to_seq":          7,
				"has_more":        false,
				"more_after":      false,
				"clear_floor_seq": floor,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":           []proto.Item{cleared},
			"history":         "h1",
			"to_seq":          7,
			"has_more":        false,
			"clear_floor_seq": floor,
		}, nil
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 1 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if page.ClearFloorSeq == nil || *page.ClearFloorSeq != floor || len(page.Items) != 1 || page.Items[0].ID != "i7" {
		t.Fatalf("clear-floor fallback page = %+v", page)
	}
}

func TestHistoryDeltaOverflowFallsBackToFullRead(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	full := proto.Item{ID: "full", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "full page"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			after := *p.After
			return map[string]any{
				"items":      []proto.Item{deltaNewItem(after+1, "more delta")},
				"history":    "h1",
				"from_seq":   after,
				"to_seq":     after + 1,
				"has_more":   false,
				"more_after": true,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{full},
			"history":  "h1",
			"to_seq":   7,
			"has_more": false,
		}, nil
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	deltaCalls := node.deltaCalls()
	if len(deltaCalls) != 2 {
		t.Fatalf("delta calls = %d, want the bounded 2 pages: %+v", len(deltaCalls), deltaCalls)
	}
	if *deltaCalls[0].params.After != 6 || *deltaCalls[1].params.After != 7 {
		t.Fatalf("delta cursors = %d, %d; want 6, 7", *deltaCalls[0].params.After, *deltaCalls[1].params.After)
	}
	if len(node.fullCalls()) != 1 {
		t.Fatalf("full calls = %d, want 1", len(node.fullCalls()))
	}
	if len(page.Items) != 1 || page.Items[0].ID != "full" {
		t.Fatalf("overflow fallback page = %+v", page)
	}
	stored := deltaStored(t, st)
	if stored.TailSeq == nil || *stored.TailSeq != 7 || stored.Revision != 101 || !logread.Covers(stored.Coverage, 0, 7) {
		t.Fatalf("full fallback was not stored after overflow: %+v", stored)
	}
}

type barrierHistoryStore struct {
	*pageStore
	n        int
	mu       sync.Mutex
	arrived  int
	released bool
	release  chan struct{}
}

func (b *barrierHistoryStore) ConversationHistory(ctx context.Context, machine, sid string) (*db.ConversationHistory, error) {
	b.mu.Lock()
	if !b.released {
		b.arrived++
		if b.arrived >= b.n {
			b.released = true
			close(b.release)
		}
	}
	release := b.release
	b.mu.Unlock()
	select {
	case <-release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return b.pageStore.ConversationHistory(ctx, machine, sid)
}

func TestHistoryDeltaSingleflightCoalescesConcurrentReaders(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	const readers = 4
	host.SetStore(&barrierHistoryStore{pageStore: st, n: readers, release: make(chan struct{})})
	gate := make(chan struct{})
	node.setAnswer(func(ctx context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return map[string]any{
			"items":      []proto.Item{deltaNewItem(7, "coalesced")},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     7,
			"has_more":   false,
			"more_after": false,
		}, nil
	})

	var wg sync.WaitGroup
	pages := make([]Page, readers)
	errs := make([]error, readers)
	for i := range readers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pages[i], errs[i] = deltaAnswer(t.Context(), c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
		}(i)
	}
	waitDelta(t, "the first delta RPC", func() bool { return len(node.deltaCalls()) == 1 })
	waitDelta(t, "every reader joining the single flight", func() bool { return deltaGoroutinesWaitingInCatchUp() >= readers-1 })
	if calls := len(node.deltaCalls()); calls != 1 {
		close(gate)
		t.Fatalf("concurrent readers stacked %d delta RPCs, want 1", calls)
	}
	close(gate)
	wg.Wait()
	for i := range readers {
		if errs[i] != nil {
			t.Fatalf("reader %d: %v", i, errs[i])
		}
		if len(pages[i].Items) == 0 || pages[i].Items[len(pages[i].Items)-1].ID != "i7" {
			t.Fatalf("reader %d page = %+v", i, pages[i])
		}
	}
	if calls := len(node.deltaCalls()); calls != 1 {
		t.Fatalf("total delta RPCs = %d, want 1", calls)
	}
	if calls := len(node.fullCalls()); calls != 0 {
		t.Fatalf("full reads = %d, want 0", calls)
	}
	stored := deltaStored(t, st)
	if stored.Revision != 101 || stored.TailSeq == nil || *stored.TailSeq != 7 {
		t.Fatalf("stored after coalesced delta = %+v", stored)
	}
}

func TestHistoryDeltaOfflineFallbackPreserved(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	host.SetDevices(assistantwire.Device{ID: "pc", Online: false, Reachable: false})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		return nil, fmt.Errorf("offline machine was called: %+v", p)
	})

	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.snapshot()) != 0 {
		t.Fatalf("offline read contacted node: %+v", node.snapshot())
	}
	if !page.Partial || !page.Fallback || page.History != "h1" || len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "i6" {
		t.Fatalf("offline fallback page = %+v", page)
	}
}

func TestHistoryBackgroundDeltaSyncCoalescesActiveUpdates(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 100})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		return map[string]any{
			"items":      []proto.Item{deltaNewItem(7, "background")},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     7,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	c.Signal("pc", "sessions.revs", json.RawMessage(`{"revs":{"s1":101}}`))
	for range 4 {
		c.Signal("pc", "session.items", json.RawMessage(`{"session_id":"s1"}`))
	}
	waitDelta(t, "background delta sync", func() bool {
		h, err := st.ConversationHistory(t.Context(), "pc", "s1")
		return err == nil && h != nil && h.Revision == 101 && h.TailSeq != nil && *h.TailSeq == 7 && !c.Dirty("pc", "s1")
	})
	deltaCalls := node.deltaCalls()
	if len(deltaCalls) != 1 {
		t.Fatalf("background delta calls = %d, want 1 coalesced call: %+v", len(deltaCalls), deltaCalls)
	}
	p := deltaCalls[0].params
	if p.After == nil || *p.After != 6 || !p.LazyImages || p.Limit <= 0 || p.Limit > 500 {
		t.Fatalf("background delta params = %+v", p)
	}
	if len(node.fullCalls()) != 0 {
		t.Fatalf("background sync did a full read: %+v", node.fullCalls())
	}
}

func TestHistoryBackgroundDeltaSyncRespectsPressureGuard(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 100})
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC).UnixNano())
	UseClock(c, func() time.Time { return time.Unix(0, clock.Load()) })
	for range 3 {
		c.history.pressure.Failed(c.historyNow())
	}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		return map[string]any{
			"items":      []proto.Item{deltaNewItem(7, "after pressure")},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     7,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	c.Signal("pc", "sessions.revs", json.RawMessage(`{"revs":{"s1":101}}`))
	waitDeltaWorkerIdle(t, c)
	if calls := len(node.deltaCalls()); calls != 0 {
		t.Fatalf("background delta bypassed pressure hold: %d calls", calls)
	}
	clock.Store(clock.Load() + int64(31*time.Second))
	c.Signal("pc", "session.items", json.RawMessage(`{"session_id":"s1"}`))
	waitDelta(t, "delta after pressure ended", func() bool {
		h, err := st.ConversationHistory(t.Context(), "pc", "s1")
		return err == nil && h != nil && h.TailSeq != nil && *h.TailSeq == 7
	})
	if calls := len(node.deltaCalls()); calls != 1 {
		t.Fatalf("delta calls after pressure ended = %d, want 1", calls)
	}
}

func TestHistoryDeltaTwoBoundedPagesPersistAndServeFromPostgres(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		after := *p.After
		more := after == 6
		return map[string]any{
			"items":      []proto.Item{deltaNewItem(after+1, "delta page")},
			"history":    "h1",
			"from_seq":   after,
			"to_seq":     after + 1,
			"has_more":   false,
			"more_after": more,
		}, nil
	})
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	deltaCalls := node.deltaCalls()
	if len(deltaCalls) != 2 || *deltaCalls[0].params.After != 6 || *deltaCalls[1].params.After != 7 {
		t.Fatalf("delta calls = %+v", deltaCalls)
	}
	if len(node.fullCalls()) != 0 {
		t.Fatalf("full reads = %d, want 0", len(node.fullCalls()))
	}
	if len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "i8" {
		t.Fatalf("two-page delta page = %+v", page)
	}
	stored := deltaStored(t, st)
	if stored.Revision != 101 || stored.TailSeq == nil || *stored.TailSeq != 8 || !logread.Covers(stored.Coverage, 0, 8) {
		t.Fatalf("stored two-page delta = %+v", stored)
	}
}

func TestHistoryDeltaInsufficientTurnsCoverageFallsBackToFullRead(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	items := deltaItems(6)
	if err := st.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "pc", SessionID: "s1", History: "h1", Revision: 100,
		FromSeq: 4, ThroughSeq: 6, Tail: true, Items: items[3:],
	}); err != nil {
		t.Fatal(err)
	}
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	full := proto.Item{ID: "full", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "full page"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			return map[string]any{
				"items":      []proto.Item{deltaNewItem(7, "tail delta")},
				"history":    "h1",
				"from_seq":   *p.After,
				"to_seq":     7,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{full},
			"history":  "h1",
			"to_seq":   7,
			"has_more": false,
		}, nil
	})
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 1 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if len(page.Items) != 1 || page.Items[0].ID != "full" {
		t.Fatalf("insufficient-coverage fallback page = %+v", page)
	}
}

func TestHistoryBackgroundDeltaSyncFailureRecordsRetryBackoff(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		return nil, errors.New("node unavailable")
	})
	c.Signal("pc", "sessions.revs", json.RawMessage(`{"revs":{"s1":101}}`))
	waitDelta(t, "background failure backoff", func() bool { return Retrying(c, "pc", "s1") })
	waitDeltaWorkerIdle(t, c)
	if calls := len(node.deltaCalls()); calls != 1 {
		t.Fatalf("background failure delta calls = %d, want 1", calls)
	}
	c.promptDeltaSync([]searchKey{{machine: "pc", session: "s1"}})
	waitDeltaWorkerIdle(t, c)
	if calls := len(node.deltaCalls()); calls != 1 {
		t.Fatalf("background sync bypassed retry backoff: %d delta calls", calls)
	}
	stored := deltaStored(t, st)
	if stored.TailSeq == nil || *stored.TailSeq != 6 || stored.Revision != 100 {
		t.Fatalf("failed background delta changed history: %+v", stored)
	}
}

func TestHistoryDeltaTruncatedItemUpgradesBehindAnswer(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	const fullText = "the whole answer, recovered after the delta"
	gate := make(chan struct{})
	var upgrades atomic.Int32
	node.setItemAnswer(func(ctx context.Context, p Params) (any, error) {
		if p.ItemID != "i7" {
			return nil, fmt.Errorf("unexpected item %q", p.ItemID)
		}
		upgrades.Add(1)
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return proto.Item{ID: "i7", Seq: 7, Role: "assistant", Kind: proto.KindText, Text: fullText}, nil
	})
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		if *p.After == 6 && p.Limit > 1 {
			return map[string]any{
				"items":      []proto.Item{{ID: "i7", Seq: 7, Role: "assistant", Kind: proto.KindText, Text: "cut", FullSize: len(fullText)}},
				"history":    "h1",
				"from_seq":   6,
				"to_seq":     7,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		// Generation probe after the background payload upgrade.
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	stored := make(chan error, 1)
	OnStored(c, func(err error) { stored <- err })
	type answer struct {
		page Page
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		page, err := deltaAnswer(t.Context(), c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
		answered <- answer{page: page, err: err}
	}()
	var got answer
	select {
	case got = <-answered:
	case <-time.After(2 * time.Second):
		close(gate)
		t.Fatal("delta read waited for its full-text item upgrade")
	}
	if got.err != nil {
		close(gate)
		t.Fatal(got.err)
	}
	if len(got.page.Items) == 0 || got.page.Items[len(got.page.Items)-1].ID != "i7" {
		close(gate)
		t.Fatalf("truncated delta page = %+v", got.page)
	}
	waitDelta(t, "the background item upgrade", func() bool { return upgrades.Load() == 1 })
	callsBefore := len(node.deltaCalls())
	second := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(second.Items) == 0 || second.Items[len(second.Items)-1].ID != "i7" {
		close(gate)
		t.Fatalf("second read page = %+v", second)
	}
	if after := len(node.deltaCalls()); after != callsBefore {
		close(gate)
		t.Fatalf("second read contacted node: %d -> %d delta calls", callsBefore, after)
	}
	if upgrades.Load() != 1 {
		close(gate)
		t.Fatalf("second read started another store: %d upgrades", upgrades.Load())
	}
	close(gate)
	select {
	case err := <-stored:
		if err != nil {
			t.Fatalf("background upgrade store: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("background upgrade never stored")
	}
	if persisting := Storing(c); persisting != 0 {
		t.Fatalf("%d stores still marked running", persisting)
	}
	st.mu.Lock()
	complete := false
	for _, row := range st.items[searchKey{"pc", "s1"}] {
		if row.Item.ID == "i7" && row.Complete && row.Item.Text == fullText {
			complete = true
			break
		}
	}
	st.mu.Unlock()
	if !complete {
		t.Fatal("upgraded complete item was not stored")
	}
	h := deltaStored(t, st)
	if h.TailSeq == nil || *h.TailSeq != 7 || h.Revision != 101 {
		t.Fatalf("upgrade moved the stored tail or revision: %+v", h)
	}
}

// summaryStore is pageStore plus conversation_histories' summary_known behavior: a page with a compaction boundary
// clears the stored summary, and PutConversationSummary stores a known one.
type summaryStore struct {
	*pageStore
	smu       sync.Mutex
	summary   map[searchKey]string
	known     map[searchKey]bool
	positions map[searchKey]map[string]int
}

func newSummaryStore(base *pageStore) *summaryStore {
	return &summaryStore{
		pageStore: base, summary: map[searchKey]string{}, known: map[searchKey]bool{},
		positions: map[searchKey]map[string]int{},
	}
}

func (s *summaryStore) PutConversationPage(ctx context.Context, p db.ConversationPage) error {
	if err := s.pageStore.PutConversationPage(ctx, p); err != nil {
		return err
	}
	counts := map[int]int{}
	s.smu.Lock()
	k := searchKey{p.MachineID, p.SessionID}
	if s.positions[k] == nil {
		s.positions[k] = map[string]int{}
	}
	for _, it := range p.Items {
		s.positions[k][it.ID] = counts[it.Seq]
		counts[it.Seq]++
		if it.Compact != nil {
			s.summary[k], s.known[k] = "", false
		}
	}
	s.smu.Unlock()
	return nil
}

func (s *summaryStore) position(machine, sid, itemID string) (int, bool) {
	s.smu.Lock()
	defer s.smu.Unlock()
	pos, ok := s.positions[searchKey{machine, sid}][itemID]
	return pos, ok
}

func (s *summaryStore) PutConversationSummary(ctx context.Context, machine, sid, history string, revision int64, summary string) error {
	h, err := s.pageStore.ConversationHistory(ctx, machine, sid)
	if err != nil {
		return err
	}
	if h == nil || h.History != history || h.Revision != revision {
		return db.ErrConversationHistoryChanged
	}
	s.smu.Lock()
	k := searchKey{machine, sid}
	s.summary[k], s.known[k] = summary, true
	s.smu.Unlock()
	return nil
}

func (s *summaryStore) PutConversationSummaryAtTail(ctx context.Context, machine, sid, history string, revision int64, tail int, summary string) error {
	h, err := s.pageStore.ConversationHistory(ctx, machine, sid)
	if err != nil {
		return err
	}
	if h == nil || h.History != history || h.Revision != revision || h.TailSeq == nil || *h.TailSeq != tail {
		return db.ErrConversationHistoryChanged
	}
	s.smu.Lock()
	k := searchKey{machine, sid}
	s.summary[k], s.known[k] = summary, true
	s.smu.Unlock()
	return nil
}

func (s *summaryStore) ConversationHistory(ctx context.Context, machine, sid string) (*db.ConversationHistory, error) {
	h, err := s.pageStore.ConversationHistory(ctx, machine, sid)
	if h == nil || err != nil {
		return h, err
	}
	s.smu.Lock()
	k := searchKey{machine, sid}
	h.Summary, h.SummaryKnown = s.summary[k], s.known[k]
	s.smu.Unlock()
	return h, nil
}

func TestHistoryDeltaCompactRefreshSummary(t *testing.T) {
	c, host, node, base := newDeltaFixture(t)
	st := newSummaryStore(base)
	host.SetStore(st)
	seedDeltaHistory(t, base, deltaItems(6), 100)
	if err := st.PutConversationSummary(t.Context(), "pc", "s1", "h1", 100, "old summary"); err != nil {
		t.Fatal(err)
	}
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	compact := proto.Item{ID: "compact-1", Seq: 7, Role: "system", Kind: "compact_boundary", Compact: &proto.Compact{Trigger: "auto"}}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, fmt.Errorf("full unfolded read requested: %+v", p)
		}
		if *p.After == 6 && p.Limit > 1 {
			return map[string]any{
				"items":      []proto.Item{compact},
				"history":    "h1",
				"from_seq":   6,
				"to_seq":     7,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	node.setHandoffAnswer(func(context.Context, Params) (any, error) {
		return map[string]any{"summary": "refreshed summary"}, nil
	})
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "compact-1" {
		t.Fatalf("compact delta page = %+v", page)
	}
	h := deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "refreshed summary" {
		t.Fatalf("summary not refreshed after compact delta: %+v", h)
	}
	if node.handoffCalls() != 1 {
		t.Fatalf("handoff summary calls = %d, want 1", node.handoffCalls())
	}
	host.SetDevices(assistantwire.Device{ID: "pc", Online: false, Reachable: false})
	raw, handled, err := c.Answer(t.Context(), "pc", assistantwire.DeviceAssistantHandoff, json.RawMessage(`{"session_id":"s1"}`))
	if err != nil || !handled {
		t.Fatalf("offline handoff: handled=%v err=%v", handled, err)
	}
	var handoff historyHandoffAnswer
	if err := json.Unmarshal(raw, &handoff); err != nil || handoff.Summary != "refreshed summary" {
		t.Fatalf("offline handoff body = %s, err %v", raw, err)
	}
}

func TestHistoryDeltaSourceFailureFallsBackToFullRead(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	full := proto.Item{ID: "full", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "full page"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			return nil, errors.New("delta read timed out")
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{full},
			"history":  "h1",
			"to_seq":   7,
			"has_more": false,
		}, nil
	})
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 1 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if len(page.Items) != 1 || page.Items[0].ID != "full" {
		t.Fatalf("delta failure fallback page = %+v", page)
	}
}

func TestHistoryDeltaTailFenceRejectsRegression(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	full := proto.Item{ID: "full", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "full page"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			// A concurrent writer committed a newer tail while this delta was in flight.
			if err := st.PutConversationPage(t.Context(), db.ConversationPage{
				MachineID: "pc", SessionID: "s1", History: "h1", Revision: 101,
				FromSeq: 7, ThroughSeq: 8, Tail: true, Items: []proto.Item{deltaNewItem(8, "newer")},
			}); err != nil {
				return nil, err
			}
			return map[string]any{
				"items":      []proto.Item{deltaNewItem(7, "older delta")},
				"history":    "h1",
				"from_seq":   *p.After,
				"to_seq":     7,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{full},
			"history":  "h1",
			"to_seq":   8,
			"has_more": false,
		}, nil
	})
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 1 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if len(page.Items) != 1 || page.Items[0].ID != "full" {
		t.Fatalf("tail fence fallback page = %+v", page)
	}
	h := deltaStored(t, st)
	if h.TailSeq == nil || *h.TailSeq != 8 {
		t.Fatalf("delta lowered stored tail: %+v", h)
	}
}

func TestHistoryDeltaPersistingGateFallback(t *testing.T) {
	c, host, node, st := newDeltaFixture(t)
	seedDeltaHistory(t, st, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	full := proto.Item{ID: "full", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "full page"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			return map[string]any{
				"items":      []proto.Item{deltaNewItem(7, "delta")},
				"history":    "h1",
				"from_seq":   *p.After,
				"to_seq":     7,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{full},
			"history":  "h1",
			"to_seq":   7,
			"has_more": false,
		}, nil
	})
	release, ok := c.history.persisting.TryAcquire(searchKey{"pc", "s1"})
	if !ok {
		t.Fatal("could not hold the persistence gate")
	}
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	release(nil)
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 1 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if len(page.Items) != 1 || page.Items[0].ID != "full" {
		t.Fatalf("busy-gate fallback page = %+v", page)
	}
	h := deltaStored(t, st)
	if h.Revision != 100 || h.TailSeq == nil || *h.TailSeq != 6 {
		t.Fatalf("busy gate did not fence delta persistence: %+v", h)
	}
}

// staleTailReadStore returns a fixed stale snapshot for ConversationHistory while keeping the real writes, so a
// delta's pre-read cannot see a concurrent advance that already reached PutConversationPage.
type staleTailReadStore struct {
	*pageStore
	stale *db.ConversationHistory
}

func (s *staleTailReadStore) ConversationHistory(context.Context, string, string) (*db.ConversationHistory, error) {
	cp := *s.stale
	if s.stale.TailSeq != nil {
		v := *s.stale.TailSeq
		cp.TailSeq = &v
	}
	return &cp, nil
}

func TestHistoryDeltaObservedTailFenceRejectsConcurrentAdvance(t *testing.T) {
	c, host, node, base := newDeltaFixture(t)
	seedDeltaHistory(t, base, deltaItems(6), 100)
	stale, err := base.ConversationHistory(t.Context(), "pc", "s1")
	if err != nil || stale == nil {
		t.Fatalf("seed history: %+v %v", stale, err)
	}
	// A concurrent writer already advanced the same generation/revision tail past the snapshot this delta observed.
	if err := base.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "pc", SessionID: "s1", History: "h1", Revision: 101,
		FromSeq: 7, ThroughSeq: 8, Tail: true, Items: []proto.Item{deltaNewItem(8, "concurrent newer")},
	}); err != nil {
		t.Fatal(err)
	}
	host.SetStore(&staleTailReadStore{pageStore: base, stale: stale})
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	full := proto.Item{ID: "full", Seq: 1, Role: "assistant", Kind: proto.KindText, Text: "full page"}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After != nil {
			return map[string]any{
				"items":      []proto.Item{deltaNewItem(7, "older delta")},
				"history":    "h1",
				"from_seq":   *p.After,
				"to_seq":     7,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		if p.Turns != 2 {
			return nil, fmt.Errorf("full read without turns=2: %+v", p)
		}
		return map[string]any{
			"items":    []proto.Item{full},
			"history":  "h1",
			"to_seq":   8,
			"has_more": false,
		}, nil
	})
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(node.deltaCalls()) != 1 || len(node.fullCalls()) != 1 {
		t.Fatalf("node calls: delta=%d full=%d", len(node.deltaCalls()), len(node.fullCalls()))
	}
	if len(page.Items) != 1 || page.Items[0].ID != "full" {
		t.Fatalf("observed-fence fallback page = %+v", page)
	}
	h, err := base.ConversationHistory(t.Context(), "pc", "s1")
	if err != nil || h == nil || h.TailSeq == nil || *h.TailSeq != 8 || h.Revision != 101 {
		t.Fatalf("stale delta lowered stored tail: %+v %v", h, err)
	}
}

func TestHistoryDeltaCompactSummaryFailureKeepsCommittedPage(t *testing.T) {
	c, host, node, base := newDeltaFixture(t)
	st := newSummaryStore(base)
	host.SetStore(st)
	seedDeltaHistory(t, base, deltaItems(6), 100)
	if err := st.PutConversationSummary(t.Context(), "pc", "s1", "h1", 100, "old summary"); err != nil {
		t.Fatal(err)
	}
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	var handoffFail atomic.Bool
	handoffFail.Store(true)
	compact := proto.Item{ID: "compact-1", Seq: 7, Role: "system", Kind: "compact_boundary", Compact: &proto.Compact{Trigger: "auto"}}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, errors.New("full session.items unavailable")
		}
		if *p.After == 6 && p.Limit > 1 {
			return map[string]any{
				"items":      []proto.Item{compact},
				"history":    "h1",
				"from_seq":   6,
				"to_seq":     7,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	node.setHandoffAnswer(func(context.Context, Params) (any, error) {
		if handoffFail.Load() {
			return nil, errors.New("handoff unavailable")
		}
		return map[string]any{"summary": "recovered summary"}, nil
	})
	c.MarkChanged("pc", "s1")
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "compact-1" {
		t.Fatalf("compact delta page = %+v", page)
	}
	if len(node.fullCalls()) != 0 {
		t.Fatalf("summary failure caused full fallback read: %+v", node.fullCalls())
	}
	h := deltaStored(t, st)
	if h.TailSeq == nil || *h.TailSeq != 7 || h.Revision != 101 || len(h.Coverage) == 0 {
		t.Fatalf("committed delta lost after summary failure: %+v", h)
	}
	if h.SummaryKnown {
		t.Fatalf("summary unexpectedly known after failed refresh: %+v", h)
	}
	if !c.Dirty("pc", "s1") {
		t.Fatal("summary failure cleared dirty state")
	}
	handoffFail.Store(false)
	if err := c.Sync(t.Context(), st, "pc", proto.Session{SessionID: "s1", Assistant: true, Rev: 101}); err != nil {
		t.Fatalf("background Sync could not rebuild summary: %v", err)
	}
	h = deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "recovered summary" {
		t.Fatalf("subsequent Sync did not rebuild summary: %+v", h)
	}
	if c.Dirty("pc", "s1") {
		t.Fatal("dirty remained after Sync rebuilt summary")
	}
}

func TestHistorySyncEarlyExitRequiresSummaryKnown(t *testing.T) {
	c, host, node, base := newDeltaFixture(t)
	st := newSummaryStore(base)
	host.SetStore(st)
	seedDeltaHistory(t, base, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 100})
	MarkProbed(c, "pc", "s1", time.Now())
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, errors.New("full session.items unavailable")
		}
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	node.setHandoffAnswer(func(context.Context, Params) (any, error) {
		return map[string]any{"summary": "early sync summary"}, nil
	})
	if err := c.Sync(t.Context(), st, "pc", proto.Session{SessionID: "s1", Assistant: true, Rev: 100}); err != nil {
		t.Fatal(err)
	}
	h := deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "early sync summary" {
		t.Fatalf("Sync early-exited with unknown summary: %+v", h)
	}
	if node.handoffCalls() != 1 {
		t.Fatalf("handoff calls = %d, want 1", node.handoffCalls())
	}
}

func TestHistoryDeltaCompactSummarySurvivesPayloadUpgrade(t *testing.T) {
	c, host, node, base := newDeltaFixture(t)
	st := newSummaryStore(base)
	host.SetStore(st)
	seedDeltaHistory(t, base, deltaItems(6), 100)
	if err := st.PutConversationSummary(t.Context(), "pc", "s1", "h1", 100, "old summary"); err != nil {
		t.Fatal(err)
	}
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	const fullText = "the whole upgraded item text"
	gate := make(chan struct{})
	var upgrades atomic.Int32
	node.setItemAnswer(func(ctx context.Context, p Params) (any, error) {
		if p.ItemID != "i8" {
			return nil, fmt.Errorf("unexpected item %q", p.ItemID)
		}
		upgrades.Add(1)
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return proto.Item{ID: "i8", Seq: 8, Role: "assistant", Kind: proto.KindText, Text: fullText}, nil
	})
	compact := proto.Item{ID: "compact-1", Seq: 7, Role: "system", Kind: "compact_boundary", Compact: &proto.Compact{Trigger: "auto"}}
	truncated := proto.Item{ID: "i8", Seq: 8, Role: "assistant", Kind: proto.KindText, Text: "cut", FullSize: len(fullText)}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, errors.New("full session.items unavailable")
		}
		if *p.After == 6 && p.Limit > 1 {
			return map[string]any{
				"items":      []proto.Item{compact, truncated},
				"history":    "h1",
				"from_seq":   6,
				"to_seq":     8,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	node.setHandoffAnswer(func(context.Context, Params) (any, error) {
		return map[string]any{"summary": "refreshed summary"}, nil
	})
	stored := make(chan error, 1)
	OnStored(c, func(err error) { stored <- err })
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "i8" {
		t.Fatalf("compact delta page = %+v", page)
	}
	h := deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "refreshed summary" {
		t.Fatalf("summary not refreshed before payload upgrade: %+v", h)
	}
	waitDelta(t, "the background payload upgrade", func() bool { return upgrades.Load() == 1 })
	close(gate)
	select {
	case err := <-stored:
		if err != nil {
			t.Fatalf("payload upgrade store: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("payload upgrade never stored")
	}
	h = deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "refreshed summary" {
		t.Fatalf("payload upgrade cleared refreshed summary: %+v", h)
	}
}

func TestHistorySyncHandoffFailureBacksOff(t *testing.T) {
	c, host, node, base := newDeltaFixture(t)
	st := newSummaryStore(base)
	host.SetStore(st)
	seedDeltaHistory(t, base, deltaItems(6), 100)
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 100})
	var clock atomic.Int64
	clock.Store(time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC).UnixNano())
	UseClock(c, func() time.Time { return time.Unix(0, clock.Load()) })
	MarkProbed(c, "pc", "s1", time.Unix(0, clock.Load()))
	var handoffFail atomic.Bool
	handoffFail.Store(true)
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, errors.New("full session.items unavailable")
		}
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	node.setHandoffAnswer(func(context.Context, Params) (any, error) {
		if handoffFail.Load() {
			return nil, errors.New("handoff unavailable")
		}
		return map[string]any{"summary": "recovered summary"}, nil
	})
	sess := proto.Session{SessionID: "s1", Assistant: true, Rev: 100}
	if err := c.Sync(t.Context(), st, "pc", sess); err != nil {
		t.Fatalf("optional summary failure failed Sync: %v", err)
	}
	if !Retrying(c, "pc", "s1") {
		t.Fatal("failed summary rebuild did not install retry backoff")
	}
	handoffs, reads := node.handoffCalls(), len(node.deltaCalls())
	if handoffs != 1 || reads != 1 {
		t.Fatalf("first Sync calls: handoff=%d reads=%d, want 1/1", handoffs, reads)
	}
	if err := c.Sync(t.Context(), st, "pc", sess); err != nil {
		t.Fatal(err)
	}
	if node.handoffCalls() != handoffs || len(node.deltaCalls()) != reads {
		t.Fatalf("backed-off Sync read the source again: handoff %d->%d reads %d->%d",
			handoffs, node.handoffCalls(), reads, len(node.deltaCalls()))
	}
	handoffFail.Store(false)
	clock.Store(clock.Load() + int64(2*time.Minute))
	if err := c.Sync(t.Context(), st, "pc", sess); err != nil {
		t.Fatal(err)
	}
	h := deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "recovered summary" {
		t.Fatalf("summary not rebuilt after backoff: %+v", h)
	}
	if Retrying(c, "pc", "s1") {
		t.Fatal("retry backoff remained after summary recovered")
	}
}

func TestHistoryDeltaUpgradePreservesSameSeqPositions(t *testing.T) {
	c, host, node, base := newDeltaFixture(t)
	st := newSummaryStore(base)
	host.SetStore(st)
	seedDeltaHistory(t, base, deltaItems(6), 100)
	if err := st.PutConversationSummary(t.Context(), "pc", "s1", "h1", 100, "old summary"); err != nil {
		t.Fatal(err)
	}
	host.setSession(proto.Session{SessionID: "s1", Assistant: true, Rev: 101})
	const fullText = "the full second block text"
	gate := make(chan struct{})
	var upgrades atomic.Int32
	node.setItemAnswer(func(ctx context.Context, p Params) (any, error) {
		if p.ItemID != "block-2" {
			return nil, fmt.Errorf("unexpected item %q", p.ItemID)
		}
		upgrades.Add(1)
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return proto.Item{ID: "block-2", Seq: 8, Role: "assistant", Kind: proto.KindText, Text: fullText}, nil
	})
	compact := proto.Item{ID: "compact-1", Seq: 7, Role: "system", Kind: "compact_boundary", Compact: &proto.Compact{Trigger: "auto"}}
	first := proto.Item{ID: "block-1", Seq: 8, Role: "assistant", Kind: proto.KindText, Text: "complete first block"}
	second := proto.Item{ID: "block-2", Seq: 8, Role: "assistant", Kind: proto.KindText, Text: "cut", FullSize: len(fullText)}
	node.setAnswer(func(_ context.Context, p Params) (any, error) {
		if p.After == nil {
			return nil, errors.New("full session.items unavailable")
		}
		if *p.After == 6 && p.Limit > 1 {
			return map[string]any{
				"items":      []proto.Item{compact, first, second},
				"history":    "h1",
				"from_seq":   6,
				"to_seq":     8,
				"has_more":   false,
				"more_after": false,
			}, nil
		}
		return map[string]any{
			"items":      []proto.Item{},
			"history":    "h1",
			"from_seq":   *p.After,
			"to_seq":     *p.After,
			"has_more":   false,
			"more_after": false,
		}, nil
	})
	node.setHandoffAnswer(func(context.Context, Params) (any, error) {
		return map[string]any{"summary": "refreshed summary"}, nil
	})
	stored := make(chan error, 1)
	OnStored(c, func(err error) { stored <- err })
	page := deltaAnswerT(t, c, map[string]any{"session_id": "s1", "turns": 2, "lazy_images": true})
	if len(page.Items) == 0 || page.Items[len(page.Items)-1].ID != "block-2" {
		t.Fatalf("delta page = %+v", page)
	}
	h := deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "refreshed summary" {
		t.Fatalf("summary not refreshed before upgrade: %+v", h)
	}
	checkPositions := func(when string) {
		t.Helper()
		firstPos, firstOK := st.position("pc", "s1", "block-1")
		secondPos, secondOK := st.position("pc", "s1", "block-2")
		if !firstOK || !secondOK || firstPos != 0 || secondPos != 1 {
			t.Fatalf("%s positions: block-1=%d(%v) block-2=%d(%v), want 0 and 1", when, firstPos, firstOK, secondPos, secondOK)
		}
	}
	checkPositions("before upgrade")
	waitDelta(t, "the background payload upgrade", func() bool { return upgrades.Load() == 1 })
	close(gate)
	select {
	case err := <-stored:
		if err != nil {
			t.Fatalf("payload upgrade store: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("payload upgrade never stored")
	}
	checkPositions("after upgrade")
	h = deltaStored(t, st)
	if !h.SummaryKnown || h.Summary != "refreshed summary" {
		t.Fatalf("payload upgrade cleared refreshed summary: %+v", h)
	}
}
