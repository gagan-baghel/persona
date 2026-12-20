package kb

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBodylessItemsFilterUsesMetadataAndMemo(t *testing.T) {
	st := metaCacheTestStore(t)
	for _, id := range []string{"one", "two", "hidden"} {
		it := metaCacheTestItem(KindDoc, id)
		it.Content = ""
		it.BodyHash = ""
		it.BodyState = ""
		it.BodyBytes = 0
		it.SensitiveCategories = nil
		it.URL = "https://example.com/" + id
		it.Source = "example"
		if id == "hidden" {
			it.SensitiveCategories = []string{"health"}
		}
		if err := st.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	st.itemFullReads.Store(0)
	e := &Engine{Store: st}
	hideCalls := 0
	hide := func(sensitive bool, category string) bool {
		hideCalls++
		return sensitive && category == "health"
	}
	ctx := context.Background()
	got, err := e.BodylessItemsFiltered(ctx, []string{KindDoc}, "", 10, time.Time{}, hide)
	if err != nil || len(got) != 2 {
		t.Fatalf("visible bodyless items = %d, err = %v; want 2", len(got), err)
	}
	if reads := st.itemFullReads.Load(); reads != 0 {
		t.Fatalf("BodylessItemsFiltered made %d full Store.Item reads, want 0", reads)
	}
	if hideCalls != 3 {
		t.Fatalf("hide calls = %d, want one per candidate", hideCalls)
	}

	st.itemFullReads.Store(0)
	page, total, err := e.BodylessEntriesPage(ctx, []string{KindDoc}, "", time.Time{}, hide, 0, 10)
	if err != nil || total != 2 || len(page) != 2 {
		t.Fatalf("entries page = %d, total %d, err %v; want 2, 2", len(page), total, err)
	}
	if reads := st.itemFullReads.Load(); reads != 0 {
		t.Fatalf("BodylessEntriesPage made %d full Store.Item reads, want 0", reads)
	}
	empty, total, err := e.BodylessEntriesPage(ctx, []string{KindDoc}, "", time.Time{}, hide, -10, 0)
	if err != nil || total != 2 || len(empty) != 0 {
		t.Fatalf("zero-limit page = %d, total %d, err %v; want no rows and total 2", len(empty), total, err)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := e.BodylessEntriesPage(canceled, []string{KindDoc}, "", time.Time{}, hide, 0, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled page error = %v, want context.Canceled", err)
	}

	// Repeated evaluation of one request's kind/id reuses its memoized visibility decision.
	var memo VisibilityMemo
	calls := 0
	filter := bodylessFilter{hide: func(bool, string) bool {
		calls++
		return false
	}}
	it := &Item{Kind: KindDoc, ID: "one"}
	if !filter.allows(KindDoc, it, &memo) || !filter.allows(KindDoc, it, &memo) {
		t.Fatal("item unexpectedly hidden")
	}
	if calls != 1 || memo.Len() != 1 {
		t.Fatalf("memo hide calls = %d, entries = %d; want 1 and 1", calls, memo.Len())
	}
}

func TestBodylessEntriesPageFallsBackToDirectoryKind(t *testing.T) {
	st := metaCacheTestStore(t)
	if err := writeJSON(st.entityPath(KindDoc, "no-kind"), &Item{
		ID: "no-kind", URL: "https://example.com/no-kind", Source: "example", Seen: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st}
	page, total, err := e.BodylessEntriesPage(context.Background(), []string{KindDoc}, "", time.Time{}, nil, 0, 10)
	if err != nil || total != 1 || len(page) != 1 || page[0].Kind != KindDoc {
		t.Fatalf("page = %+v, total %d, err %v; want directory kind %q", page, total, err, KindDoc)
	}
}
