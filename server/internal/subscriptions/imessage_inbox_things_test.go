//go:build !persona_core_only && !persona_without_imessage

package subscriptions_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/conformance/imessagetest"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/imessagewire"
	_ "github.com/nwverse/persona/server/internal/modules/all"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

func init() { imessagetest.RunChild() }

const inboxThings = "inbox_things"

// inboxThingsRecipe is iMessage's default subscription's recipe (#6317): its rows, ready-made.
func inboxThingsRecipe() subscriptions.Recipe {
	return subscriptions.Recipe{Mode: wire.ConnectorSubscriptionModeThings, Tool: inboxThings, ItemsPath: "$.things",
		Kind: wire.ConnectorSubscriptionKindSubMessage, GroupBy: wire.ConnectorSubscriptionGroupThread}
}

// On the same Mac, inbox_things answers exactly the rows Collect has (#6317): one computation. Through the catalog
// (its read-only check) as a subscription calls it, the existing read tools are still in it.
func TestInboxThingsAreCollectsRows(t *testing.T) {
	ctx := t.Context()
	c := imessagetest.Open(t)
	want, err := c.Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	query := connectorwire.CatalogQuery{Source: imessagewire.ID, Tool: inboxThings, Args: json.RawMessage(`{}`)}
	out, err := connector.CallCatalog(ctx, c, query)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Things []connectorwire.InboxThing `json:"things"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	sameRows(t, "inbox_things", got.Things, want)
	sources, err := connector.ReadCatalog(ctx, c)
	if err != nil || len(sources) != 1 {
		t.Fatalf("catalog: %+v %v", sources, err)
	}
	// The module's parity writer records the direct answers. Keep them identical
	// to what the framework validates and hands to subscriptions.
	if direct, err := c.Catalog(ctx); err != nil || !reflect.DeepEqual(direct, sources) {
		t.Fatalf("direct catalog differs from ReadCatalog: %+v %v", direct, err)
	}
	if direct, err := c.CatalogCall(ctx, query); err != nil || direct != out {
		t.Fatalf("direct Inbox answer differs from CallCatalog: %s %v", direct, err)
	}
	var names []string
	for _, tool := range sources[0].Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, []string{"chats", "read", "search", "inbox_things"}) {
		t.Fatalf("the catalog's tools: %q", names)
	}
	for _, tool := range c.Tools() {
		if tool.Name == "imessage_inbox_things" {
			t.Fatal("inbox_things is one of the assistant's tools")
		}
	}
}

// iMessage's Inbox feed switched to its default things subscription hands the Inbox, under iMessage's own id, exactly
// the rows its Collect does (#6317, G1 of the migration): the same fixtures, through the real subscription service.
func TestTheSwitchedFeedHandsCollectsRows(t *testing.T) {
	ctx := t.Context()
	c := imessagetest.Open(t)
	want, err := c.Collect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	svc := subscriptions.New(subscriptions.Options{Store: subscriptions.NewMemStore(), Connectors: oneConnector{c},
		Location: func() *time.Location { return time.UTC }})
	if _, err := svc.Migrate(ctx, subscriptions.Migration{Connector: imessagewire.ID, Source: imessagewire.ID, Label: c.Name(), Recipe: inboxThingsRecipe()}, true,
		subscriptions.Actor{ID: "device:phone"}); err != nil {
		t.Fatal(err)
	}
	svc.RunDue(ctx)
	sameRows(t, "the switched feed", switchedRows(t, svc, imessagewire.ID), want)
}

// The latest answer kept (#13637) changes nothing iMessage's switched feed hands the Inbox, which owners already read
// through it: with one row a chat, it is each chat's newest stored, what the feed handed before, after the first run
// and after another.
func TestTheKeptAnswerHandsWhatIMessagesFeedHandedBefore(t *testing.T) {
	ctx := t.Context()
	c := imessagetest.Open(t)
	store, clock := subscriptions.NewMemStore(), &stepClock{t: time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)}
	svc := subscriptions.New(subscriptions.Options{Store: store, Connectors: oneConnector{c}, Clock: clock,
		Location: func() *time.Location { return time.UTC }})
	sub, err := svc.Migrate(ctx, subscriptions.Migration{Connector: imessagewire.ID, Source: imessagewire.ID, Label: c.Name(), Recipe: inboxThingsRecipe()}, true,
		subscriptions.Actor{ID: "device:phone"})
	if err != nil {
		t.Fatal(err)
	}
	for run := 1; run <= 2; run++ {
		clock.step(time.Hour)
		svc.RunDue(ctx)
		after := switchedRows(t, svc, imessagewire.ID)
		cur, err := store.GetSubscription(ctx, sub.ID)
		if err != nil {
			t.Fatal(err)
		}
		if cur == nil || cur.AnswerAt == nil || !cur.AnswerAt.Equal(clock.Now()) {
			t.Fatalf("run %d kept no answer: %+v", run, cur)
		}
		old := *cur
		old.Answer, old.AnswerAt = nil, nil // as a build before #13637 hands it
		if ok, err := store.UpdateSubscription(ctx, old, cur.Revision); !ok || err != nil {
			t.Fatal(ok, err)
		}
		sameRows(t, "the kept answer against each chat's newest stored", after, switchedRows(t, svc, imessagewire.ID))
	}
}
