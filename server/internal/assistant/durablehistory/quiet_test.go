package durablehistory

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/histguard"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// pageStore keeps durable history's pages in memory, its settings in platformtest's MemStore, and answers the origin
// book from origins.
type pageStore struct {
	*platformtest.MemStore
	mu      sync.Mutex
	history map[searchKey]*db.ConversationHistory
	items   map[searchKey][]logwire.Item
	origins map[string]db.ConversationOrigin
}

func newPageStore() *pageStore {
	return &pageStore{MemStore: &platformtest.MemStore{}, history: map[searchKey]*db.ConversationHistory{},
		items: map[searchKey][]logwire.Item{}, origins: map[string]db.ConversationOrigin{}}
}

func (m *pageStore) ConversationHistory(_ context.Context, machine, sid string) (*db.ConversationHistory, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.history[searchKey{machine, sid}]
	if h == nil {
		return nil, nil
	}
	cp := *h
	cp.Coverage = slices.Clone(h.Coverage)
	return &cp, nil
}

func (m *pageStore) PutConversationPage(_ context.Context, p db.ConversationPage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := searchKey{p.MachineID, p.SessionID}
	h := m.history[k]
	if h != nil && h.History == p.History && h.TailSeq != nil {
		if p.ObservedTailSeq != nil && *h.TailSeq > *p.ObservedTailSeq {
			return db.ErrConversationHistoryChanged
		}
		if p.Tail && p.ThroughSeq < *h.TailSeq {
			return db.ErrConversationHistoryChanged
		}
	}
	if h == nil || h.History != p.History {
		h = &db.ConversationHistory{MachineID: p.MachineID, SessionID: p.SessionID, History: p.History}
		m.history[k], m.items[k] = h, nil
	}
	var add logwire.Range
	add.From, add.Through = p.FromSeq, p.ThroughSeq
	h.Revision, h.Coverage = p.Revision, logread.MergeRanges(h.Coverage, add)
	if p.Tail {
		end := p.ThroughSeq
		h.TailSeq = &end
	}
	for _, it := range p.Items {
		row, err := logread.Bound(it)
		if err != nil {
			return err
		}
		m.items[k] = append(m.items[k], row)
	}
	sort.Slice(m.items[k], func(i, j int) bool { return m.items[k][i].Item.Seq < m.items[k][j].Item.Seq })
	return nil
}

func (m *pageStore) ConversationItems(_ context.Context, machine, sid, history string, from, through, limit int, newest bool) ([]logwire.Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []logwire.Item
	for _, row := range m.items[searchKey{machine, sid}] {
		if row.Item.Seq > from && row.Item.Seq <= through {
			out = append(out, row)
		}
	}
	if len(out) > limit {
		if newest {
			out = out[len(out)-limit:]
		} else {
			out = out[:limit]
		}
	}
	return out, nil
}

func (m *pageStore) ConversationItem(context.Context, string, string, string, string) (*logwire.Item, error) {
	return nil, nil
}

func (m *pageStore) PutConversationSummary(_ context.Context, machine, sid, history string, revision int64, summary string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h := m.history[searchKey{machine, sid}]; h != nil && h.History == history {
		h.Revision, h.Summary, h.SummaryKnown = revision, summary, true
	}
	return nil
}

func (m *pageStore) ConversationHistoryStats(context.Context) (db.ConversationHistoryStats, error) {
	return db.ConversationHistoryStats{}, nil
}

func (m *pageStore) ConversationOrigins(context.Context) (map[string]db.ConversationOrigin, error) {
	return m.origins, nil
}
func (m *pageStore) ConversationTitles(context.Context) (map[string]string, error) { return nil, nil }
func (m *pageStore) ConversationSpaces(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (m *pageStore) SearchLastActivity(context.Context) (map[string]time.Time, error) {
	return nil, nil
}

// stored says which of ids durable history holds a copy of on machine.
func (m *pageStore) stored(machine string, ids ...string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, id := range ids {
		if m.history[searchKey{machine, id}] != nil {
			out = append(out, id)
		}
	}
	return out
}

// quietHost is fakeHost with machines that list listed and judge a conversation they list no more by its history
// scan's row, as the root package does (its assistant mark, no pane).
type quietHost struct {
	fakeHost
	c      *Component
	listed []proto.Session
}

func (h *quietHost) ListedSessions(context.Context, string) ([]proto.Session, bool) {
	return h.listed, true
}
func (h *quietHost) Eligible(_ context.Context, machine, sid string) bool {
	row, ok := h.c.Quiet(machine, sid)
	return ok && row.Assistant && row.PaneID == ""
}

// quietNode answers a machine's history scan with scan and each conversation's page with two items, counting both.
type quietNode struct {
	mu          sync.Mutex
	scan        []proto.Session
	scans       int
	pages       map[string]int
	transcripts map[string]bool // false: the transcript is gone (not_found)
}

func (n *quietNode) answer(_ context.Context, _, method string, params any) (any, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if method == "sessions.history" {
		n.scans++
		return map[string]any{"rows": n.scan, "complete": true}, nil
	}
	raw, _ := json.Marshal(params)
	var p Params
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if gone, known := n.transcripts[p.SessionID]; known && !gone {
		return nil, &rpc.Error{Code: "not_found", Message: "no transcript"}
	}
	switch method {
	case assistantwire.DeviceSessionItems:
		n.pages[p.SessionID]++
		at := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
		items := []proto.Item{
			{ID: p.SessionID + "-u", Seq: 1, Role: "user", Kind: proto.KindText, Text: "a question", TS: at},
			{ID: p.SessionID + "-a", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "an answer", TS: at.Add(time.Minute)},
		}
		after := intValue(p.After)
		kept := []proto.Item{}
		for _, it := range items {
			if it.Seq > after {
				kept = append(kept, it)
			}
		}
		end := max(after, 2)
		history := "h-" + p.SessionID
		if strings.HasPrefix(p.SessionID, "nogen-") {
			history = "" // a runtime that keeps no history generation
		}
		return map[string]any{"items": kept, "history": history, "from_seq": after, "to_seq": end}, nil
	case assistantwire.DeviceAssistantHandoff:
		return map[string]any{"summary": "a summary"}, nil
	}
	return nil, errors.New("unexpected call " + method)
}

func quietFixture(t *testing.T) (*Component, *quietHost, *quietNode, *pageStore) {
	t.Helper()
	base := platformtest.NewBase(t)
	st := newPageStore()
	base.SetStore(st)
	base.SetDevices(assistantwire.Device{ID: "pc", Online: true})
	node := &quietNode{pages: map[string]int{}, transcripts: map[string]bool{}}
	base.HandleCalls(node.answer)
	h := &quietHost{fakeHost: fakeHost{base}}
	h.c = New(h)
	return h.c, h, node, st
}

func TestSweepCopiesQuietConversationsOldestFirstAndBounded(t *testing.T) {
	c, h, node, st := quietFixture(t)
	ctx := t.Context()
	now := time.Now()
	h.listed = []proto.Session{{SessionID: "listed-chat", Assistant: true, Rev: 7}}
	quiet := []string{"quiet-1", "quiet-2", "quiet-3", "quiet-4", "quiet-5", "quiet-6"} // the longest quiet first
	for i, id := range quiet {
		node.scan = append(node.scan, proto.Session{SessionID: id, Assistant: true, Rev: 40, Cwd: "/home/example/.persona/assistant",
			UpdatedAt: now.Add(time.Duration(i-30) * 24 * time.Hour)})
	}
	slices.Reverse(node.scan) // the scan's own order is no matter
	node.scan = append(node.scan,
		proto.Session{SessionID: "listed-chat", Assistant: true, Rev: 7},
		proto.Session{SessionID: "health-chat", Assistant: true, Rev: 40, Cwd: identity.HealthDir("/home/example"), Space: identity.SpaceHealth},
		proto.Session{SessionID: "pane-agent", Assistant: true, PaneID: "%3", Rev: 40},
		proto.Session{SessionID: "coding-agent", Rev: 40, Cwd: "/home/example/code"})

	c.Sweep(ctx, st)
	all := append(slices.Clone(quiet), "health-chat", "pane-agent", "coding-agent")
	if got := st.stored("pc", all...); !slices.Equal(got, quiet[:quietReadsPerSweep]) {
		t.Fatalf("first sweep stored %v, want the %d quiet the longest", got, quietReadsPerSweep)
	}
	if got := st.stored("pc", "listed-chat"); len(got) != 1 {
		t.Fatal("the listed conversation is kept as before")
	}
	for id, want := range map[string]bool{"quiet-6": true, "listed-chat": false, "health-chat": false, "pane-agent": false} {
		if _, ok := c.Quiet("pc", id); ok != want {
			t.Errorf("Quiet(%s) = %v, want %v", id, ok, want)
		}
	}
	c.Sweep(ctx, st)
	if got := st.stored("pc", all...); !slices.Equal(got, quiet) {
		t.Fatalf("second sweep stored %v, want every quiet assistant conversation and no other", got)
	}
	if node.scans != 1 {
		t.Fatalf("the history scan was read %d times, want once while what it found waits", node.scans)
	}

	// An hour on, the scan is read again; what is stored whole at the same revision is read from no source again.
	pages := node.pages["quiet-1"]
	UseClock(c, func() time.Time { return now.Add(quietScanEvery + time.Minute) })
	c.Sweep(ctx, st)
	c.Sweep(ctx, st)
	if node.scans != 2 || node.pages["quiet-1"] != pages {
		t.Fatalf("rescan: %d scans, quiet-1 read %d times after %d", node.scans, node.pages["quiet-1"], pages)
	}

	// Only logical conversations' sources are kept while durable history is off: no quiet work.
	UseClock(c, func() time.Time { return now.Add(3 * quietScanEvery) })
	c.Sweep(context.WithValue(ctx, histguard.LogicalHistoryOnlyKey{}, true), st)
	if node.scans != 2 {
		t.Fatal("a logical-only sweep read the history scan")
	}
}

// A quiet conversation whose source keeps no history generation has nothing to store: a later scan reads it no more.
func TestSweepLeavesAQuietSourceWithoutHistoryGenerationAtItsRevision(t *testing.T) {
	c, _, node, st := quietFixture(t)
	now := time.Now()
	node.scan = []proto.Session{{SessionID: "nogen-chat", Assistant: true, Rev: 40}}
	c.Sweep(t.Context(), st)
	UseClock(c, func() time.Time { return now.Add(quietScanEvery + time.Minute) })
	c.Sweep(t.Context(), st)
	if node.scans != 2 || node.pages["nogen-chat"] != 1 || len(st.stored("pc", "nogen-chat")) != 0 {
		t.Fatalf("%d scans, %d reads of nogen-chat, stored %v; want 2 scans, one read and nothing stored",
			node.scans, node.pages["nogen-chat"], st.stored("pc", "nogen-chat"))
	}
}

func TestQuietConversationIsImportedOnReadAndServedOnceItsTranscriptIsGone(t *testing.T) {
	c, _, node, st := quietFixture(t)
	ctx := t.Context()
	node.scan = []proto.Session{{SessionID: "quiet-chat", Assistant: true, Rev: 40}}
	st.origins["quiet-chat"] = db.ConversationOrigin{MachineID: "pc", Origin: "user"}
	st.origins["never-read"] = db.ConversationOrigin{MachineID: "pc", Origin: "user"}
	c.quietScan(ctx, "pc", nil) // found by the scan, not yet copied
	stored := make(chan error, 1)
	OnStored(c, func(err error) { stored <- err })
	raw := json.RawMessage(`{"session_id":"quiet-chat","after_seq":0,"lazy_images":true}`)
	if _, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw); !handled || err != nil {
		t.Fatalf("read of a quiet conversation: handled %v, %v", handled, err)
	}
	if err := <-stored; err != nil {
		t.Fatalf("store of what the reader fetched: %v", err)
	}

	// Claude Code deleted the transcript: the node answers not_found, and reads answer from the copy.
	node.mu.Lock()
	node.transcripts["quiet-chat"] = false
	node.mu.Unlock()
	out, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw)
	var page Page
	if !handled || err != nil || json.Unmarshal(out, &page) != nil || len(page.Items) != 2 {
		t.Fatalf("read after the transcript is gone: handled %v, %v, %s", handled, err, out)
	}
	booked := c.Booked(ctx)
	if len(booked) != 2 {
		t.Fatalf("booked %+v, want both conversations of the origin book", booked)
	}
	got := c.Stored(ctx, booked)
	if len(got) != 1 || got[0].SessionID != "quiet-chat" || !got[0].UpdatedAt.Equal(page.Items[1].TS) {
		t.Fatalf("stored %+v, want quiet-chat alone, at the copy's latest message", got)
	}
	if err := st.PutSetting(ctx, SettingKey, map[string]bool{"enabled": false}); err != nil {
		t.Fatal(err)
	}
	if got := c.Stored(ctx, booked); len(got) != 0 {
		t.Fatalf("copies %+v offered while durable history is off", got)
	}
}
