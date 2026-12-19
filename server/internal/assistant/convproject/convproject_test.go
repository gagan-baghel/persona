package convproject

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

type memStore struct {
	raw  []byte
	fail error
	puts int
}

func (m *memStore) Setting(_ context.Context, _ string, out any) (bool, error) {
	if m.raw == nil {
		return false, nil
	}
	return true, json.Unmarshal(m.raw, out)
}

func (m *memStore) PutSetting(_ context.Context, _ string, v any) error {
	if m.fail != nil {
		return m.fail
	}
	m.puts++
	var err error
	m.raw, err = json.Marshal(v)
	return err
}

// The book binds many conversations to one project, keeps a binding across a fresh read, unbinds with "", writes
// nothing when nothing changes, and reads the store again after a failed write (#31854).
func TestBook(t *testing.T) {
	ctx, st, now := context.Background(), &memStore{}, time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	var b Book
	for _, id := range []string{"a", "b"} {
		if changed, err := b.Set(ctx, st, "box", id, "release", "user", now); err != nil || !changed {
			t.Fatalf("bind %s: %v %v", id, changed, err)
		}
	}
	if changed, _ := b.Set(ctx, st, "box", "a", "release", "user", now); changed || st.puts != 2 {
		t.Fatalf("a repeat wrote: %v, %d puts", changed, st.puts)
	}
	var fresh Book
	var got []string
	if err := fresh.Each(ctx, st, func(id, machine, project string) { got = append(got, id+"@"+machine+"="+project) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "a@box=release" || got[1] != "b@box=release" {
		t.Fatalf("stored = %v", got)
	}
	if changed, err := fresh.Set(ctx, st, "box", "a", "", "assistant", now); err != nil || !changed || fresh.Project(ctx, st, "a") != "" {
		t.Fatalf("unbind: %v %v", changed, err)
	}
	st.fail = errors.New("down")
	if _, err := fresh.Set(ctx, st, "box", "b", "", "user", now); err == nil {
		t.Fatal("a failed write reported success")
	}
	st.fail = nil
	if p := fresh.Project(ctx, st, "b"); p != "release" {
		t.Fatalf("after a failed write the stored binding is %q", p)
	}
	if _, err := fresh.Set(ctx, nil, "box", "b", "", "user", now); !errors.Is(err, ErrNoStore) {
		t.Fatalf("no store: %v", err)
	}
}

type fakeHost struct {
	st      *memStore
	e       *kb.Engine
	words   map[string][]string
	machine map[string]string
}

func (h fakeHost) Store() Store                               { return h.st }
func (h fakeHost) Engine(context.Context) (*kb.Engine, error) { return h.e, nil }
func (h fakeHost) Conversation(_ context.Context, id string) (string, []string, error) {
	return h.machine[id], h.words[id], nil
}

func newFakeHost(t *testing.T) fakeHost {
	t.Helper()
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*kb.Project{
		{Slug: "release-train", Name: "Release Train", Status: "active"},
		{Slug: "garden", Name: "Garden", Status: "active"},
	} {
		if err := st.PutProject(p); err != nil {
			t.Fatal(err)
		}
	}
	return fakeHost{st: &memStore{}, e: &kb.Engine{Store: st, Logf: func(string, ...any) {}},
		words: map[string][]string{"conv1": {"1214 | fix | release train checklist"}}, machine: map[string]string{"conv1": "box"}}
}

// A task inherits the conversation's project only while it names none and the project is live (#31854).
func TestInherited(t *testing.T) {
	ctx, h := context.Background(), newFakeHost(t)
	var b Book
	b.Install(map[string]string{"conv1": "garden", "conv2": "removed-area"})
	for _, c := range []struct{ self, given, want string }{
		{"conv1", "", "garden"}, {"conv1", "release-train", "release-train"}, {"conv2", "", ""}, {"conv3", " ", ""},
	} {
		if got := b.Inherited(ctx, h, c.self, c.given); got != c.want {
			t.Errorf("Inherited(%s, %q) = %q, want %q", c.self, c.given, got, c.want)
		}
	}
}

// The routes: an unbound conversation is offered what its title names, PUT binds it and answers the name, the list
// carries it, an unknown project is refused, an unknown conversation is not found, and "" unbinds.
func TestRoutes(t *testing.T) {
	h := newFakeHost(t)
	var b Book
	mux := http.NewServeMux()
	Routes(func(p string, f http.HandlerFunc) { mux.HandleFunc(p, f) }, &b, h)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	var view assistantwire.ConversationProjectView
	_ = json.Unmarshal(do(http.MethodGet, "/api/v1/assistant/conversations/conv1/project", "").Body.Bytes(), &view)
	if view.Project != "" || len(view.Suggestions) != 1 || view.Suggestions[0].Project != "release-train" {
		t.Fatalf("suggestions: %+v", view)
	}
	view = assistantwire.ConversationProjectView{}
	w := do(http.MethodPut, "/api/v1/assistant/conversations/conv1/project", `{"project":"Release Train"}`)
	_ = json.Unmarshal(w.Body.Bytes(), &view)
	if w.Code != http.StatusOK || view.Project != "release-train" || view.Name != "Release Train" || view.MachineID != "box" || len(view.Suggestions) != 0 {
		t.Fatalf("bound: %d %+v", w.Code, view)
	}
	var list assistantwire.ConversationProjectsList
	_ = json.Unmarshal(do(http.MethodGet, "/api/v1/assistant/conversation-projects", "").Body.Bytes(), &list)
	if len(list.Conversations) != 1 || list.Conversations[0].ConversationID != "conv1" || list.Conversations[0].Name != "Release Train" {
		t.Fatalf("list: %+v", list)
	}
	if w := do(http.MethodPut, "/api/v1/assistant/conversations/conv1/project", `{"project":"no such area"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown project: %d %s", w.Code, w.Body)
	}
	if w := do(http.MethodPut, "/api/v1/assistant/conversations/ghost/project", `{"project":"garden"}`); w.Code != http.StatusNotFound {
		t.Fatalf("unknown conversation: %d %s", w.Code, w.Body)
	}
	if w := do(http.MethodGet, "/api/v1/assistant/conversations/bad%20id/project", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", w.Code)
	}
	do(http.MethodPut, "/api/v1/assistant/conversations/conv1/project", `{"project":""}`)
	if p := b.Project(context.Background(), h.st, "conv1"); p != "" {
		t.Fatalf("unbound: %q", p)
	}
}
