package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestIdleAutoRotateSettingsAPI(t *testing.T) {
	s := newBatchService(t, newBatchTestHub("en", false), &platformtest.MemStore{})
	request := func(method, body string, want int) map[string]any {
		t.Helper()
		rec := assistantHTTPRequest(t, s, method, "/api/v1/assistant", "", "", body)
		var view map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil || rec.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, body, rec.Code, rec.Body, want)
		}
		return view
	}
	check := func(view map[string]any, on bool, mins, turns, days int) {
		t.Helper()
		if view["idle_auto_rotate"] != on || view["idle_auto_rotate_minutes"] != float64(mins) ||
			view["idle_auto_rotate_turns"] != float64(turns) || view["idle_auto_rotate_days"] != float64(days) {
			t.Fatalf("rotation settings: %v %v %v %v", view["idle_auto_rotate"], view["idle_auto_rotate_minutes"], view["idle_auto_rotate_turns"], view["idle_auto_rotate_days"])
		}
	}
	check(request(http.MethodGet, "", 200), false, 240, 100, 7)
	for _, body := range []string{
		`{"idle_auto_rotate":"true"}`, `{"idle_auto_rotate":true,"idle_auto_rotate_minutes":0}`, `{"idle_auto_rotate_minutes":10081}`,
		`{"idle_auto_rotate_turns":0}`, `{"idle_auto_rotate_turns":10001}`, `{"idle_auto_rotate_turns":1.5}`,
		`{"idle_auto_rotate_days":0}`, `{"idle_auto_rotate_days":366}`,
	} {
		request(http.MethodPut, body, 400)
	}
	check(request(http.MethodGet, "", 200), false, 240, 100, 7)
	check(request(http.MethodPut, `{"idle_auto_rotate":true,"idle_auto_rotate_minutes":1,"idle_auto_rotate_turns":10000,"idle_auto_rotate_days":365}`, 200), true, 1, 10000, 365)
	check(request(http.MethodPut, `{"idle_auto_rotate":false}`, 200), false, 1, 10000, 365)
	check(request(http.MethodGet, "", 200), false, 1, 10000, 365)
}

func TestAssistantProfileETag(t *testing.T) {
	store := &platformtest.MemStore{}
	s := assistant.New(assistant.Options{
		Hub:     assistant.NewBusHub(assistant.BusOptions{}),
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
	})
	const path = "/api/v1/assistant"
	request := func(method, query, validator, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path+query, strings.NewReader(body)).WithContext(t.Context())
		if validator != "" {
			r.Header.Set("If-None-Match", validator)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	first := request(http.MethodGet, "", "", "")
	tag := first.Header().Get("ETag")
	if first.Code != http.StatusOK || !json.Valid(first.Body.Bytes()) || !strings.HasPrefix(tag, `W/"a1-`) {
		t.Fatalf("first read: status %d, ETag %q, body %s", first.Code, tag, first.Body)
	}
	for _, query := range []string{"", "?manager=assistant"} {
		repeat := request(http.MethodGet, query, tag, "")
		if repeat.Code != http.StatusNotModified || repeat.Body.Len() != 0 || repeat.Header().Get("ETag") != tag ||
			repeat.Header().Get("Content-Length") != "" {
			t.Fatalf("repeat %q: status %d, headers %v, body %q", query, repeat.Code, repeat.Header(), repeat.Body)
		}
	}
	save := request(http.MethodPut, "", tag, `{"notes":"Updated notes"}`)
	if save.Code != http.StatusOK || save.Header().Get("ETag") != "" {
		t.Fatalf("settings save: status %d, headers %v, body %s", save.Code, save.Header(), save.Body)
	}
	changed := request(http.MethodGet, "", tag, "")
	newTag := changed.Header().Get("ETag")
	var profile struct {
		Notes string `json:"notes"`
	}
	if err := json.Unmarshal(changed.Body.Bytes(), &profile); changed.Code != http.StatusOK ||
		!strings.HasPrefix(newTag, `W/"a1-`) || newTag == tag || err != nil || profile.Notes != "Updated notes" {
		t.Fatalf("after settings save: status %d, ETag %q (was %q), body %s", changed.Code, newTag, tag, changed.Body)
	}
	for _, query := range []string{"?view=main-runtime", "?archived=1", "?space=", "?space=health", "?tag=example", "?manager=assistant&archived=true"} {
		t.Run(query, func(t *testing.T) {
			w := request(http.MethodGet, query, "*", "")
			if w.Code != http.StatusOK || w.Header().Get("ETag") != "" || !json.Valid(w.Body.Bytes()) {
				t.Fatalf("view %s: status %d, headers %v, body %s", query, w.Code, w.Header(), w.Body)
			}
		})
	}
}
