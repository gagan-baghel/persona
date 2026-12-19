package durablehistory

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func openNavigationTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	st, err := db.Open(t.Context(), dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

func navigationDurableItems() []proto.Item {
	return []proto.Item{
		{ID: "u1#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "First question"},
		{ID: "u1#1", Seq: 1, Role: "user", Kind: proto.KindImage, Image: &proto.Image{Mime: "image/png", Lazy: true}},
		{ID: "a1#0", Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "First answer"},
		{ID: "u2#0", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Second question"},
		{ID: "use", Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolName: "AskUserQuestion", ToolUseID: "ask1", ToolInput: json.RawMessage(`{"question":"Pick"}`)},
		{ID: "res", Seq: 5, Role: "user", Kind: proto.KindToolResult, ToolUseID: "ask1", Text: "Accepted"},
		{ID: "a3#0", Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "Final answer"},
	}
}

func newNavigationDurableRig(t *testing.T) (*Component, *deltaHost, *deltaNode, *db.DB) {
	t.Helper()
	st := openNavigationTestDB(t)
	base := platformtest.NewBase(t)
	base.SetStore(st)
	base.SetDevices(assistantwire.Device{ID: "pc", Online: true, Reachable: true})
	host := &deltaHost{FakeBase: base, sessions: map[string]proto.Session{}}
	node := &deltaNode{}
	base.HandleCalls(node.answer)
	return New(host), host, node, st
}

func TestDurableNavigationServedFromProjectionWithoutNodeCalls(t *testing.T) {
	c, host, node, st := newNavigationDurableRig(t)
	ctx := t.Context()
	items := navigationDurableItems()
	const sid = "projection-chat"
	if err := st.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "pc", SessionID: sid, History: "h1", Revision: 100, ThroughSeq: 6, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	host.setSession(proto.Session{SessionID: sid, Assistant: true, Rev: 100})

	params := Params{SessionID: sid, UserInputs: true, MetaOnly: true, Highlights: true,
		StarredItemIDs: []string{"u1#0"}, PendingToolUseIDs: []string{"ask1"}}
	raw, _ := json.Marshal(params)
	out, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw)
	if err != nil || !handled {
		t.Fatalf("user inputs durable answer handled=%v err=%v", handled, err)
	}
	var got proto.UserInputIndex
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	want := transcript.UserInputPositionsWithHighlights(items, true, params.PendingToolUseIDs, params.StarredItemIDs)
	if got.History != "h1" || got.Total != len(want) || !slices.EqualFunc(got.Inputs, want, proto.UserInputPosition.Equal) {
		t.Fatalf("user inputs = %+v, want %+v", got, want)
	}
	// Plain excerpts also read the projection.
	plainParams := Params{SessionID: sid, UserInputs: true}
	raw, _ = json.Marshal(plainParams)
	out, handled, err = c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw)
	if err != nil || !handled {
		t.Fatalf("plain user inputs handled=%v err=%v", handled, err)
	}
	var plain proto.UserInputIndex
	if err := json.Unmarshal(out, &plain); err != nil {
		t.Fatal(err)
	}
	wantPlain := transcript.UserInputPositions(items)
	if plain.Total != len(wantPlain) || !slices.EqualFunc(plain.Inputs, wantPlain, proto.UserInputPosition.Equal) {
		t.Fatalf("plain user inputs = %+v, want %+v", plain, wantPlain)
	}
	req := proto.InputPreviewRequest{SessionID: sid, Highlights: true,
		Positions: []proto.UserInputRef{{ID: "u1#0", Seq: 1}, {ID: "u2#0", Seq: 3}}}
	rawReq, _ := json.Marshal(req)
	out, handled, err = c.Answer(ctx, "pc", proto.MethodSessionInputPreviews, rawReq)
	if err != nil || !handled {
		t.Fatalf("input previews durable answer handled=%v err=%v", handled, err)
	}
	var previews proto.InputPreviews
	if err := json.Unmarshal(out, &previews); err != nil {
		t.Fatal(err)
	}
	wantPreviews, err := transcript.ReadInputPreviews(ctx, req, "h1", func(from, through int) ([]proto.Item, error) {
		var out []proto.Item
		for _, it := range items {
			if it.Seq >= from && it.Seq <= through {
				out = append(out, it)
			}
		}
		return out, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if previews.History != "h1" || !slices.EqualFunc(previews.Inputs, wantPreviews.Inputs, proto.UserInputPosition.Equal) {
		t.Fatalf("previews = %+v, want %+v", previews, wantPreviews)
	}
	if len(node.snapshot()) != 0 {
		t.Fatalf("covered navigation reads reached the node: %+v", node.snapshot())
	}

	// strict_read must fall back to the live source instead of the projection.
	raw, _ = json.Marshal(Params{SessionID: sid, UserInputs: true, Strict: true})
	if _, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw); handled || err != nil {
		t.Fatalf("strict_read was handled durably: handled=%v err=%v", handled, err)
	}
	// An uncovered tail (listed revision newer than the stored history) also falls back.
	host.setSession(proto.Session{SessionID: sid, Assistant: true, Rev: 101})
	raw, _ = json.Marshal(Params{SessionID: sid, UserInputs: true})
	if _, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw); handled || err != nil {
		t.Fatalf("stale tail was served from the projection: handled=%v err=%v", handled, err)
	}
	previewReq := proto.InputPreviewRequest{SessionID: sid, Positions: []proto.UserInputRef{{ID: "u1#0", Seq: 1}}}
	rawReq, _ = json.Marshal(previewReq)
	if _, handled, err := c.Answer(ctx, "pc", proto.MethodSessionInputPreviews, rawReq); handled || err != nil {
		t.Fatalf("stale-tail preview was served from the projection: handled=%v err=%v", handled, err)
	}
}

// backfillTrackingStore wraps the in-memory page store, reports the projection as missing and
// records bounded lazy backfill requests from the background worker.
type backfillTrackingStore struct {
	*pageStore
	mu     sync.Mutex
	calls  []int
	called chan int
}

func (s *backfillTrackingStore) ConversationNavigationIndex(context.Context, string, string, string, int, bool, bool, []string, []string) (db.NavigationIndexResult, error) {
	return db.NavigationIndexResult{Covered: false, Backfill: true}, nil
}

func (s *backfillTrackingStore) BackfillConversationNavigation(_ context.Context, _, _, _ string, limit int) (bool, error) {
	s.mu.Lock()
	s.calls = append(s.calls, limit)
	s.mu.Unlock()
	if s.called != nil {
		select {
		case s.called <- limit:
		default:
		}
	}
	return false, nil
}

func TestNavigationProjectionTriggersLazyBackgroundBackfill(t *testing.T) {
	base := platformtest.NewBase(t)
	st := &backfillTrackingStore{pageStore: newPageStore(), called: make(chan int, 1)}
	base.SetStore(st)
	base.SetDevices(assistantwire.Device{ID: "pc", Online: true, Reachable: true})
	const sid = "lazy-backfill"
	if err := st.pageStore.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "pc", SessionID: sid, History: "h1", Revision: 100, ThroughSeq: 1, Tail: true,
		Items: []proto.Item{{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "Question"}},
	}); err != nil {
		t.Fatal(err)
	}
	host := &deltaHost{FakeBase: base, sessions: map[string]proto.Session{sid: {SessionID: sid, Assistant: true, Rev: 100}}}
	c := New(host)
	raw, _ := json.Marshal(Params{SessionID: sid, UserInputs: true, MetaOnly: true})
	out, handled, err := c.Answer(t.Context(), "pc", assistantwire.DeviceSessionItems, raw)
	if err != nil || !handled || len(out) == 0 {
		t.Fatalf("fallback user inputs handled=%v err=%v out=%s", handled, err, out)
	}
	select {
	case limit := <-st.called:
		if limit != 500 {
			t.Fatalf("backfill limit = %d, want 500", limit)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lazy backfill was not triggered in the background")
	}
}
