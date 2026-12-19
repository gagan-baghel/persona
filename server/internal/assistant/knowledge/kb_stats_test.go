package knowledge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// GET /api/v1/kb/stats counts what each kind's list shows, measures the data directory at most every
// kbStatsDiskEvery (the search index apart) and says how far the index is. All names are placeholders.
func TestKBStats(t *testing.T) {
	s := kbServiceOn(t, newFakeHub(), newKBStore(), t.TempDir(), nil)
	e := kbEng(t, s)
	for _, p := range []*kb.Project{{Slug: "app", Name: "App"}, {Slug: "site", Name: "Site"}, {Slug: "old", Name: "Old", Status: "merged"}} {
		if err := e.Store.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Store.PutChat(&kb.Chat{ID: "lark-a", Source: "lark", SourceID: "a", Kind: "group", Name: "Team"}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []*kb.Person{{ID: "lark-u1", Name: "Alex"}, {ID: "lark-u2", Name: "Sam", Status: "ignored"}} {
		if err := e.Store.PutPerson(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, it := range []*kb.Item{{Kind: kb.KindDoc, ID: "d1", Title: "Plan"}, {Kind: kb.KindDoc, ID: "d2"}, {Kind: kb.KindMeeting, ID: "m1", Title: "Weekly"}} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}
	get := func() (int, assistantwire.KBStats, map[string]json.RawMessage) {
		t.Helper()
		rec := httptest.NewRecorder()
		serveHTTP(s, rec, httptest.NewRequest(http.MethodGet, "/api/v1/kb/stats", nil))
		var out assistantwire.KBStats
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		_ = json.Unmarshal(rec.Body.Bytes(), &raw)
		return rec.Code, out, raw
	}
	start := time.Now()
	code, out, raw := get()
	want := assistantwire.KBEntryCounts{Projects: 2, Chats: 1, People: 1, Docs: 1, Meetings: 1, Total: 6}
	if code != http.StatusOK || out.Entries != want {
		t.Fatalf("%d entries %+v, want %+v", code, out.Entries, want)
	}
	if out.Disk.Bytes <= 0 || out.Disk.IndexBytes != 0 || out.Disk.MeasuredAt.Before(start.Add(-time.Second)) || out.Search.Ready ||
		!out.Search.UpdatedAt.IsZero() || strings.Contains(string(raw["search_index"]), "updated_at") {
		t.Fatalf("disk %+v index %+v (%s)", out.Disk, out.Search, raw["search_index"])
	}

	// Measured again only after kbStatsDiskEvery: a file written meanwhile shows then.
	if err := os.WriteFile(filepath.Join(e.Store.Dir, "docs", "extra.bin"), make([]byte, 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, again, _ := get(); again.Disk != out.Disk {
		t.Fatalf("measured again at once: %+v, then %+v", out.Disk, again.Disk)
	}
	later := out.Disk.MeasuredAt.Add(kbStatsDiskEvery)
	st, err := s.kbStats(context.Background(), e, later)
	if err != nil || st.Disk.Bytes < out.Disk.Bytes+4096 || !st.Disk.MeasuredAt.Equal(later.UTC()) {
		t.Fatalf("after %s: %+v (%v), before %+v", kbStatsDiskEvery, st.Disk, err, out.Disk)
	}

	// Once the index is built: ready, its time, and its size apart from the files'.
	if _, err := e.UpdateSearchIndex(context.Background()); err != nil {
		t.Fatal(err)
	}
	st, err = s.kbStats(context.Background(), e, later.Add(kbStatsDiskEvery))
	if err != nil || !st.Search.Ready || st.Search.UpdatedAt.IsZero() || st.Disk.IndexBytes <= 0 || st.Disk.Bytes != out.Disk.Bytes+4096 {
		t.Fatalf("indexed: %+v (%v)", st, err)
	}
}

// With the knowledge base off the route answers as the other knowledge-base routes do.
func TestKBStatsOff(t *testing.T) {
	off := newComponent(t, newFakeHub(), nil, Options{})
	rec := httptest.NewRecorder()
	serveHTTP(off, rec, httptest.NewRequest(http.MethodGet, "/api/v1/kb/stats", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), assistantwire.CodeKBDisabled) {
		t.Fatalf("off: %d %s", rec.Code, rec.Body)
	}
}
