package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/hub/inboxdelta"
	"github.com/nwverse/persona/server/internal/hub/inboxdelta/deltatest"
	"github.com/nwverse/persona/server/internal/i18n"
)

type sinceAnswer struct {
	Cursor        string          `json:"cursor"`
	Delta         bool            `json:"delta"`
	StoredSources json.RawMessage `json:"stored_sources"`
	Items         []struct {
		ID      string `json:"id"`
		Manager string `json:"manager"`
	} `json:"items"`
	Removed []struct {
		ID      string `json:"id"`
		Manager string `json:"manager"`
	} `json:"removed"`
}

func askSince(t *testing.T, managers map[string]*deltatest.Manager, ids []string, since string) (sinceAnswer, bool) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/inbox?sources=all&since="+since, nil)
	w := httptest.NewRecorder()
	ok := answerSince(w, r, "items", ids, func(w http.ResponseWriter, r *http.Request, id string) {
		if r.URL.Query().Get("sources") != "all" {
			t.Fatalf("the manager was not asked the request's query: %s", r.URL.RawQuery)
		}
		managers[id].Answer(w, r)
	})
	var a sinceAnswer
	if ok {
		if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
			t.Fatal(err)
		}
	} else if w.Body.Len() > 0 || w.Code != http.StatusOK {
		t.Fatal("answerSince wrote something and said to answer as without since")
	}
	return a, ok
}

func stampedIDs(a sinceAnswer) []string {
	var out []string
	for _, it := range a.Items {
		out = append(out, it.Manager+"/"+it.ID)
	}
	return out
}

// Each manager is asked with its part of the merged cursor; a delta from every one is a delta, stamped with its
// manager; one that cannot follow its cursor makes it the whole merged list, every manager asked again without one.
func TestMergedInboxSince(t *testing.T) {
	a := &deltatest.Manager{Lists: [][]string{{"1", "2"}}}
	b := &deltatest.Manager{Lists: [][]string{{"x"}}}
	managers := map[string]*deltatest.Manager{"assistant": a, "m-b": b}
	order := []string{"assistant", "m-b"}

	whole, ok := askSince(t, managers, order, "")
	if !ok || whole.Delta || whole.Cursor == "" || !slices.Equal(stampedIDs(whole), []string{"assistant/1", "assistant/2", "m-b/x"}) {
		t.Fatalf("since empty: %v %+v", ok, whole)
	}
	if got := inboxdelta.Split(whole.Cursor, false, order); got["assistant"] != "c0" || got["m-b"] != "c0" {
		t.Fatalf("merged cursor %q holds %v", whole.Cursor, got)
	}

	a.Lists = append(a.Lists, []string{"2", "3"}) // 1 gone, 3 new
	b.Lists = append(b.Lists, []string{"x", "y"})
	d, ok := askSince(t, managers, order, whole.Cursor)
	if !ok || !d.Delta || !slices.Equal(stampedIDs(d), []string{"assistant/3", "m-b/y"}) {
		t.Fatalf("delta: %v %+v", ok, d)
	}
	if len(d.Removed) != 1 || d.Removed[0].ID != "1" || d.Removed[0].Manager != "assistant" {
		t.Fatalf("removed %+v, want assistant/1", d.Removed)
	}
	if a.Asked[len(a.Asked)-1] != "c0" || b.Asked[len(b.Asked)-1] != "c0" {
		t.Fatalf("each manager asked with its own cursor: %v %v", a.Asked, b.Asked)
	}

	// m-b restarted: its cursor names nothing; the answer is the whole merged list, the assistant asked again too.
	b.Lists = [][]string{{"x", "y", "z"}}
	re, ok := askSince(t, managers, order, d.Cursor)
	if !ok || re.Delta || !slices.Equal(stampedIDs(re), []string{"assistant/2", "assistant/3", "m-b/x", "m-b/y", "m-b/z"}) {
		t.Fatalf("after a restart: %v %+v", ok, re)
	}
	if a.Asked[len(a.Asked)-1] != "" {
		t.Fatalf("the assistant was not asked again for its whole list: %v", a.Asked)
	}

	// A failing manager, or one that knows no cursors, and the request goes as without since.
	b.Fail = true
	if _, ok := askSince(t, managers, order, re.Cursor); ok {
		t.Fatal("a failing manager was answered as a delta")
	}
	b.Fail, b.NoSince = false, true
	if _, ok := askSince(t, managers, order, re.Cursor); ok {
		t.Fatal("a manager without cursors was answered with one")
	}
}

func TestMergedInboxSinceRosterChange(t *testing.T) {
	both := []string{"assistant", "other"}
	one := []string{"assistant"}
	for _, tc := range []struct {
		name          string
		before, after []string
	}{
		{"left", both, one},
		{"joined", one, both},
		{"new default", both, []string{"other", "assistant"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			managers := map[string]*deltatest.Manager{
				"assistant": {Lists: [][]string{{"same-id"}}},
				"other":     {Lists: [][]string{{"same-id"}}},
			}
			first, _ := askSince(t, managers, tc.before, "0")
			want, _ := askSince(t, managers, tc.after, "0")
			for _, m := range managers {
				m.Asked = nil
			}
			got, ok := askSince(t, managers, tc.after, first.Cursor)
			if !ok || got.Delta || got.Cursor != want.Cursor || !slices.Equal(stampedIDs(got), stampedIDs(want)) {
				t.Fatalf("roster change: got %+v, want a fresh list %+v", got, want)
			}
			for _, id := range tc.after {
				if asked := managers[id].Asked; !slices.Equal(asked, []string{""}) {
					t.Fatalf("%s asked with %q, want a single whole-list read", id, asked)
				}
			}
			next, ok := askSince(t, managers, tc.after, got.Cursor)
			if !ok || !next.Delta || len(next.Items)+len(next.Removed) != 0 {
				t.Fatalf("expected deltas to resume: %+v", next)
			}
		})
	}
}

func TestMergedInboxSinceCarriesStoredSources(t *testing.T) {
	a := &deltatest.Manager{Lists: [][]string{{"1"}}, Stored: &assistantwire.InboxStoredSources{Lark: true}}
	b := &deltatest.Manager{Lists: [][]string{{"x"}}, Stored: &assistantwire.InboxStoredSources{Mail: true}}
	managers := map[string]*deltatest.Manager{"assistant": a, "m-b": b}
	whole, ok := askSince(t, managers, []string{"assistant", "m-b"}, "")
	var stored assistantwire.InboxStoredSources
	if !ok || json.Unmarshal(whole.StoredSources, &stored) != nil || !stored.Lark || !stored.Mail {
		t.Fatalf("whole response: %v stored_sources %s, want Lark and mail", ok, whole.StoredSources)
	}

	b.Stored = nil
	mixed, ok := askSince(t, managers, []string{"assistant", "m-b"}, whole.Cursor)
	if !ok || string(mixed.StoredSources) != "null" {
		t.Fatalf("mixed-version response: %v stored_sources %s, want null", ok, mixed.StoredSources)
	}
}

func TestMergedInboxFoldedOmitCursor(t *testing.T) {
	// An older manager that supports since can return exactly the same cursor in both queries.
	older := &deltatest.Manager{Lists: [][]string{{"noise"}}}
	get := func(folded, since string) sinceAnswer {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/api/v1/inbox?sources=all&since="+since+folded, nil)
		w := httptest.NewRecorder()
		if !answerSince(w, r, "items", []string{"assistant"}, func(w http.ResponseWriter, r *http.Request, _ string) {
			if r.URL.Query().Get("folded") != strings.TrimPrefix(folded, "&folded=") || r.URL.Query().Get("sources") != "all" {
				t.Fatalf("relayed query: %q", r.URL.RawQuery)
			}
			older.Answer(w, r)
		}) {
			t.Fatal("expected a merged response with a cursor")
		}
		var out sinceAnswer
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	const omit = "&folded=omit"
	full, trimmed := get("", "0"), get(omit, "0")
	if !strings.HasPrefix(trimmed.Cursor, "m1.") || full.Cursor == trimmed.Cursor {
		t.Fatalf("merged cursor for each shape: %q and %q", full.Cursor, trimmed.Cursor)
	}
	for _, shape := range []struct{ query, same, other string }{{"", full.Cursor, trimmed.Cursor}, {omit, trimmed.Cursor, full.Cursor}} {
		if next := get(shape.query, shape.same); !next.Delta || next.Cursor != shape.same || len(next.Items) != 0 {
			t.Fatalf("same shape: %+v", next)
		}
		if next := get(shape.query, shape.other); next.Delta || next.Cursor != shape.same || !slices.Equal(stampedIDs(next), []string{"assistant/noise"}) {
			t.Fatalf("cross-shape read should replace the list and keep the old manager's row: %+v", next)
		}
	}
}

func TestMergedInboxInitialSubset(t *testing.T) {
	deltatest.CheckInitialSubset(t, answerSince)
}

func FuzzMergedInboxSince(f *testing.F) {
	for _, c := range mergeCases(f) {
		if c.key == "items" {
			f.Add(c.answers[0].body)
		}
	}
	f.Add([]byte(`{"items":[],"CURSOR":"later","note":"<&>"}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		var forms inboxForms
		deltatest.Compare(t, raw, func(ids []string, bodies [][]byte) ([]byte, []byte) {
			answers := make([]listAnswer, len(ids))
			for i, id := range ids {
				answers[i] = listOf(id, 200, string(bodies[i]))
			}
			got := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/api/v1/inbox?sources=all&since=0", nil)
			if !answerSince(got, r, "items", ids, func(w http.ResponseWriter, r *http.Request, id string) {
				w.(*bufferedWriter).localize = &inboxLocalize{forms: &forms, slot: inboxSlot{route: r.URL.Path, manager: id, lang: i18n.En}}
				_, _ = w.Write(bodies[slices.Index(ids, id)])
			}) {
				t.Fatal("unexpected fallback")
			}
			want := inboxMerge(&inboxForms{}, i18n.En, r.URL.Path, "items", answers)
			return got.Body.Bytes(), want.Body.Bytes()
		})
	})
}
