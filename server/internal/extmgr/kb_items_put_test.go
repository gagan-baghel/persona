package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// itemsManager is a manager with a fake assistant and a program connector "feed" that declares the items and
// archive capabilities (the archive feed switch "Add to knowledge base" is the same switch the items pull gate
// uses) and has the feed on by default.
func itemsManager(t *testing.T) (*Manager, *fakeAssistant, *proc.Conn) {
	t.Helper()
	h := newTestManager(t)
	a := withAssistant(h)
	h.connectors = connector.NewRegistry(nil)
	c := proc.New(proc.Config{ID: "feed", Name: "Feed", KB: h.kbFor("feed"),
		Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapItems, connector.CapArchive}}})
	if err := h.connectors.Add(c); err != nil {
		t.Fatal(err)
	}
	return h, a, c
}

func itemsBatch(n int, prefix string) []kbwire.Item {
	items := make([]kbwire.Item, n)
	for i := range items {
		items[i] = kbwire.Item{Kind: kb.KindEvent, ID: prefix + "-" + strconv.Itoa(i), Title: "Item " + strconv.Itoa(i)}
	}
	return items
}

// TestKBItemsPutGatesAndOwnership covers the connector.items.put path the same way
// TestConnectorPostsIntoTheKnowledgeBase covers posts.put: the batch reaches kb.items_put with the connector id
// server-bound, the capability and both switches gate it, the per-call cap is enforced, and a program cannot name
// another connector.
func TestKBItemsPutGatesAndOwnership(t *testing.T) {
	ctx := context.Background()

	t.Run("forwards counts and binds the connector", func(t *testing.T) {
		_, a, c := itemsManager(t)
		a.on(assistantwire.MethodKBItemsPut, func(json.RawMessage) (any, error) {
			return map[string]any{"written": 2, "updated": 1, "skipped": 1}, nil
		})
		// The program's items carry a forged source; the bus-level connector is what the hub binds and the
		// ingestion core replaces each item's source with it.
		batch := []kbwire.Item{
			{Kind: kb.KindEvent, ID: "e1", Title: "One", Source: "forged-source"},
			{Kind: kb.KindMeeting, ID: "m1", Title: "Two"},
			{Kind: kb.KindDoc, ID: "d1", Title: "Three", Signals: []string{kbwire.SignalAuthored}},
			{Kind: kb.KindEvent, ID: "e2", Title: "Four"},
		}
		res, err := progCall[serve.ItemsPutResult](t, c, serve.MItemsPut, serve.ItemsPutParams{Items: batch})
		if err != nil {
			t.Fatalf("items.put: %v", err)
		}
		if res != (serve.ItemsPutResult{Written: 2, Updated: 1, Skipped: 1}) {
			t.Fatalf("ack = %+v", res)
		}
		got := a.got(assistantwire.MethodKBItemsPut)
		if len(got) != 1 {
			t.Fatalf("kb.items_put calls = %d, want 1", len(got))
		}
		var sent assistantwire.KBItemsPutParams
		if err := json.Unmarshal(got[0], &sent); err != nil {
			t.Fatal(err)
		}
		if sent.Connector != "feed" {
			t.Fatalf("forwarded connector = %q, want the server-bound id %q", sent.Connector, "feed")
		}
		if len(sent.Items) != len(batch) {
			t.Fatalf("forwarded items = %d, want %d", len(sent.Items), len(batch))
		}
		if sent.Items[0].Source != "forged-source" {
			t.Fatalf("the extmgr hop forwards the decoded program items; the core binds source, got %q", sent.Items[0].Source)
		}
	})

	t.Run("connector without items capability refused", func(t *testing.T) {
		h := newTestManager(t)
		c := proc.New(proc.Config{ID: "tools", Name: "Tools", KB: h.kbFor("tools"),
			Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus}}})
		_, err := progCall[serve.ItemsPutResult](t, c, serve.MItemsPut, serve.ItemsPutParams{
			Items: []kbwire.Item{{Kind: kb.KindEvent, ID: "e1", Title: "x"}},
		})
		if err == nil || !strings.Contains(err.Error(), "items") {
			t.Fatalf("capability refusal err = %v, want a message naming items", err)
		}
	})

	t.Run("switches read-only off and the cap", func(t *testing.T) {
		h, a, c := itemsManager(t)

		// FeedArchive off: errArchiveOff and nothing forwarded.
		if err := h.connectors.SetFeed("feed", connector.FeedArchive, false); err != nil {
			t.Fatal(err)
		}
		_, err := progCall[serve.ItemsPutResult](t, c, serve.MItemsPut, serve.ItemsPutParams{
			Items: []kbwire.Item{{Kind: kb.KindEvent, ID: "e1", Title: "x"}},
		})
		if !errors.Is(err, errArchiveOff) {
			t.Fatalf("feed off err = %v, want errArchiveOff", err)
		}
		if got := a.got(assistantwire.MethodKBItemsPut); len(got) != 0 {
			t.Fatalf("items forwarded with the archive feed off: %d calls", len(got))
		}

		// Connector disabled: the same gate.
		if err := h.connectors.SetFeed("feed", connector.FeedArchive, true); err != nil {
			t.Fatal(err)
		}
		if err := h.connectors.SetEnabled("feed", false); err != nil {
			t.Fatal(err)
		}
		if _, err := progCall[serve.ItemsPutResult](t, c, serve.MItemsPut, serve.ItemsPutParams{
			Items: []kbwire.Item{{Kind: kb.KindEvent, ID: "e1", Title: "x"}},
		}); !errors.Is(err, errArchiveOff) {
			t.Fatalf("connector disabled err = %v, want errArchiveOff", err)
		}
		if got := a.got(assistantwire.MethodKBItemsPut); len(got) != 0 {
			t.Fatalf("items forwarded with the connector disabled: %d calls", len(got))
		}
		if err := h.connectors.SetEnabled("feed", true); err != nil {
			t.Fatal(err)
		}

		// Read-only knowledge base: kb.ErrReadOnly.
		h.hello.Store(&assistantwire.Hello{KB: &assistantwire.KBSettings{ReadOnly: true}})
		if _, err := h.kbFor("feed").PutItems(ctx, []kbwire.Item{{Kind: kb.KindEvent, ID: "e1", Title: "x"}}); !errors.Is(err, kb.ErrReadOnly) {
			t.Fatalf("read-only err = %v, want kb.ErrReadOnly", err)
		}
		h.hello.Store(&assistantwire.Hello{KB: &assistantwire.KBSettings{}})

		// Knowledge base off: errKBOff.
		h.hello.Store(&assistantwire.Hello{KB: &assistantwire.KBSettings{Off: true}})
		if _, err := h.kbFor("feed").PutItems(ctx, []kbwire.Item{{Kind: kb.KindEvent, ID: "e1", Title: "x"}}); !errors.Is(err, errKBOff) {
			t.Fatalf("kb off err = %v, want errKBOff", err)
		}
		h.hello.Store(&assistantwire.Hello{KB: &assistantwire.KBSettings{}})

		// Over the cap (201): rejected before the bus.
		big := itemsBatch(connector.ItemsPerPut+1, "big")
		if _, err := h.kbFor("feed").PutItems(ctx, big); err == nil || !strings.Contains(err.Error(), "too many items") {
			t.Fatalf("201 items err = %v, want the cap error", err)
		}
		if got := a.got(assistantwire.MethodKBItemsPut); len(got) != 0 {
			t.Fatalf("over-cap batch forwarded: %d calls", len(got))
		}

		// Exactly the cap (200): accepted and forwarded whole with the bound connector.
		a.on(assistantwire.MethodKBItemsPut, func(json.RawMessage) (any, error) {
			return map[string]any{"written": 200}, nil
		})
		exact := itemsBatch(connector.ItemsPerPut, "exact")
		out, err := h.kbFor("feed").PutItems(ctx, exact)
		if err != nil {
			t.Fatalf("200 items: %v", err)
		}
		if out.Written != 200 {
			t.Fatalf("200 batch ack = %+v", out)
		}
		got := a.got(assistantwire.MethodKBItemsPut)
		if len(got) != 1 {
			t.Fatalf("200 batch calls = %d, want 1", len(got))
		}
		var sent assistantwire.KBItemsPutParams
		if err := json.Unmarshal(got[0], &sent); err != nil {
			t.Fatal(err)
		}
		if len(sent.Items) != connector.ItemsPerPut || sent.Connector != "feed" {
			t.Fatalf("bound 200 batch: connector=%q items=%d", sent.Connector, len(sent.Items))
		}
	})
}
