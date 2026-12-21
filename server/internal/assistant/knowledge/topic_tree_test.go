package knowledge

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// The topic tree's user path over HTTP, with the plain list unchanged and groups only when asked for, and the
// extension path that must not reach it: an extension's kb.update that carries a topic parent on its own (no
// expected_fingerprint) is refused before anything is written. Besides the user's PUT, only a checked organizing call
// writes one (kb_topic_organize_test.go).
func TestKBTopicParentHTTPAndExtension(t *testing.T) {
	s := newKBService(t, newFakeHub())
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		serveHTTP(s, w, r)
		return w
	}
	for _, name := range []string{"Garden", "Beds", "Compost"} {
		if w := do("PUT", "/api/v1/kb/topics/"+strings.ToLower(name), `{"name":"`+name+`","create":true}`); w.Code/100 != 2 {
			t.Fatalf("create %s: %d %s", name, w.Code, w.Body.String())
		}
	}
	// Beds holds a point (written as curation writes it); Garden has none of its own, only Beds under it.
	st := kbEng(t, s).Store
	if err := os.WriteFile(st.Path("topics", "beds", "points.json"), []byte(`{"next":2,"points":[{"id":"p1","kind":"fact","text":"Raised beds drain well","path":["Soil","Drainage","Clay"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	meta, err := os.ReadFile(st.Path("topics", "beds", "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.Path("topics", "beds", "meta.json"), []byte(strings.Replace(string(meta), `"points": 0`, `"points": 1`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if w := do("PUT", "/api/v1/kb/topics/beds", `{"parent":"garden"}`); w.Code/100 != 2 {
		t.Fatalf("parent: %d %s", w.Code, w.Body.String())
	}
	listed := func(path string) map[string]string {
		t.Helper()
		var list struct {
			Items []struct {
				ID     string `json:"id"`
				Parent string `json:"parent"`
			} `json:"items"`
		}
		body := do("GET", path, "").Body.Bytes()
		if err := json.Unmarshal(body, &list); err != nil {
			t.Fatalf("%s: %v %s", path, err, body)
		}
		out := map[string]string{}
		for _, it := range list.Items {
			out[it.ID] = it.Parent
		}
		return out
	}
	// The plain list is what it was: only topics that hold points, so a client that does not draw the tree (an older
	// app, the web with the switch off) sees no group rows.
	if got := listed("/api/v1/kb/topics"); len(got) != 1 || got["beds"] != "garden" {
		t.Fatalf("plain list: %v", got)
	}
	// Asked for groups (the web with the switch on): the group above a listed topic too, never an empty topic with
	// nothing under it.
	if got := listed("/api/v1/kb/topics?groups=1"); len(got) != 2 || got["beds"] != "garden" || got["garden"] != "" {
		t.Fatalf("list with groups: %v", got)
	}
	w := do("PUT", "/api/v1/kb/topics/garden", `{"parent":"beds"}`)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "parent_cycle") {
		t.Fatalf("cycle: %d %s", w.Code, w.Body.String())
	}

	// An extension cannot set it with a plain kb.update: the call is refused before anything is written.
	out, ok, err := s.Request(context.Background(), assistantwire.MethodKBExtensionUpdate,
		json.RawMessage(`{"extension":"curator","params":{"kind":"topics","id":"compost","parent":"garden"}}`))
	if !ok || err == nil {
		t.Fatalf("an extension's parent write was accepted: %v %v %v", out, ok, err)
	}
	if e := kbEng(t, s); e != nil {
		if tp, ok := e.Store.Topic("compost"); !ok || tp.Parent != "" {
			t.Fatalf("compost's parent after the refused write: %q %v", tp.Parent, ok)
		}
	}
}

// kb_update sets a topic's parent at the user's word, as the app does: it decodes into kb.UserUpdate and calls ApplyUser
// (the root's tools_apps.go, as TestKBProjectTreeHTTPAndTools mirrors it); written, locked, a cycle refused.
func TestKBTopicParentThroughKBUpdate(t *testing.T) {
	s := newKBService(t, newFakeHub())
	e := kbEng(t, s)
	update := func(raw string) error {
		t.Helper()
		var a struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
			kb.UserUpdate
		}
		if err := DecodeParams("kb_update", json.RawMessage(raw), &a); err != nil {
			t.Fatalf("kb_update %s: %v", raw, err)
		}
		if ignored := kb.UserUnsupported(a.Kind, a.UserUpdate); len(ignored) > 0 {
			t.Fatalf("kb_update %s would say Not saved: %+v", raw, ignored)
		}
		_, err := e.ApplyUser(a.Kind, a.ID, a.UserUpdate)
		return err
	}
	for _, name := range []string{"Garden", "Beds"} {
		if err := update(`{"kind":"topics","id":"` + strings.ToLower(name) + `","name":"` + name + `","create":true}`); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}
	if err := update(`{"kind":"topics","id":"beds","parent":"Garden"}`); err != nil {
		t.Fatal(err)
	}
	if tp, ok := e.Store.Topic("beds"); !ok || tp.Parent != "garden" || !slices.Contains(tp.LockedFields, "parent") {
		t.Fatalf("beds after kb_update: %+v", tp)
	}
	if err := update(`{"kind":"topics","id":"garden","parent":"beds"}`); err == nil || !strings.Contains(err.Error(), "parent_cycle") {
		t.Fatalf("a cycle was not refused: %v", err)
	}
}
