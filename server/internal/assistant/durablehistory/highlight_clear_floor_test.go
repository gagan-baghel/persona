package durablehistory

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

// TestDurableHighlightFallbackAppliesClearFloor verifies the MetaOnly+Highlights read that misses the navigation
// projection falls back to the server highlight query with the clear floor applied in the same snapshot, matching the
// projection-hit and full-source paths.
func TestDurableHighlightFallbackAppliesClearFloor(t *testing.T) {
	c, host, _, st := newNavigationDurableRig(t)
	ctx := t.Context()
	const sid = "hl-clear-floor"
	if err := st.PutConversationPage(ctx, db.ConversationPage{
		MachineID: "pc", SessionID: sid, History: "h1", Revision: 10, ThroughSeq: 10, Tail: true,
		Items: navBoundaryItemsDH(),
	}); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, os.Getenv(dbtest.Env))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err := admin.Exec(ctx, `UPDATE conversation_histories
		SET nav_clear_floor = 5, nav_history = ''
		WHERE machine_id='pc' AND session_id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	host.setSession(proto.Session{SessionID: sid, Assistant: true, Rev: 10})

	raw, _ := json.Marshal(Params{SessionID: sid, UserInputs: true, MetaOnly: true, Highlights: true})
	out, handled, err := c.Answer(ctx, "pc", assistantwire.DeviceSessionItems, raw)
	if err != nil || !handled {
		t.Fatalf("highlight fallback handled=%v err=%v", handled, err)
	}
	var got proto.UserInputIndex
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got.ClearFloorSeq == nil || *got.ClearFloorSeq != 5 {
		t.Fatalf("highlight fallback ClearFloorSeq=%v want 5", got.ClearFloorSeq)
	}
	for _, p := range got.Inputs {
		if p.Seq <= 5 {
			t.Fatalf("highlight fallback returned cleared seq %d: %+v", p.Seq, got.Inputs)
		}
	}
	if len(got.Inputs) != 5 {
		t.Fatalf("highlight fallback inputs=%d want 5: %+v", len(got.Inputs), got.Inputs)
	}
}
