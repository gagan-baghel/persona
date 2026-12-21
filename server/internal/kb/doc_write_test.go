package kb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
)

func TestPutDocLifecycleIdempotencyAndIndex(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var indexed []string
	var changes []Change
	e := &Engine{
		Store: st,
		Index: func(kind, id, name string, _ Tagging, _ string, _ time.Time) {
			indexed = append(indexed, kind+"/"+id+":"+name)
		},
		Changed: func(c Change) {
			changes = append(changes, c)
		},
	}
	e.ObserveChanges()
	if err := st.PutProject(&Project{Slug: "health-tracking", Name: "Health Tracking", Kind: "long", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	t1 := time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)
	periodAt := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	res, err := e.PutExtensionDoc(DocWrite{
		ID:       "wearable-weekly-2000-w01",
		Title:    "Weekly Recovery Summary (2000-W01)",
		Summary:  "Average recovery 50%, sleep consistency steady.",
		Body:     "# Week 1\n\n- Recovery average: 50%\n- TokenAlphaUnique\n",
		Category: "Health", // normalized to "health" and forced sensitive=true
		Tags:     []string{"weekly", "wearable", "weekly"},
		At:       periodAt,
		Projects: []string{"health-tracking"},
	}, "wearable-sync", t1)
	if err != nil {
		t.Fatalf("create doc: %v", err)
	}
	if !res.Created || res.Unchanged || res.Revision != 1 || res.Category != "health" || !res.Sensitive || !res.ModifiedAt.Equal(t1) {
		t.Fatalf("unexpected create result: %+v", res)
	}
	if len(indexed) == 0 || indexed[len(indexed)-1] != "docs/wearable-weekly-2000-w01:Weekly Recovery Summary (2000-W01)" {
		t.Fatalf("expected index callback, got %v", indexed)
	}

	// Verify immediate Get, List, Search, Find visibility.
	det, err := e.Get(KindDoc, "wearable-weekly-2000-w01", 0)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if det.Summary != "Average recovery 50%, sleep consistency steady." || !strings.Contains(string(det.Meta), "TokenAlphaUnique") {
		t.Fatalf("detail mismatch: summary=%q meta=%s", det.Summary, det.Meta)
	}
	list := e.List(KindDoc, "")
	if len(list) != 1 || list[0].ID != "wearable-weekly-2000-w01" || !list[0].Updated.Equal(periodAt) || !list[0].ModifiedAt.Equal(t1) ||
		list[0].Revision != 1 || list[0].Category != "health" || !list[0].Sensitive {
		t.Fatalf("list entry mismatch: %+v", list)
	}
	if hits := e.Search("TokenAlphaUnique", false, 10); len(hits) != 1 || hits[0].Path != "docs/wearable-weekly-2000-w01.json" {
		t.Fatalf("search v1 failed: %+v", hits)
	}
	// Build search index on v1 so we prove overwrite invalidates old terms too.
	if _, err := e.UpdateSearchIndex(context.Background()); err != nil {
		t.Fatalf("UpdateSearchIndex v1: %v", err)
	}

	// Idempotent replay with reordered tags and later timestamp must not bump revision or emit change.
	changesBefore := len(changes)
	t2 := t1.Add(time.Hour)
	again, err := e.PutExtensionDoc(DocWrite{
		ID:       "wearable-weekly-2000-w01",
		Title:    "Weekly Recovery Summary (2000-W01)",
		Summary:  "Average recovery 50%, sleep consistency steady.",
		Body:     "# Week 1\n\n- Recovery average: 50%\n- TokenAlphaUnique\n",
		Category: "health",
		Tags:     []string{"wearable", "weekly"},
		At:       periodAt,
		Projects: []string{"health-tracking"},
	}, "wearable-sync", t2)
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if again.Created || !again.Unchanged || again.Revision != 1 || !again.ModifiedAt.Equal(t1) {
		t.Fatalf("expected unchanged replay at rev 1 / t1, got %+v", again)
	}
	if len(changes) != changesBefore {
		t.Fatalf("idempotent replay emitted unexpected change events: %v", changes[changesBefore:])
	}

	// Update with optimistic revision=1 and omitted At (preserves periodAt, updates ModifiedAt & Revision=2).
	rev1 := int64(1)
	t3 := t1.Add(2 * time.Hour)
	upd, err := e.PutExtensionDoc(DocWrite{
		ID:               "wearable-weekly-2000-w01",
		Title:            "Weekly Recovery Summary (2000-W01)",
		Summary:          "Average recovery 60%, HRV improved.",
		Body:             "# Week 1 (revised)\n\n- Recovery average: 60%\n- TokenBetaUnique\n",
		Category:         "health",
		Tags:             []string{"wearable", "weekly"},
		ExpectedRevision: &rev1,
	}, "wearable-sync", t3)
	if err != nil {
		t.Fatalf("update v2: %v", err)
	}
	if upd.Created || upd.Unchanged || upd.Revision != 2 || !upd.ModifiedAt.Equal(t3) {
		t.Fatalf("unexpected v2 result: %+v", upd)
	}
	it, ok := st.Item(KindDoc, "wearable-weekly-2000-w01")
	if !ok || !it.At.Equal(periodAt) || !it.ModifiedAt.Equal(t3) || !it.BodyFetchedAt.Equal(t3) || !it.BodySourceUpdatedAt.Equal(t3) || it.Stale() || it.Revision != 2 || !it.Locked || it.TaggedAt.IsZero() {
		t.Fatalf("stored v2 mismatch: %+v", it)
	}
	if hits := e.Search("TokenBetaUnique", false, 10); len(hits) != 1 {
		t.Fatalf("search v2 new token failed: %+v", hits)
	}
	if hits := e.Search("TokenAlphaUnique", false, 10); len(hits) != 0 {
		t.Fatalf("search v2 stale token still matched: %+v", hits)
	}

	// Retention must keep controlled documents (it.Writer != nil) even when old.
	sel := Defaults()
	days := 1
	sel.Items = []SelectionItem{{Source: "wearable-sync", Kind: ItemDoc, ID: "wearable-weekly-2000-w01", Read: true, Store: true, Days: &days}}
	if pruned := e.pruneDocs(t3.AddDate(1, 0, 0), &sel); pruned != 0 {
		t.Fatalf("pruneDocs removed controlled doc: pruned=%d", pruned)
	}
	if _, ok := st.Item(KindDoc, "wearable-weekly-2000-w01"); !ok {
		t.Fatal("controlled doc disappeared after pruneDocs")
	}
}

func TestPutDocValidationOwnershipAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: st}
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

	// Path traversal and malformed IDs must be rejected without creating any file.
	badIDs := []string{
		"", ".", "..", "../escape", "../../etc/passwd", "a/b", `a\b`, "a..b",
		".hidden", "_leading", "-leading", "trailing.", "trailing_", "has space",
		"semi;colon", strings.Repeat("a", kbwire.DocWriteMaxIDBytes+1),
	}
	for _, bad := range badIDs {
		if _, err := e.PutExtensionDoc(DocWrite{ID: DocID(bad), Title: "T", Body: "B"}, "ext-a", now); !errors.Is(err, ErrBadDoc) {
			t.Errorf("id %q: err=%v, want ErrBadDoc", bad, err)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(dir, KindDoc)); err != nil || len(entries) != 0 {
		t.Fatalf("bad IDs wrote unexpected files: %v %v", entries, err)
	}

	// Invalid fields.
	neg := int64(-1)
	for _, tc := range []struct {
		name string
		w    DocWrite
	}{
		{"blank title", DocWrite{ID: "ok-1", Title: "   ", Body: "body"}},
		{"blank body", DocWrite{ID: "ok-1", Title: "title", Body: "  \n "}},
		{"oversized title", DocWrite{ID: "ok-1", Title: strings.Repeat("x", kbwire.DocWriteMaxTitleRunes+1), Body: "body"}},
		{"oversized summary", DocWrite{ID: "ok-1", Title: "title", Summary: strings.Repeat("x", kbwire.DocWriteMaxSummaryRunes+1), Body: "body"}},
		{"oversized body", DocWrite{ID: "ok-1", Title: "title", Body: strings.Repeat("b", kbwire.DocWriteMaxBodyBytes+1)}},
		{"bad category", DocWrite{ID: "ok-1", Title: "title", Body: "body", Category: "../health"}},
		{"negative expected_revision", DocWrite{ID: "ok-1", Title: "title", Body: "body", ExpectedRevision: &neg}},
		{"unknown project", DocWrite{ID: "ok-1", Title: "title", Body: "body", Projects: []string{"no-such-project"}}},
	} {
		if _, err := e.PutExtensionDoc(tc.w, "ext-a", now); !errors.Is(err, ErrBadDoc) {
			t.Errorf("%s: err=%v, want ErrBadDoc", tc.name, err)
		}
	}

	// Optimistic concurrency on create: expected_revision=1 fails with conflict, expected_revision=0 succeeds.
	rev0, rev1, rev9 := int64(0), int64(1), int64(9)
	if _, err := e.PutExtensionDoc(DocWrite{ID: "doc-1", Title: "T1", Body: "B1", ExpectedRevision: &rev1}, "ext-a", now); !errors.Is(err, ErrDocConflict) {
		t.Fatalf("create with expected_revision=1: %v, want ErrDocConflict", err)
	}
	if res, err := e.PutExtensionDoc(DocWrite{ID: "doc-1", Title: "T1", Body: "B1", ExpectedRevision: &rev0}, "ext-a", now); err != nil || !res.Created || res.Revision != 1 {
		t.Fatalf("create with expected_revision=0: %+v %v", res, err)
	}
	if _, err := e.PutExtensionDoc(DocWrite{ID: "doc-1", Title: "T1", Body: "B2", ExpectedRevision: &rev0}, "ext-a", now); !errors.Is(err, ErrDocConflict) {
		t.Fatalf("update with stale expected_revision=0: %v, want ErrDocConflict", err)
	}
	if _, err := e.PutExtensionDoc(DocWrite{ID: "doc-1", Title: "T1", Body: "B2", ExpectedRevision: &rev9}, "ext-a", now); !errors.Is(err, ErrDocConflict) {
		t.Fatalf("update with wrong expected_revision=9: %v, want ErrDocConflict", err)
	}

	// Ownership: another extension and user cannot overwrite ext-a's doc; nobody can overwrite a connector doc.
	if _, err := e.PutExtensionDoc(DocWrite{ID: "doc-1", Title: "Hijack", Body: "Bad"}, "ext-b", now); !errors.Is(err, ErrNotDocWriter) {
		t.Fatalf("other extension overwrite: %v, want ErrNotDocWriter", err)
	}
	if _, err := e.PutUserDoc(DocWrite{ID: "doc-1", Title: "UserHijack", Body: "Bad"}, now); !errors.Is(err, ErrNotDocWriter) {
		t.Fatalf("user overwrite of ext doc: %v, want ErrNotDocWriter", err)
	}
	if err := st.PutItem(&Item{Kind: KindDoc, ID: "connector-doc", Source: "lark", Title: "Feishu Doc", At: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.PutExtensionDoc(DocWrite{ID: "connector-doc", Title: "Hijack", Body: "Bad"}, "ext-a", now); !errors.Is(err, ErrNotDocWriter) {
		t.Fatalf("overwrite connector doc by ext: %v, want ErrNotDocWriter", err)
	}
	if _, err := e.PutUserDoc(DocWrite{ID: "connector-doc", Title: "Hijack", Body: "Bad"}, now); !errors.Is(err, ErrNotDocWriter) {
		t.Fatalf("overwrite connector doc by user: %v, want ErrNotDocWriter", err)
	}

	// Concurrent writes to the same document stay race-free and strictly monotonic.
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := e.PutUserDoc(DocWrite{
				ID:       "race-doc",
				Title:    "Concurrent Summary",
				Body:     fmt.Sprintf("iteration %d", i),
				Category: "finance",
			}, now.Add(time.Duration(i)*time.Second))
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent PutUserDoc error: %v", err)
	}
	final, ok := st.Item(KindDoc, "race-doc")
	if !ok || final.Revision < 1 || !final.Sensitive || final.Category != "finance" {
		t.Fatalf("final race-doc invalid: %+v", final)
	}
}

func TestRecordingEntryPreservesUpdatedAndExposesModifiedMetadata(t *testing.T) {
	started := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	modified := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	r := &Recording{
		ID:             "11111111-1111-4111-8111-111111111111",
		Name:           "October Kickoff",
		Kind:           RecordingMeeting,
		StartedAt:      started,
		Updated:        modified,
		Revision:       4,
		MinutesVersion: 3,
		Tags:           []string{"planning"},
	}
	en := recordingEntry(r)
	if !en.Updated.Equal(started) {
		t.Fatalf("Updated = %v, want StartedAt %v for backward compatibility", en.Updated, started)
	}
	if !en.ModifiedAt.Equal(modified) || en.Revision != 4 || en.MinutesVersion != 3 {
		t.Fatalf("metadata mismatch: modified_at=%v rev=%d minutes_version=%d", en.ModifiedAt, en.Revision, en.MinutesVersion)
	}
	// JSON serialization omits zero optional metadata on legacy entries.
	legacy := recordingEntry(&Recording{ID: "22222222-2222-4222-8222-222222222222", Name: "Legacy", StartedAt: started})
	raw, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"modified_at", "revision", "minutes_version", "category", "sensitive"} {
		if strings.Contains(string(raw), `"`+field+`"`) {
			t.Errorf("legacy entry unexpectedly serialized %q: %s", field, raw)
		}
	}
	if !slices.Equal(en.Tags, []string{"planning"}) {
		t.Fatalf("tags = %v", en.Tags)
	}
}
