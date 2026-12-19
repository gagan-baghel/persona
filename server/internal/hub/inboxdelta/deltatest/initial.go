package deltatest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/hub/inboxdelta"
)

// CheckInitialSubset exercises the real Hub merge with managers that honor
// a partial read. The manager selection, merged cursor and timings must agree.
func CheckInitialSubset(t *testing.T, answerSince func(http.ResponseWriter, *http.Request, string, []string, func(http.ResponseWriter, *http.Request, string)) bool) {
	t.Helper()
	for _, tc := range []struct {
		query   string
		ids     []string
		initial bool
	}{
		{"sources=all&since=0&first=50", []string{"one"}, true},
		{"sources=all&since=0&first=50", []string{"one", "two"}, false},
		{"sources=all&since=0", []string{"one"}, false},
		{"sources=all&since=invalid&first=50", []string{"one"}, false},
		{"sources=all&since=0&first=50&folded=omit", []string{"one"}, false},
	} {
		r := httptest.NewRequest("GET", "/api/v1/inbox?"+tc.query, nil)
		w := httptest.NewRecorder()
		ok := answerSince(w, r, "items", tc.ids, func(w http.ResponseWriter, r *http.Request, id string) {
			first := r.URL.Query().Get("first") == "50" && r.URL.Query().Get("since") == "0"
			if tc.initial != first {
				t.Fatalf("initial=%v for %v", first, tc)
			}
			w.Header().Set("Server-Timing", "inbox_wait;dur=1.125")
			_ = json.NewEncoder(w).Encode(map[string]any{"cursor": "a", "partial": first, "items": []map[string]string{{"id": "x"}}})
		})
		var got struct {
			Partial bool
			Cursor  string
			Items   []struct{ Manager string }
		}
		if !ok || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Partial != tc.initial || len(got.Items) != len(tc.ids) || got.Items[0].Manager != "one" || inboxdelta.Split(got.Cursor, r.URL.Query().Get("folded") == "omit", tc.ids)["one"] != "a" {
			t.Fatalf("%v: %s", tc, w.Body.String())
		}
		timing := strings.Join(w.Header().Values("Server-Timing"), ",")
		if !strings.Contains(timing, "inbox_merge;dur=") || tc.initial && !strings.Contains(timing, "inbox_wait;dur=1.125") {
			t.Fatalf("timing: %s", timing)
		}
	}

	// A peer must not return a partial list outside the initial single-manager read.
	for _, tc := range []struct {
		query string
		ids   []string
		body  string
	}{
		{"since=0", []string{"one"}, `{"cursor":"a","partial":true,"items":[]}`},
		{"since=0&first=50", []string{"one", "two"}, `{"cursor":"a","partial":true,"items":[]}`},
		{"since=0&first=50", []string{"one"}, `{"cursor":"a","delta":true,"partial":true,"items":[]}`},
		{"since=0", []string{"one"}, `{"cursor":"a","items":[}`},
		{"since=0", []string{"one"}, `{"cursor":"a","CURSOR":"","items":[]}`},
	} {
		r := httptest.NewRequest("GET", "/api/v1/inbox?sources=all&"+tc.query, nil)
		w := httptest.NewRecorder()
		ok := answerSince(w, r, "items", tc.ids, func(w http.ResponseWriter, r *http.Request, id string) {
			_, _ = w.Write([]byte(tc.body))
		})
		if ok || w.Body.Len() != 0 || len(w.Header()) != 0 {
			t.Fatalf("expected unwritten fallback for %v, got %s", tc, w.Body.String())
		}
	}
}
