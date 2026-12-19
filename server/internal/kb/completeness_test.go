package kb

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

func TestBodyEnvelope(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	it := ItemFromWire(kbwire.Item{Kind: KindDoc, Content: "café", ModifiedAt: at.Add(time.Hour), BodyFetchedAt: at})
	if it.BodyState != "complete" || it.BodyBytes != 5 || !it.Stale() || it.MetadataOnly() {
		t.Fatal(it)
	}
	it.BodySourceUpdatedAt = at
	if it.Stale() {
		t.Fatal("equal timestamps are fresh")
	}
	for _, state := range []string{"pending_sync", "truncated", "denied_permission", "restricted_l4", "unsupported_type", "no_minutes", "not_found", "too_large"} {
		it.BodyState = state
		if !it.MetadataOnly() {
			t.Fatal(state)
		}
	}
}

func TestMetadataOnlyTagAndRefill(t *testing.T) {
	m := &tagReplyModel{fn: func(_ context.Context, _, _ string, out any) error {
		return json.Unmarshal([]byte(`{"items":[{"id":"meetings/one","importance":"P1","relevance":90}]}`), out)
	}}
	e := testEngine(t, m)
	ctx := context.Background()
	w := kbwire.Item{Kind: KindMeeting, ID: "one", Title: "Meeting", BodyState: "pending_sync"}
	put := func() {
		t.Helper()
		if _, err := e.IngestItems(ctx, "example", []kbwire.Item{w}); err != nil {
			t.Fatal(err)
		}
	}
	put()
	if _, err := e.TagItems(ctx, 1); err != nil || m.calls != 0 {
		t.Fatal(err, m.calls)
	}
	project := &Project{Slug: "example", Items: []string{"meetings/one"}}
	if sources := e.projectSources(project, e.projectSourceLookup()); len(sources) != 0 {
		t.Fatal(sources)
	}
	legacy, _ := e.Store.Item(KindMeeting, "one")
	legacy.BodyState = ""
	legacy.TaggedAt = time.Now().UTC()
	if err := e.Store.PutItem(legacy); err != nil {
		t.Fatal(err)
	}
	w.Content = "minutes"
	w.BodyState = ""
	put()
	if it, _ := e.Store.Item(KindMeeting, w.ID); !it.TaggedAt.IsZero() {
		t.Fatal("refill must reset tagging")
	}
	if _, err := e.TagItems(ctx, 1); err != nil || m.calls != 1 {
		t.Fatal(err, m.calls)
	}
	if it, _ := e.Store.Item(KindMeeting, w.ID); it.TaggedAt.IsZero() || it.Importance != "P1" {
		t.Fatal(it)
	}
	if sources := e.projectSources(project, e.projectSourceLookup()); len(sources) != 1 {
		t.Fatal(sources)
	}
	w.Content = ""
	w.Title = "Renamed"
	put()
	it, ok := e.Store.Item(KindMeeting, "one")
	if !ok || it.MetadataOnly() || it.BodyBytes != 7 || it.Content != "minutes" || it.Title != "Renamed" {
		t.Fatal(it)
	}
}

func TestCanonicalBodyCompletion(t *testing.T) {
	e := testEngine(t, nil)
	w := kbwire.Item{Kind: KindMeeting, ID: "meeting", CanonicalKey: "meeting:one", Revision: 4, Title: "Agenda", BodyState: "truncated", Content: "partial"}
	collect(t, e, "example", w)
	w.BodyState = "complete"
	w.Content = "complete transcript"
	w.BodyHash = "second"
	collect(t, e, "second", w)
	w.Revision = 3
	w.BodyState = "pending_sync"
	w.Content = ""
	collect(t, e, "example", w)
	it, ok := e.Store.Item(KindMeeting, w.ID)
	if !ok || it.BodyState != "complete" || it.Content != "complete transcript" || it.BodyBytes != len(it.Content) {
		t.Fatal(it)
	}
}

func TestCanonicalShellState(t *testing.T) {
	e := testEngine(t, nil)
	w := kbwire.Item{Kind: KindDoc, ID: "stub", Title: "Outline", CanonicalKey: "doc:shared"}
	collect(t, e, "first", w)
	for _, state := range []string{"denied_permission", "restricted_l4", "too_large", "not_found"} {
		w.BodyState = state
		collect(t, e, "second", w)
		if it, ok := e.Store.Item(KindDoc, w.ID); !ok || it.BodyState != state || it.Source != "first" {
			t.Fatal(it)
		}
	}
}

func TestBodyRefreshKeepsTags(t *testing.T) {
	for _, mode := range []string{"plain", "canonical", "collected"} {
		t.Run(mode, func(t *testing.T) {
			e := testEngine(t, nil)
			w := kbwire.Item{Kind: KindMeeting, ID: "one", Title: "Agenda", Content: "notes", BodyFetchedAt: time.Now().UTC()}
			if mode == "canonical" {
				w.CanonicalKey = "meeting:one"
			}
			put := func() {
				if mode == "collected" {
					it := ItemFromWire(w)
					it.Source = "example"
					if _, err := e.PutCollectedItem(&it); err != nil {
						t.Fatal(err)
					}
				} else {
					collect(t, e, "example", w)
				}
			}
			put()
			it, _ := e.Store.Item(w.Kind, w.ID)
			tagged := w.BodyFetchedAt
			it.TaggedAt = tagged
			if err := e.Store.PutItem(it); err != nil {
				t.Fatal(err)
			}
			w.BodyFetchedAt = tagged.Add(time.Hour)
			w.BodySourceUpdatedAt = tagged.Add(2 * time.Hour)
			put()
			got, _ := e.Store.Item(w.Kind, w.ID)
			if !got.TaggedAt.Equal(tagged) || !got.BodyFetchedAt.Equal(w.BodyFetchedAt) || !got.Stale() {
				t.Fatal(got)
			}
		})
	}
}

func TestBodyValidationAndConcurrentTagRefresh(t *testing.T) {
	invalid := ItemFromWire(kbwire.Item{Kind: KindDoc, BodyState: "other", BodyBytes: -1, Content: "abc"})
	if invalid.BodyState != "complete" || invalid.BodyBytes != 3 {
		t.Fatal(invalid)
	}
	shell := ItemFromWire(kbwire.Item{Kind: KindDoc, BodyState: "complete", BodyBytes: -1})
	if !shell.MetadataOnly() || shell.BodyState != "" || shell.BodyBytes != 0 {
		t.Fatal(shell)
	}
	m := &tagReplyModel{}
	e := testEngine(t, m)
	it := &Item{Kind: KindDoc, ID: "one", Title: "Agenda", Content: "v1"}
	if err := e.Store.PutItem(it); err != nil {
		t.Fatal(err)
	}
	m.fn = func(_ context.Context, _, _ string, out any) error {
		if m.calls == 1 {
			it.Content = "v2"
			if err := e.Store.PutItem(it); err != nil {
				t.Fatal(err)
			}
		}
		return json.Unmarshal([]byte(`{"items":[{"id":"docs/one","importance":"P2","relevance":80}]}`), out)
	}
	for i := 1; i <= 2; i++ {
		if _, err := e.TagItems(context.Background(), 1); err != nil || m.calls != i {
			t.Fatal(i, m.calls, err)
		}
	}
}
