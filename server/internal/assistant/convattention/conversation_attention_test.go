package convattention

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// attentionHost is the conversation attention's Host on the platform's fake base, as the root's quiet Service was to
// it: the owner's main conversation is conv1 on the machine server, whose node answers session.items with the items
// set (or with page), counting the reads and failing the first fail of them. It has no device layer of its own
// (NodeLayer), so a verdict is not checked against a listed row.
type attentionHost struct {
	*platformtest.FakeBase
	mu          sync.Mutex
	items       []proto.Item
	page        func(params map[string]any) (any, error)
	reads       int
	fail        int
	published   []string
	nodeLayer   bool
	nodeSession *proto.Session
}

// newAttention is the conversation attention on an attentionHost with no store.
func newAttention(t *testing.T) (*Component, *attentionHost) {
	t.Helper()
	return newAttentionOn(t, nil)
}

// newAttentionOn is newAttention with st as its store (nil: none).
func newAttentionOn(t *testing.T, st platform.Store) (*Component, *attentionHost) {
	t.Helper()
	h := &attentionHost{FakeBase: platformtest.NewBase(t)}
	h.SetStore(st)
	h.HandleCalls(func(_ context.Context, _, method string, params any) (any, error) {
		if method != assistantwire.DeviceSessionItems {
			return nil, errors.New("the node does not answer " + method)
		}
		h.mu.Lock()
		h.reads++
		fail := h.fail > 0
		if fail {
			h.fail--
		}
		items, page := h.items, h.page
		h.mu.Unlock()
		if fail {
			return nil, errors.New("the node did not answer")
		}
		if page != nil {
			p, _ := params.(map[string]any)
			return page(p)
		}
		return map[string]any{"items": items}, nil
	})
	return New(h), h
}

func (h *attentionHost) setItems(items ...proto.Item) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.items = items
}

func (h *attentionHost) NodeLayer() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.nodeLayer
}

func (h *attentionHost) NodeSession(machine, session string) (proto.Session, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.nodeSession == nil || h.nodeSession.MachineID != machine || h.nodeSession.SessionID != session {
		return proto.Session{}, false
	}
	return *h.nodeSession, true
}

func (h *attentionHost) setNodeSession(sess *proto.Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nodeLayer = true
	if sess == nil {
		h.nodeSession = nil
		return
	}
	cp := *sess
	h.nodeSession = &cp
}

func (h *attentionHost) PublishSessions(machine string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.published = append(h.published, machine)
}

func (h *attentionHost) SettingsMainRoute(context.Context) (session, machine string) {
	return "conv1", "server"
}

func attentionTranscript(t0 time.Time, promoted, laterInput bool) []proto.Item {
	items := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "Fix the example", TS: t0},
		{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Fixed", TS: t0.Add(time.Minute)},
		{Seq: 3, Role: "user", Kind: proto.KindText, Text: "Check the task", Source: &proto.MessageSource{Kind: proto.SourceSupervision}, TS: t0.Add(2 * time.Minute)},
	}
	if promoted {
		items = append(items,
			proto.Item{Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "notify", ToolName: "mcp__persona__notify_user", TS: t0.Add(3 * time.Minute)},
			proto.Item{Seq: 5, Role: "user", Kind: proto.KindToolResult, ToolUseID: "notify", Text: "sent", TS: t0.Add(3 * time.Minute)})
	}
	items = append(items,
		proto.Item{Seq: 6, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "finish", ToolName: "mcp__persona__supervision_finish", TS: t0.Add(4 * time.Minute)},
		proto.Item{Seq: 7, Role: "user", Kind: proto.KindToolResult, ToolUseID: "finish", Text: `{"visibility":"silent","summary":"Handled."}`, TS: t0.Add(4 * time.Minute)},
		proto.Item{Seq: 8, Kind: "turn_duration", TS: t0.Add(5 * time.Minute)})
	if laterInput {
		items = append(items,
			proto.Item{Seq: 9, Role: "user", Kind: proto.KindText, Text: "Actually, one more thing", TS: t0.Add(6 * time.Minute)},
			proto.Item{Seq: 10, Role: "assistant", Kind: proto.KindText, Text: "On it", TS: t0.Add(7 * time.Minute)})
	}
	return items
}

func attentionReads(h *attentionHost) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.reads
}

func TestMainConversationSilentRoundUnreadAndCache(t *testing.T) {
	c, h := newAttentionOn(t, &platformtest.MemStore{})
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	h.setItems(attentionTranscript(t0, false, false)...)
	row := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusDone, State: proto.StateUnread, Rev: 9, UpdatedAt: t0.Add(5 * time.Minute), SeenAt: t0.Add(2 * time.Minute)}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle {
		t.Fatalf("read earlier visible round + latest silent = %s, want idle", row.State)
	}
	if got := attentionReads(h); got != 1 {
		t.Fatalf("first classification used %d transcript reads, want 1", got)
	}
	row.State = proto.StateUnread
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle || attentionReads(h) != 1 {
		t.Fatalf("same revision was not cached: state=%s reads=%d", row.State, attentionReads(h))
	}

	// A manager restarted on the same store uses the persisted session+Rev entry.
	again := New(h)
	row.State = proto.StateUnread
	again.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle || attentionReads(h) != 1 {
		t.Fatalf("restart reread the transcript: state=%s reads=%d", row.State, attentionReads(h))
	}

	// seen_at before the earlier visible answer preserves that answer's unread mark.
	row.SeenAt = t0.Add(-time.Minute)
	row.State = proto.StateUnread
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateUnread {
		t.Fatalf("earlier visible unread was hidden by the later silent round: %s", row.State)
	}
}

func TestMainConversationAttentionPromotionsInputAndFailuresStayVisible(t *testing.T) {
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		promoted   bool
		laterInput bool
		fail       bool
		zeroRev    bool
		working    bool
		pending    int
		wantReads  int
	}{
		{name: "promotion", promoted: true, wantReads: 1},
		{name: "later genuine input", laterInput: true, wantReads: 1},
		{name: "read failure fails open", fail: true, wantReads: 1},
		{name: "no revision fails open", zeroRev: true},
		{name: "working wins", working: true},
		{name: "needs you wins", pending: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newAttention(t)
			h.setItems(attentionTranscript(t0, tc.promoted, tc.laterInput)...)
			if tc.fail {
				h.fail = 1
			}
			row := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusDone, State: proto.StateUnread, Rev: 9, UpdatedAt: t0.Add(8 * time.Minute)}
			if tc.zeroRev {
				row.Rev = 0
			}
			if tc.working {
				row.Status, row.State = proto.StatusWorking, proto.StateWorking
			}
			row.PendingInteractions = tc.pending
			c.decorateMainConversationAttention(&row)
			want := proto.StateUnread
			if tc.working {
				want = proto.StateWorking
			}
			if row.State != want {
				t.Fatalf("state=%s, want %s", row.State, want)
			}
			if got := attentionReads(h); got != tc.wantReads {
				t.Fatalf("transcript reads=%d, want %d", got, tc.wantReads)
			}
		})
	}
}

func TestMainConversationSilentRoundWithoutEarlierWork(t *testing.T) {
	c, h := newAttention(t)
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	items := attentionTranscript(t0, false, false)
	h.setItems(items[2:]...) // a complete synthetic history containing only the silent supervision round
	row := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusDone, State: proto.StateUnread, Rev: 9}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle {
		t.Fatalf("silent-only complete history remained unread: %s", row.State)
	}
}

func TestMainConversationInternalAcceptedRoundUnread(t *testing.T) {
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		verdict string
		receipt string
		want    string
	}{
		{name: "internal accepted", verdict: "accepted", receipt: `{"background":true,"message":"accepted"}`, want: proto.StateIdle},
		{name: "user requested accepted", verdict: "accepted", receipt: `{"background":false,"message":"accepted"}`, want: proto.StateUnread},
		{name: "needs user", verdict: "needs_user", receipt: `{"background":true,"message":"card sent"}`, want: proto.StateUnread},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, h := newAttention(t)
			round := attentionTranscript(t0, false, false)[2:]
			items := append([]proto.Item{
				round[0],
				{Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "review", ToolName: "mcp__persona__task_review", ToolInput: json.RawMessage(`{"verdict":"` + tc.verdict + `"}`), TS: t0.Add(3 * time.Minute)},
				{Seq: 5, Role: "user", Kind: proto.KindToolResult, ToolUseID: "review", Text: tc.receipt, TS: t0.Add(3 * time.Minute)},
			}, round[1:]...)
			h.setItems(items...)
			row := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusDone, State: proto.StateUnread, Rev: 9, UpdatedAt: t0.Add(5 * time.Minute)}
			c.decorateMainConversationAttention(&row)
			if row.State != tc.want {
				t.Fatalf("state=%s, want %s", row.State, tc.want)
			}
		})
	}
}

func TestMainConversationInternalAcceptedInvalidatesV1Cache(t *testing.T) {
	ctx := context.Background()
	st := &platformtest.MemStore{}
	c, h := newAttentionOn(t, st)
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	round := attentionTranscript(t0, false, false)[2:]
	items := append([]proto.Item{
		round[0],
		{Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "review", ToolName: "mcp__persona__task_review", ToolInput: json.RawMessage(`{"verdict":"accepted"}`), TS: t0.Add(3 * time.Minute)},
		{Seq: 5, Role: "user", Kind: proto.KindToolResult, ToolUseID: "review", Text: `{"background":true,"message":"accepted"}`, TS: t0.Add(3 * time.Minute)},
	}, round[1:]...)
	h.setItems(items...)
	if err := st.PutSetting(ctx, "assistant.conversation_attention.v1", map[string]conversationAttentionEntry{
		conversationAttentionCacheKey("server", "conv1"): {Rev: 9, HasVisible: true, VisibleAt: t0.Add(3 * time.Minute)},
	}); err != nil {
		t.Fatal(err)
	}
	row := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusDone, State: proto.StateUnread, Rev: 9, UpdatedAt: t0.Add(5 * time.Minute)}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle || attentionReads(h) != 1 {
		t.Fatalf("old visible cache survived the policy change: state=%s reads=%d", row.State, attentionReads(h))
	}
}

func TestMainConversationAttentionPagesForEarlierVisible(t *testing.T) {
	c, h := newAttention(t)
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	items := attentionTranscript(t0, false, false)
	h.page = func(params map[string]any) (any, error) {
		before, _ := params["before_seq"].(int)
		if before == 0 {
			return map[string]any{"items": items[2:], "more_before": true}, nil
		}
		if before == 3 {
			return map[string]any{"items": items[:2]}, nil
		}
		return map[string]any{"items": []proto.Item{}}, nil
	}
	row := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusDone, State: proto.StateUnread, Rev: 9, SeenAt: t0.Add(2 * time.Minute)}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle || attentionReads(h) != 2 {
		t.Fatalf("older visible page: state=%s reads=%d, want idle after two reads", row.State, attentionReads(h))
	}
}

func TestMainConversationAttentionPageCapFailsOpen(t *testing.T) {
	c, h := newAttention(t)
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	base := attentionTranscript(t0, false, false)[2:]
	calls := 0
	h.page = func(map[string]any) (any, error) {
		calls++
		page := append([]proto.Item(nil), base...)
		for i := range page {
			page[i].Seq += 97 - 10*(calls-1)
		}
		return map[string]any{"items": page, "more_before": true}, nil
	}
	row := proto.Session{MachineID: "server", SessionID: "conv1", Assistant: true, Status: proto.StatusDone, State: proto.StateUnread, Rev: 9}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateUnread || calls != ScanPages {
		t.Fatalf("unbounded or fail-closed scan: state=%s calls=%d", row.State, calls)
	}
}

// jsonContainsPostgresJSONBNUL reports whether raw JSON contains a raw NUL byte or an unescaped \u0000
// escape sequence, which Postgres rejects for jsonb values with SQLSTATE 22P05.
func jsonContainsPostgresJSONBNUL(raw []byte) bool {
	if bytes.IndexByte(raw, 0) >= 0 {
		return true
	}
	inString := false
	for i := 0; i < len(raw); i++ {
		if !inString {
			if raw[i] == '"' {
				inString = true
			}
			continue
		}
		if raw[i] == '"' {
			inString = false
			continue
		}
		if raw[i] == '\\' {
			if i+5 < len(raw) && (raw[i+1] == 'u' || raw[i+1] == 'U') && string(raw[i+2:i+6]) == "0000" {
				return true
			}
			i++ // skip the escaped character (including '\\')
		}
	}
	return false
}

// jsonbSafeAttentionStore wraps the platform's MemStore and enforces Postgres jsonb's SQLSTATE 22P05 NUL rejection on
// PutSetting.
type jsonbSafeAttentionStore struct {
	*platformtest.MemStore
	lastRaw map[string][]byte
}

func (s *jsonbSafeAttentionStore) PutSetting(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if jsonContainsPostgresJSONBNUL(raw) {
		return errors.New("ERROR: unsupported Unicode escape sequence (SQLSTATE 22P05)")
	}
	if s.lastRaw == nil {
		s.lastRaw = map[string][]byte{}
	}
	s.lastRaw[key] = raw
	return s.MemStore.PutSetting(ctx, key, v)
}

func TestConversationAttentionCacheKeyJSONBSafeAndCollisionFree(t *testing.T) {
	if got := conversationAttentionCacheKey("server", "conv1"); got != "server|conv1" {
		t.Fatalf("standard key = %q, want %q", got, "server|conv1")
	}
	pairs := [][2]string{
		{"server", "conv1"},
		{"a|b", "c"},
		{"a", "b|c"},
		{"a%7Cb", "c"},
		{"worker/a", "b"},
		{"worker", "a/b"},
		{"m", ""},
		{"", "m"},
		{"m\x001", "s\x002"},
	}
	seen := make(map[string][2]string, len(pairs))
	entries := make(map[string]conversationAttentionEntry, len(pairs))
	for i, pair := range pairs {
		key := conversationAttentionCacheKey(pair[0], pair[1])
		if strings.ContainsRune(key, '\x00') {
			t.Fatalf("key for %q contains NUL byte: %q", pair, key)
		}
		if prev, dup := seen[key]; dup {
			t.Fatalf("key collision between %q and %q: both encoded to %q", prev, pair, key)
		}
		seen[key] = pair
		entries[key] = conversationAttentionEntry{Rev: int64(i + 1), Silent: true}
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if jsonContainsPostgresJSONBNUL(raw) {
		t.Fatalf("serialized conversation attention payload contains NUL / \\u0000: %s", raw)
	}
}

func TestConversationAttentionPersistenceJSONBSafeAndRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := &jsonbSafeAttentionStore{MemStore: &platformtest.MemStore{}}
	c, h := newAttentionOn(t, st)
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	h.setItems(attentionTranscript(t0, false, false)...)

	row := proto.Session{
		MachineID: "server", SessionID: "conv1", Assistant: true,
		Status: proto.StatusDone, State: proto.StateUnread, Rev: 9,
		UpdatedAt: t0.Add(5 * time.Minute), SeenAt: t0.Add(2 * time.Minute),
	}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle {
		t.Fatalf("state = %s, want idle", row.State)
	}
	// Also persist an entry whose machine ID contains '|' to verify collision-safe escaping in JSONB.
	pipeEntry := conversationAttentionEntry{Rev: 4, Silent: true, HasVisible: true, VisibleAt: t0.Add(time.Minute)}
	c.putConversationAttention(ctx, "box|1", "conv-pipe", pipeEntry)

	raw := st.lastRaw[conversationAttentionKey]
	if len(raw) == 0 {
		t.Fatalf("expected persisted payload under %q", conversationAttentionKey)
	}
	if jsonContainsPostgresJSONBNUL(raw) {
		t.Fatalf("persisted JSON contains NUL / \\u0000: %s", raw)
	}

	var stored map[string]conversationAttentionEntry
	if ok, err := st.Setting(ctx, conversationAttentionKey, &stored); err != nil || !ok {
		t.Fatalf("Setting(%q) = ok:%v err:%v", conversationAttentionKey, ok, err)
	}
	if got := stored["server|conv1"]; got.Rev != 9 || !got.Silent {
		t.Fatalf("stored entry under server|conv1 = %+v", got)
	}
	if got := stored[conversationAttentionCacheKey("box|1", "conv-pipe")]; got != pipeEntry {
		t.Fatalf("stored pipe-machine entry = %+v, want %+v", got, pipeEntry)
	}

	// Restart on the same store and verify full round-trip without re-reading the transcript.
	again, h2 := newAttentionOn(t, st)
	h2.setItems(attentionTranscript(t0, false, false)...)
	row.State = proto.StateUnread
	again.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle || attentionReads(h2) != 0 {
		t.Fatalf("restart round-trip failed: state=%s reads=%d", row.State, attentionReads(h2))
	}
	gotPipe, ok := again.conversationAttentionCached("box|1", "conv-pipe", 4)
	if !ok || gotPipe != pipeEntry {
		t.Fatalf("restart pipe-machine lookup = %+v, %v; want %+v", gotPipe, ok, pipeEntry)
	}
}

func TestConversationAttentionLegacyNULKeyMigration(t *testing.T) {
	ctx := context.Background()
	base := &platformtest.MemStore{}
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	// Seed a legacy store value with NUL-delimited keys, including a newer canonical conflict and a newer legacy conflict.
	legacyEntries := map[string]conversationAttentionEntry{
		"server\x00conv1":          {Rev: 9, Silent: true, HasVisible: true, VisibleAt: t0.Add(time.Minute)},
		"box|1\x00conv2":           {Rev: 3, Silent: true},
		"server|conv-canonical":    {Rev: 12, Silent: true},
		"server\x00conv-canonical": {Rev: 5, Silent: false},
		"server|conv-older":        {Rev: 4, Silent: false},
		"server\x00conv-older":     {Rev: 8, Silent: true},
	}
	if err := base.PutSetting(ctx, conversationAttentionKey, legacyEntries); err != nil {
		t.Fatal(err)
	}

	st := &jsonbSafeAttentionStore{MemStore: base}
	c, h := newAttentionOn(t, st)
	h.setItems(attentionTranscript(t0, false, false)...)

	// Reading must find migrated legacy entries without hitting the transcript RPC.
	row := proto.Session{
		MachineID: "server", SessionID: "conv1", Assistant: true,
		Status: proto.StatusDone, State: proto.StateUnread, Rev: 9,
		UpdatedAt: t0.Add(5 * time.Minute), SeenAt: t0.Add(2 * time.Minute),
	}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle || attentionReads(h) != 0 {
		t.Fatalf("legacy NUL cache was not read on load: state=%s reads=%d", row.State, attentionReads(h))
	}
	if e, ok := c.conversationAttentionCached("box|1", "conv2", 3); !ok || !e.Silent {
		t.Fatalf("legacy NUL key with '|' machine failed to migrate: %+v, %v", e, ok)
	}
	if e, ok := c.conversationAttentionCached("server", "conv-canonical", 12); !ok || !e.Silent {
		t.Fatalf("canonical higher-rev entry lost to stale legacy key: %+v, %v", e, ok)
	}
	if e, ok := c.conversationAttentionCached("server", "conv-older", 8); !ok || !e.Silent {
		t.Fatalf("legacy higher-rev entry did not supersede stale canonical key: %+v, %v", e, ok)
	}

	// Inject a direct in-memory legacy NUL key as well; reads must still accept it and the next save must scrub it.
	c.convAttention.mu.Lock()
	c.convAttention.entries["mem\x00legacy"] = conversationAttentionEntry{Rev: 6, Silent: true}
	c.convAttention.mu.Unlock()
	if e, ok := c.conversationAttentionCached("mem", "legacy", 6); !ok || !e.Silent {
		t.Fatalf("in-memory legacy NUL key lookup failed: %+v, %v", e, ok)
	}

	// Saving another entry must succeed under strict JSONB NUL validation and emit zero NUL keys.
	c.putConversationAttention(ctx, "server", "conv-new", conversationAttentionEntry{Rev: 2, Silent: true})
	raw := st.lastRaw[conversationAttentionKey]
	if len(raw) == 0 || jsonContainsPostgresJSONBNUL(raw) {
		t.Fatalf("persisted JSON after migration invalid or contains NUL: %s", raw)
	}

	var stored map[string]conversationAttentionEntry
	if ok, err := st.Setting(ctx, conversationAttentionKey, &stored); err != nil || !ok {
		t.Fatalf("Setting(%q) = ok:%v err:%v", conversationAttentionKey, ok, err)
	}
	for k := range stored {
		if strings.ContainsRune(k, '\x00') {
			t.Fatalf("migrated store still contains NUL key %q", k)
		}
	}
	for _, wantKey := range []string{
		conversationAttentionCacheKey("server", "conv1"),
		conversationAttentionCacheKey("box|1", "conv2"),
		conversationAttentionCacheKey("server", "conv-canonical"),
		conversationAttentionCacheKey("server", "conv-older"),
		conversationAttentionCacheKey("mem", "legacy"),
		conversationAttentionCacheKey("server", "conv-new"),
	} {
		if _, ok := stored[wantKey]; !ok {
			t.Fatalf("migrated store missing expected key %q; got keys: %v", wantKey, stored)
		}
	}
}

func TestConversationAttentionPersistencePostgres(t *testing.T) {
	database := attentionTestDB(t)
	ctx := t.Context()
	c, h := newAttentionOn(t, database)
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	h.setItems(attentionTranscript(t0, false, false)...)

	row := proto.Session{
		MachineID: "server", SessionID: "conv1", Assistant: true,
		Status: proto.StatusDone, State: proto.StateUnread, Rev: 9,
		UpdatedAt: t0.Add(5 * time.Minute), SeenAt: t0.Add(2 * time.Minute),
	}
	c.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle {
		t.Fatalf("state = %s, want idle", row.State)
	}
	c.putConversationAttention(ctx, "box|1", "conv-pipe", conversationAttentionEntry{Rev: 4, Silent: true})

	var stored map[string]conversationAttentionEntry
	if ok, err := database.Setting(ctx, conversationAttentionKey, &stored); err != nil || !ok {
		t.Fatalf("Postgres Setting(%q) = ok:%v err:%v", conversationAttentionKey, ok, err)
	}
	if got := stored["server|conv1"]; got.Rev != 9 || !got.Silent {
		t.Fatalf("Postgres stored server|conv1 = %+v", got)
	}
	if got := stored[conversationAttentionCacheKey("box|1", "conv-pipe")]; got.Rev != 4 || !got.Silent {
		t.Fatalf("Postgres stored pipe-machine entry = %+v", got)
	}

	again, h2 := newAttentionOn(t, database)
	h2.setItems(attentionTranscript(t0, false, false)...)
	row.State = proto.StateUnread
	again.decorateMainConversationAttention(&row)
	if row.State != proto.StateIdle || attentionReads(h2) != 0 {
		t.Fatalf("Postgres restart round-trip failed: state=%s reads=%d", row.State, attentionReads(h2))
	}
}

// attentionTestDB is a Postgres database of the run's own (dbtest.Main), emptied, as the root's todoTestDB gave
// TestConversationAttentionPersistencePostgres; the test skips without one.
func attentionTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set (scripts/test/test-server.sh runs this on the hub machine)")
	}
	database, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	if err := database.TruncateForTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	return database
}

// The row decoration below classified the main conversation's row on the inventory's path until #16214 moved the scan
// off the node's read loop: the inventory now reads only the cached verdict (Apply). No production code calls it, so
// it lives here, as these tests' read of a verdict through the scan.

// decorateMainConversationAttention preserves working and needs-you first. A
// silent round clears only its own unread mark; an earlier visible round remains
// unread until seen_at reaches that round's end.
func (c *Component) decorateMainConversationAttention(row *proto.Session) {
	mainSession, mainMachine := c.host.SettingsMainRoute(context.Background())
	c.decorateMainConversationAttentionForRoute(row, mainSession, mainMachine)
}

func (c *Component) decorateMainConversationAttentionForRoute(row *proto.Session, mainSession, mainMachine string) {
	if row.Compaction.Running() || !Candidate(row.Assistant, row.Status, row.State, row.Starting, row.PendingInteractions) || row.SessionID != mainSession || row.MachineID != mainMachine {
		return
	}
	row.State = c.mainConversationAttentionState(row.MachineID, row.SessionID, row.State, row.Rev, row.SeenAt)
}

// mainConversationAttentionState takes only the fields the classification
// needs. In particular, the fleet inventory's row storage must not escape into
// the scanner's RPC calls: those calls retain their session argument.
func (c *Component) mainConversationAttentionState(machine, session, state string, rev int64, seenAt time.Time) string {
	if rev == 0 {
		// A revision-less row has no durable disposition to classify. Keep its
		// current state; in particular, never resurrect an already-seen row.
		return state
	}
	if state == proto.StateIdle {
		// Only a previously silent verdict needs reclassification while idle:
		// its revision may now carry a promotion. An already-seen ordinary row
		// (or one with no verdict yet) is not reopened by a history read.
		cached, ok := c.conversationAttentionCached(machine, session, rev)
		if !ok || !cached.Silent {
			return state
		}
	}
	entry, ok := c.mainConversationAttention(context.Background(), machine, session, rev)
	if !ok {
		return state // an unread row fails open; an already-seen row is not resurrected on a read error
	}
	// A non-silent entry is the latest visible round. For a silent entry it is
	// the nearest earlier visible round; without one, only the silent round is
	// retired and there is no unread work to preserve.
	if !entry.HasVisible {
		return proto.StateIdle
	}
	if seenAt.IsZero() || entry.VisibleAt.IsZero() || seenAt.Before(entry.VisibleAt.Add(-2*time.Second)) {
		return proto.StateUnread
	}
	return proto.StateIdle
}

func TestFinishConversationAttentionTransientNodeMismatchDoesNotPersistFailed(t *testing.T) {
	t0 := time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)
	doneRow := proto.Session{
		MachineID: "server", SessionID: "conv1", Assistant: true,
		Status: proto.StatusDone, State: proto.StateUnread, Rev: 11,
		UpdatedAt: t0.Add(5 * time.Minute), SeenAt: t0.Add(2 * time.Minute),
	}

	cases := []struct {
		name      string
		transient *proto.Session
	}{
		{
			name:      "transient_disconnect",
			transient: nil,
		},
		{
			name: "transient_working_same_rev",
			transient: &proto.Session{
				MachineID: "server", SessionID: "conv1", Assistant: true,
				Status: proto.StatusWorking, Rev: 11,
			},
		},
		{
			name: "superseded_rev",
			transient: &proto.Session{
				MachineID: "server", SessionID: "conv1", Assistant: true,
				Status: proto.StatusDone, Rev: 12,
			},
		},
		{
			name: "compaction_running",
			transient: &proto.Session{
				MachineID: "server", SessionID: "conv1", Assistant: true,
				Status: proto.StatusDone, Rev: 11,
				Compaction: &proto.Compaction{State: proto.CompactionRunning},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := &platformtest.MemStore{}
			c, h := newAttentionOn(t, store)
			h.setItems(attentionTranscript(t0, false, false)...)
			h.setNodeSession(tc.transient)

			// Scan completes while NodeSession reports the transient/mismatched state.
			if _, ok := c.mainConversationAttention(context.Background(), "server", "conv1", 11); ok {
				t.Fatalf("expected scan during %s not to cache a verdict", tc.name)
			}
			// Must NOT negative-cache Failed: true in memory or store.
			if entry, cached := c.conversationAttentionCached("server", "conv1", 11); cached {
				t.Fatalf("unexpected cached entry during %s: %+v", tc.name, entry)
			}
			var persisted map[string]conversationAttentionEntry
			if ok, err := store.Setting(context.Background(), conversationAttentionKey, &persisted); err != nil {
				t.Fatalf("read store: %v", err)
			} else if ok && len(persisted) > 0 {
				t.Fatalf("transient %s persisted cache entries to store: %+v", tc.name, persisted)
			}

			// Once the node returns to StatusDone at Rev 11 (even across a restart), rescanning succeeds and clears unread.
			h.setNodeSession(&doneRow)
			restarted := New(h)
			row := doneRow
			restarted.decorateMainConversationAttention(&row)
			if row.State != proto.StateIdle {
				t.Fatalf("after recovering from %s: state = %s, want %s", tc.name, row.State, proto.StateIdle)
			}
		})
	}
}
