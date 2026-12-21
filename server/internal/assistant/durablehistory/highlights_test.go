package durablehistory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type highlightHost struct{ fakeHost }

func (highlightHost) ListedSession(context.Context, string, string) (proto.Session, bool) {
	return proto.Session{Rev: 100}, true
}

func TestDurableHighlightsLongConversation(t *testing.T) {
	dsn := os.Getenv(dbtest.Env)
	if dsn == "" {
		t.Skip(dbtest.Env + " not set")
	}
	ctx := t.Context()
	store, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	host := highlightHost{fakeHost{platformtest.NewBase(t)}}
	host.SetStore(store)
	c := New(host)

	// A decision spans the old 5,000-row page boundary. The star belongs to
	// a large unrelated result, and a wake ends the turn before another star.
	const end = 20000
	important := []proto.Item{
		{ID: "u1", Seq: 1, Role: "user", Kind: proto.KindText, Text: "First question"},
		{ID: "use", Seq: 5000, Kind: proto.KindToolUse, ToolName: "AskUserQuestion", ToolUseID: "choice"},
		{ID: "answer", Seq: 5001, Kind: proto.KindToolResult, ToolUseID: "choice", Text: "Accepted"},
		{ID: "u2#0", Seq: 10001, Role: "user", Kind: proto.KindImage, Image: &proto.Image{Lazy: true}},
		{ID: "u2#1", Seq: 10001, Role: "user", Kind: proto.KindText, Text: "Photo"},
		{ID: "pending", Seq: 11000, Kind: proto.KindToolUse, ToolUseID: "p", ToolName: "Read"},
		{ID: "wake", Seq: 12000, Kind: proto.KindNotice, Wake: true},
		{ID: "job", Seq: 15000, Role: "user", Kind: proto.KindText, Text: "Scheduled", Source: &proto.MessageSource{Kind: proto.SourceScheduledTask}},
		{ID: "u3", Seq: end, Role: "user", Kind: proto.KindText, Text: "Last question"},
	}
	output := strings.Repeat("output ", 460)
	page := db.ConversationPage{MachineID: "server", SessionID: "chat", History: "h1", Revision: 100, ThroughSeq: end, Tail: true}
	next := important
	for seq := 1; seq <= end; seq++ {
		if len(next) > 0 && next[0].Seq == seq {
			for len(next) > 0 && next[0].Seq == seq {
				page.Items = append(page.Items, next[0])
				next = next[1:]
			}
			continue
		}
		page.Items = append(page.Items, proto.Item{ID: fmt.Sprint(seq), Seq: seq, Kind: proto.KindToolResult, ToolUseID: "unrelated", Text: output})
	}
	if err := store.PutConversationPage(ctx, page); err != nil {
		t.Fatal(err)
	}
	params := Params{SessionID: "chat", UserInputs: true, MetaOnly: true, Highlights: true,
		StarredItemIDs: []string{"3", "12001", "15001"}, PendingToolUseIDs: []string{"p"}}
	raw, _ := json.Marshal(params)
	start := time.Now()
	out, handled, err := c.Answer(ctx, "server", assistantwire.DeviceSessionItems, raw)
	t.Logf("durable read of %d items took %v", len(page.Items), time.Since(start))
	if err != nil || !handled {
		t.Fatalf("durable read fell through to the node: %v", err)
	}
	var got proto.UserInputIndex
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	want := transcript.UserInputPositionsWithHighlights(page.Items, true, params.PendingToolUseIDs, params.StarredItemIDs)
	if got.History != "h1" || got.Total != len(want) || !slices.EqualFunc(got.Inputs, want, proto.UserInputPosition.Equal) {
		t.Fatalf("highlights = %+v, want %+v", got, want)
	}
}
