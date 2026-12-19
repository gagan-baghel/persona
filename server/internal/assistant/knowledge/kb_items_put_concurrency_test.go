package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// TestPutItemsConcurrentWithCollectAndForget runs the three item-writing paths at once under `go test -race`:
// the connector.items.put push (Component.PutItems, itemWrites only), the items.list pull
// (Component.CollectItems, sourceWrites → itemWrites at ingestion) and Forget (sourceWrites → postWrites →
// itemWrites). It asserts no data race or deadlock (the bounded storm joins), that a pushed item's source is
// server-bound to the component's connector even when the wire item carries another source, and that a final
// Forget after all writers joined drains every example-owned item so none is resurrected.
func TestPutItemsConcurrentWithCollectAndForget(t *testing.T) {
	f := newFakeHub()
	f.answerApp(assistantwire.AppConnectors, assistantwire.ConnectorsArchives, func(json.RawMessage) (any, error) {
		return assistantwire.Archives{Items: []string{"example"}}, nil
	})
	pullBatch := []kbwire.Item{
		{Kind: kb.KindEvent, ID: "pull-shared-1", Title: "Pulled shared event", At: time.Now().UTC()},
		{Kind: kb.KindMeeting, ID: "pull-meeting-1", Title: "Pulled meeting", At: time.Now().UTC()},
		{Kind: kb.KindDoc, ID: "pull-doc-1", Title: "Pulled document", At: time.Now().UTC(), Signals: []string{kbwire.SignalAuthored}},
	}
	f.answerApp(assistantwire.AppConnectors, assistantwire.ConnectorsItems, func(json.RawMessage) (any, error) {
		return assistantwire.KBItems{Items: pullBatch}, nil
	})

	s := newKBService(t, f)
	e := kbEng(t, s)
	e.Model = nil
	e.ModelFor = nil

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	reportErr := func(format string, args ...any) {
		t.Helper()
		t.Errorf(format, args...)
	}

	// Pushers: distinct id shards through the real PutItems → IngestItems path.
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for r := 0; r < 10; r++ {
				items := make([]kbwire.Item, 8)
				for i := range items {
					id := fmt.Sprintf("push-%d-%d-%d", g, r, i)
					items[i] = kbwire.Item{Kind: kb.KindEvent, ID: id, Title: "Pushed " + id, At: time.Now().UTC()}
					if g == 0 && r == 0 && i == 0 {
						// A program-forged source must be replaced by the bound connector at the core.
						items[i].Source = "forged-source"
					}
				}
				if _, err := s.PutItems(ctx, assistantwire.KBItemsPutParams{Connector: "example", Items: items}); err != nil && ctx.Err() == nil {
					reportErr("PutItems shard %d round %d: %v", g, r, err)
					return
				}
			}
		}(g)
	}

	// Pullers: repeated CollectItems rounds over the fake connector.
	for g := 0; g < 3; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < 6; r++ {
				if ctx.Err() != nil {
					return
				}
				s.CollectItems(ctx, e, false)
			}
		}()
	}

	// Forgetters: repeated deletions racing the writes (the lock order must stay deadlock-free).
	for g := 0; g < 2; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < 3; r++ {
				if ctx.Err() != nil {
					return
				}
				if _, err := s.Forget(ctx, "example"); err != nil && ctx.Err() == nil {
					reportErr("Forget round %d: %v", r, err)
					return
				}
			}
		}()
	}

	// A deadlock would leave wg.Wait past the test's own timeout; fail loudly instead of hanging the gate.
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(40 * time.Second):
		cancel()
		t.Fatal("concurrent PutItems/CollectItems/Forget deadlocked or did not finish in time")
	}

	// The server-bound source is enforced at the ingestion core even for a forged wire source.
	if _, err := s.PutItems(context.Background(), assistantwire.KBItemsPutParams{
		Connector: "example",
		Items:     []kbwire.Item{{Kind: kb.KindEvent, ID: "binding-check", Title: "Binding check", Source: "forged-source", At: time.Now().UTC()}},
	}); err != nil {
		t.Fatalf("binding PutItems: %v", err)
	}
	bound, ok := e.Store.Item(kb.KindEvent, "binding-check")
	if !ok {
		t.Fatal("binding-check item not stored")
	}
	if bound.Source != "example" {
		t.Fatalf("pushed item source = %q, want the bound connector %q", bound.Source, "example")
	}

	// Final drain: every writer has joined; Forget under the ordered locks removes all example-owned items and
	// nothing writes afterward, so no deleted item is resurrected.
	if _, err := s.Forget(context.Background(), "example"); err != nil {
		t.Fatalf("final Forget: %v", err)
	}
	for _, kind := range []string{kb.KindDoc, kb.KindMeeting, kb.KindEvent} {
		for _, it := range e.Store.Items(kind) {
			// Every item in this storm is ingested through Component.PutItems/CollectItems with the bound
			// connector "example", which sets Item.Source on the way into the core; itemSource is an unexported
			// kb helper and is not reachable from the knowledge package.
			if it.Source == "example" {
				t.Fatalf("item %s/%s survived the final Forget (source=%q)", kind, it.ID, it.Source)
			}
		}
	}
	if _, ok := e.Store.Item(kb.KindEvent, "binding-check"); ok {
		t.Fatal("the binding-check item was resurrected/left after the final Forget")
	}
}
