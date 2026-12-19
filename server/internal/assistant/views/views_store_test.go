package views

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Two processes on one database, as the blue-green slots are during a switch: a card one updates is new in the other's
// next feed snapshot, although the other already cached the old version.
func TestViewsSnapshotFollowsAnotherProcess(t *testing.T) {
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	f := newNodeHubL5()
	conversation := "view-test-" + randomHex(8)
	f.setSessions("server", proto.Session{SessionID: conversation, Assistant: true})
	slot := func() *Component {
		database, err := db.Open(ctx, url, db.ManagerSet)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(database.Close)
		return newNodeComponentL5(t, f, repositorystore.New(database))
	}
	blue, green := slot(), slot()
	out, err := blue.ToolView(ctx, "server", conversation, "view_show", json.RawMessage(`{"view":{"fallback":"Before","sections":[]}}`))
	if err != nil {
		t.Fatal(err)
	}
	var made struct{ ID string }
	if err := json.Unmarshal([]byte(out), &made); err != nil {
		t.Fatal(err)
	}
	snapshot := func() wire.AssistantView {
		t.Helper()
		views, err := blue.ConversationViews(ctx, conversation)
		var card wire.AssistantView
		if err == nil {
			err = json.Unmarshal(views[made.ID], &card)
		}
		if err != nil || len(views) != 1 {
			t.Fatalf("%+v %v", views, err)
		}
		return card
	}
	before := snapshot()
	if before.Version != 1 || before.View.Fallback != "Before" || viewMemoConversations(blue) != 1 {
		t.Fatalf("%+v, memo %d", before, viewMemoConversations(blue))
	}
	if _, err := green.ToolView(ctx, "server", conversation, "view_update", json.RawMessage(`{"id":"`+made.ID+`","view":{"fallback":"After","sections":[]}}`)); err != nil {
		t.Fatal(err)
	}
	after := snapshot()
	if after.Version != 2 || after.View.Fallback != "After" || !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("before %+v, after %+v", before, after)
	}
}
