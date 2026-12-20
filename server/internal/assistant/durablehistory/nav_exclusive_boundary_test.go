package durablehistory

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

// recordingBackfillDB wraps the real Postgres store and signals when the lazy navigation backfill runs.
type recordingBackfillDB struct {
	*db.DB
	called chan struct{}
	once   sync.Once
}

func (r *recordingBackfillDB) BackfillConversationNavigation(ctx context.Context, machine, session, history string, limit int) (bool, error) {
	r.once.Do(func() { close(r.called) })
	return r.DB.BackfillConversationNavigation(ctx, machine, session, history, limit)
}

func navBoundaryItemsDH() []proto.Item {
	items := make([]proto.Item, 0, 10)
	for seq := 1; seq <= 10; seq++ {
		items = append(items, proto.Item{
			ID: string(rune('a'+seq-1)) + "#0", Seq: seq, Role: "user", Kind: proto.KindText,
			Text: "boundary question " + string(rune('0'+seq)),
		})
	}
	return items
}

// TestDurableNavigationFirstVisibleMissingFallsBackAndBackfills proves that when the projection's coverage edge
// excludes the first visible item (clear floor 5, coverage (6,10]) and that item is missing, the durable read falls
// back to the full source (returning seq6..10) and schedules the lazy projection backfill.
func TestDurableNavigationFirstVisibleMissingFallsBackAndBackfills(t *testing.T) {
	c, host, _, st := newNavigationDurableRig(t)
	ctx := t.Context()
	const sid = "nav-boundary-fallback"
	items := navBoundaryItemsDH()
	if err := st.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "pc", SessionID: sid, History: "h1", Revision: 10, ThroughSeq: 10, Tail: true, Items: items,
	}); err != nil {
		t.Fatal(err)
	}
	for {
		more, err := st.BackfillConversationNavigation(ctx, "pc", sid, "h1", 500)
		if err != nil {
			t.Fatal(err)
		}
		if !more {
			break
		}
	}
	// Shape the exclusive-boundary state through a direct connection (the db pool is not exported).
	admin, err := pgx.Connect(ctx, os.Getenv(dbtest.Env))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, `UPDATE conversation_histories
		SET nav_clear_floor = 5, nav_coverage = '[{"from":6,"through":10}]'::jsonb
		WHERE machine_id='pc' AND session_id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, `DELETE FROM conversation_navigation_items
		WHERE machine_id='pc' AND session_id=$1 AND seq = 6`, sid); err != nil {
		t.Fatal(err)
	}

	rec := &recordingBackfillDB{DB: st, called: make(chan struct{})}
	host.FakeBase.SetStore(rec)
	host.setSession(proto.Session{SessionID: sid, Assistant: true, Rev: 10})

	raw, _ := json.Marshal(Params{SessionID: sid, UserInputs: true})
	out, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw)
	if err != nil || !handled {
		t.Fatalf("user inputs fallback handled=%v err=%v", handled, err)
	}
	var got proto.UserInputIndex
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 5 || len(got.Inputs) != 5 || got.Inputs[0].Seq != 6 {
		t.Fatalf("fallback index = total %d inputs %+v; want 5 starting at seq6", got.Total, got.Inputs)
	}
	if got.ClearFloorSeq == nil || *got.ClearFloorSeq != 5 {
		t.Fatalf("fallback index clear floor = %v, want 5", got.ClearFloorSeq)
	}

	select {
	case <-rec.called:
	case <-time.After(5 * time.Second):
		t.Fatal("missing first-visible projection did not schedule lazy backfill")
	}
}

// TestMaybePromptNavigationBackfillExclusiveFloor pins the backfill scheduling to the same exclusive lower bound: a
// navigation coverage range whose From is the first visible seq (floor+1) must schedule backfill, not be treated as
// covering the visible window.
func TestMaybePromptNavigationBackfillExclusiveFloor(t *testing.T) {
	base := platformtest.NewBase(t)
	st := &backfillTrackingStore{pageStore: newPageStore(), called: make(chan int, 1)}
	base.SetStore(st)
	base.SetDevices(assistantwire.Device{ID: "pc", Online: true, Reachable: true})
	host := &deltaHost{FakeBase: base, sessions: map[string]proto.Session{}}
	c := New(host)
	const sid = "schedule-edge"
	if err := st.pageStore.PutConversationPage(t.Context(), db.ConversationPage{
		MachineID: "pc", SessionID: sid, History: "h1", Revision: 10, ThroughSeq: 10, Tail: true,
		Items: []proto.Item{{ID: "a#0", Seq: 1, Role: "user", Kind: proto.KindText, Text: "q"}},
	}); err != nil {
		t.Fatal(err)
	}
	floor, end := 5, 10
	h := &db.ConversationHistory{
		History: "h1", NavigationHistory: "h1", TailSeq: &end, ClearFloorSeq: &floor,
		NavigationCoverage: []logwire.Range{{From: 6, Through: 10}},
	}
	c.maybePromptNavigationBackfill(st, "pc", sid, h)
	select {
	case <-st.called:
	case <-time.After(2 * time.Second):
		t.Fatal("backfill was not scheduled for coverage excluding the first visible seq")
	}
}
