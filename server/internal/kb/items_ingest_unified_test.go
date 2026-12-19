package kb

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

// unifiedItemsSource is the pull-side ItemSource for the parity check: it returns one fixed batch and no titles.
type unifiedItemsSource struct {
	items []kbwire.Item
}

func (s *unifiedItemsSource) Items(context.Context) ([]kbwire.Item, error) { return s.items, nil }
func (s *unifiedItemsSource) DocTitle(context.Context, string) string      { return "" }

// recordingTagModel is a tagging Model that records the rendered input and answers a tag for the one fresh event
// the test batch asks about.
type recordingTagModel struct {
	prompts []string
}

func (m *recordingTagModel) JSONMax(_ context.Context, _, user string, _ int, out any) error {
	m.prompts = append(m.prompts, user)
	reply := `{"items":[{"id":"events/fresh","importance":"P2","relevance":50,"tags":["tagged"]}]}`
	return json.Unmarshal([]byte(reply), out)
}

// itemShape is the wire-relevant identity of a stored item for push/pull parity; Seen is set at ingestion time
// and intentionally excluded.
type itemShape struct {
	Kind     string
	Source   string
	ID       string
	Title    string
	At       time.Time
	TaggedAt time.Time
	Signals  []string
}

func shapeOf(it *Item) itemShape {
	return itemShape{Kind: it.Kind, Source: it.Source, ID: it.ID, Title: it.Title,
		At: it.At.UTC(), TaggedAt: it.TaggedAt.UTC(), Signals: slices.Clone(it.Signals)}
}

func sameShape(a, b itemShape) bool {
	return a.Kind == b.Kind && a.Source == b.Source && a.ID == b.ID && a.Title == b.Title &&
		a.At.Equal(b.At) && a.TaggedAt.Equal(b.TaggedAt) && slices.Equal(a.Signals, b.Signals)
}

// TestIngestItemsUnifiedWithCollectItems holds the single ingestion invariant: the connector.items.put push
// (Engine.IngestItems) and the items.list pull (Engine.CollectItems) store the same batch identically, and the
// core's counting and gates cover new writes, idempotent same-ID skips, cross-source ownership protection, the
// document Selection gate and historical TaggedAt (which must not be re-tagged).
func TestIngestItemsUnifiedWithCollectItems(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 5, 8, 0, 0, 0, time.UTC)
	historicalTagged := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	batch := []kbwire.Item{
		{Kind: KindEvent, ID: "evt-hist", Title: "Historical calendar event", At: at.Add(-20 * 24 * time.Hour), TaggedAt: historicalTagged},
		{Kind: KindMeeting, Content: "Body", ID: "mtg-1", Title: "Weekly sync", At: at},
		{Kind: KindDoc, Content: "Body", ID: "doc-1", Title: "Design note", At: at, Signals: []string{kbwire.SignalAuthored}},
	}
	ids := []string{"evt-hist", "mtg-1", "doc-1"}

	// Push path: IngestItems is the shared core directly.
	pushStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	push := &Engine{Store: pushStore}
	res, err := push.IngestItems(ctx, "connector-a", batch)
	if err != nil {
		t.Fatalf("push IngestItems: %v", err)
	}
	if res != (ingestItemsResult{Written: 3}) {
		t.Fatalf("first push counts = %+v, want {Written:3}", res)
	}

	// Pull path: CollectItems fetches the same batch from an ItemSource and runs the same core.
	pullStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pull := &Engine{Store: pullStore}
	if err := pull.CollectItems(ctx, &unifiedItemsSource{items: batch}, "connector-a"); err != nil {
		t.Fatalf("pull CollectItems: %v", err)
	}
	for _, id := range ids {
		kind := KindEvent
		if id == "mtg-1" {
			kind = KindMeeting
		}
		if id == "doc-1" {
			kind = KindDoc
		}
		pi, ok := pushStore.Item(kind, id)
		if !ok {
			t.Fatalf("push store missing %s/%s", kind, id)
		}
		li, ok := pullStore.Item(kind, id)
		if !ok {
			t.Fatalf("pull store missing %s/%s", kind, id)
		}
		if !sameShape(shapeOf(pi), shapeOf(li)) {
			t.Errorf("push/pull stored %s/%s differ:\n push=%+v\n pull=%+v", kind, id, shapeOf(pi), shapeOf(li))
		}
	}

	// Same batch again: every item is unchanged and idempotently skipped, with no write or update counted.
	resAgain, err := push.IngestItems(ctx, "connector-a", batch)
	if err != nil {
		t.Fatalf("idempotent re-push: %v", err)
	}
	if resAgain != (ingestItemsResult{Skipped: 3}) {
		t.Fatalf("idempotent re-push counts = %+v, want {Skipped:3}", resAgain)
	}

	// Cross-source protection: an item already owned by another connector is skipped and never overwritten.
	ownerStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ownerEng := &Engine{Store: ownerStore}
	if err := ownerStore.PutItem(&Item{Kind: KindEvent, ID: "evt-owned", Source: "connector-b", Title: "Owned by B", At: at}); err != nil {
		t.Fatal(err)
	}
	resOwner, err := ownerEng.IngestItems(ctx, "connector-a", []kbwire.Item{
		{Kind: KindEvent, ID: "evt-owned", Title: "Claimed by A", At: at},
	})
	if err != nil {
		t.Fatalf("cross-source ingest: %v", err)
	}
	if resOwner.Written != 0 || resOwner.Updated != 0 || resOwner.Skipped != 1 {
		t.Fatalf("cross-source counts = %+v, want {Skipped:1}", resOwner)
	}
	owned, ok := ownerStore.Item(KindEvent, "evt-owned")
	if !ok || owned.Source != "connector-b" || owned.Title != "Owned by B" {
		t.Fatalf("cross-source item was overwritten: %+v ok=%v", owned, ok)
	}

	// Document Selection gate: a per-item read=false document is skipped even with a strong signal; the selected
	// document is written.
	selStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	selEng := &Engine{Store: selStore, Selection: func() *Selection {
		return sel(func(s *Selection) {
			s.SetItem(SelectionItem{Source: "connector-a", Kind: ItemDoc, ID: "doc-blocked", Read: false})
		})
	}}
	resSel, err := selEng.IngestItems(ctx, "connector-a", []kbwire.Item{
		{Kind: KindDoc, ID: "doc-blocked", Title: "Blocked by selection", Signals: []string{kbwire.SignalAuthored}},
		{Kind: KindDoc, ID: "doc-kept", Title: "Kept by selection", Signals: []string{kbwire.SignalAuthored}},
	})
	if err != nil {
		t.Fatalf("selection ingest: %v", err)
	}
	if resSel.Written != 1 || resSel.Skipped != 1 {
		t.Fatalf("selection counts = %+v, want {Written:1 Skipped:1}", resSel)
	}
	if _, ok := selStore.Item(KindDoc, "doc-blocked"); ok {
		t.Fatal("a selection-rejected document was stored")
	}
	if _, ok := selStore.Item(KindDoc, "doc-kept"); !ok {
		t.Fatal("a selection-accepted document was not stored")
	}

	// Historical items arrive with TaggedAt already set (a backfill of old windows): the core preserves it and
	// TagItems must not spend a model call on them; only the untagged fresh event is sent for tagging.
	tagStore, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	model := &recordingTagModel{}
	tagEng := &Engine{Store: tagStore, Model: model, Owner: "me", Logf: func(string, ...any) {}}
	resTag, err := tagEng.IngestItems(ctx, "connector-a", []kbwire.Item{
		{Kind: KindEvent, ID: "hist", Title: "Historical event", At: historicalTagged, TaggedAt: historicalTagged},
		{Kind: KindEvent, ID: "fresh", Title: "Fresh event", At: at},
	})
	if err != nil {
		t.Fatalf("tagging fixture ingest: %v", err)
	}
	if resTag.Written != 2 {
		t.Fatalf("tagging fixture counts = %+v, want Written:2", resTag)
	}
	if _, err := tagEng.TagItems(ctx, 10); err != nil {
		t.Fatalf("TagItems: %v", err)
	}
	if len(model.prompts) != 1 {
		t.Fatalf("tagging model calls = %d, want 1 (only the untagged batch)", len(model.prompts))
	}
	prompt := model.prompts[0]
	if !strings.Contains(prompt, "events/fresh") || strings.Contains(prompt, "events/hist") {
		t.Fatalf("tagging input must name only events/fresh, got: %s", prompt)
	}
	hist, ok := tagStore.Item(KindEvent, "hist")
	if !ok || !hist.TaggedAt.Equal(historicalTagged) {
		t.Fatalf("historical TaggedAt not preserved: %+v ok=%v", hist, ok)
	}
	fresh, ok := tagStore.Item(KindEvent, "fresh")
	if !ok || fresh.TaggedAt.IsZero() {
		t.Fatalf("the fresh event should have been tagged: %+v ok=%v", fresh, ok)
	}
}
