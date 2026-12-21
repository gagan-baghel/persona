package entitylinks

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/entitylinks/entitylinkstest"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// readerKey marks the context the fake's ExtensionReader hands back, so a test sees which context HidesSession got.
type readerKey struct{}

// fakeHost is the component's Host in its tests: the platform's fake (the store, the sessions each computer lists and
// the routes the component serves), the sessions the reading extension is not shown, and whether a request may write.
type fakeHost struct {
	*platformtest.FakeBase
	hidden   map[string]bool // session ids HidesSession hides
	readOnly bool            // TodoWriter refuses every request
	asked    []string        // the session ids HidesSession was asked about, "!" before one asked outside the reader's context
}

func (h *fakeHost) ExtensionReader(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), readerKey{}, true))
}

func (h *fakeHost) HidesSession(ctx context.Context, c proto.Session) bool {
	id := c.SessionID
	if ctx.Value(readerKey{}) == nil {
		id = "!" + id
	}
	h.asked = append(h.asked, id)
	return h.hidden[c.SessionID]
}

func (h *fakeHost) TodoWriter(*http.Request) bool { return !h.readOnly }

// newFake is the component on a fake Host, with its routes served there.
func newFake(t *testing.T) (*Component, *fakeHost) {
	t.Helper()
	h := &fakeHost{FakeBase: platformtest.NewBase(t), hidden: map[string]bool{}}
	c := New(h)
	c.Routes()
	return c, h
}

func (h *fakeHost) routes() http.Handler {
	mux := http.NewServeMux()
	for _, p := range h.Patterns() {
		mux.HandleFunc(p, h.Route(p))
	}
	return mux
}

func (h *fakeHost) serve(r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.routes().ServeHTTP(w, r)
	return w
}

// request is a request with no role header, a test's own: a full device's.
func request(h *fakeHost, method, path, body string) *httptest.ResponseRecorder {
	return h.serve(httptest.NewRequest(method, path, strings.NewReader(body)))
}

// requestAs is a request with role in its role header.
func requestAs(h *fakeHost, role, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(assistantwire.RoleHeader, role)
	return h.serve(r)
}

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package"). It serves the
// graph's six routes.
func TestNewTakesNoService(t *testing.T) {
	c, h := newFake(t)
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
	want := []string{
		"GET /api/v1/entities/resources", "PUT /api/v1/entities/resources/{id}", "DELETE /api/v1/entities/resources/{id}",
		"GET /api/v1/entities/links", "PUT /api/v1/entities/links/{id}", "DELETE /api/v1/entities/links/{id}",
	}
	if got := h.Patterns(); !slices.Equal(got, want) {
		t.Fatalf("routes = %q, want %q", got, want)
	}
}

// A request TodoWriter refuses changes nothing: each of the four writes answers 403, and the graph keeps its revision.
func TestEntityWritesNeedAWriter(t *testing.T) {
	c, h := newFake(t)
	if w := request(h, http.MethodPut, "/api/v1/entities/resources/rfc", `{"kind":"doc","title":"RFC"}`); w.Code != http.StatusOK {
		t.Fatalf("PUT resource: %d %s", w.Code, w.Body.String())
	}
	if w := request(h, http.MethodPut, "/api/v1/entities/links/l-1", `{"from":"session:box/s1","to":"resource:rfc"}`); w.Code != http.StatusOK {
		t.Fatalf("PUT link: %d %s", w.Code, w.Body.String())
	}
	h.readOnly = true
	for _, call := range []struct{ method, path, body string }{
		{http.MethodPut, "/api/v1/entities/resources/other", `{"kind":"doc","title":"Other"}`},
		{http.MethodDelete, "/api/v1/entities/resources/rfc", ""},
		{http.MethodPut, "/api/v1/entities/links/l-2", `{"from":"session:box/s2","to":"resource:rfc"}`},
		{http.MethodDelete, "/api/v1/entities/links/l-1", ""},
	} {
		if w := request(h, call.method, call.path, call.body); w.Code != http.StatusForbidden {
			t.Errorf("%s %s by a request that may not write = %d %s, want 403", call.method, call.path, w.Code, w.Body.String())
		}
	}
	v, err := c.listEntityLinks(t.Context(), "", "", "", "")
	if err != nil || v.Revision != 2 || len(v.Links) != 1 || len(v.Resources) != 1 {
		t.Fatalf("refused writes changed the graph: %+v, %v", v, err)
	}
}

// A token that is not a full device's is shown no link with an end in a session the Host hides from the reader, nor one
// its computer does not list, nor a resource only such links name; the Host is asked under the reader's context. A
// full device reads all of it and asks nothing.
func TestEntityReadsLeaveOutTheSessionsTheHostHides(t *testing.T) {
	_, h := newFake(t)
	h.SetSessions("server", proto.Session{SessionID: "main-0000-0000"}, proto.Session{SessionID: "fin-00-0000"}, proto.Session{SessionID: "plain-00-0000"})
	h.hidden["fin-00-0000"] = true
	entitylinkstest.CheckVisibility(t, h.routes())
	if !slices.Contains(h.asked, "main-0000-0000") || !slices.Contains(h.asked, "fin-00-0000") || slices.ContainsFunc(h.asked, func(id string) bool {
		return strings.HasPrefix(id, "!")
	}) {
		t.Fatalf("HidesSession was asked about %q, want main and finance under the reader's context", h.asked)
	}
	h.asked = nil
	for _, path := range []string{"links", "resources"} {
		if w := request(h, http.MethodGet, "/api/v1/entities/"+path, ""); w.Code != http.StatusOK || len(h.asked) != 0 {
			t.Fatalf("full device GET %s: status %d, asked about %q", path, w.Code, h.asked)
		}
	}
}
