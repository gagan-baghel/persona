// Package entitylinkstest checks graph snapshots through the Assistant HTTP routes and the session-start bus.
//
//persona:layer testkit
package entitylinkstest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const root = "/api/v1/entities/"

// ExtensionRead carries the same identity for the route and the host visibility checks.
func ExtensionRead(path string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, root+path, nil)
	r.Header.Set(assistantwire.RoleHeader, "extension")
	r.Header.Set(assistantwire.ExtensionHeader, "third-party")
	return r
}

func put(t *testing.T, routes http.Handler, path, body string, want int) {
	t.Helper()
	w := httptest.NewRecorder()
	routes.ServeHTTP(w, httptest.NewRequest(http.MethodPut, root+path, strings.NewReader(body)))
	if w.Code != want {
		t.Fatalf("PUT %s: %d %s, want %d", path, w.Code, w.Body, want)
	}
}

// CheckVisibility exercises the same graph through the component and the whole Service.
// The server machine lists main and plain, hides finance and omits the gone session.
func CheckVisibility(t *testing.T, routes http.Handler) {
	t.Helper()
	for path, body := range map[string]string{
		"resources/budget": `{"kind":"doc","title":"Budget sheet"}`,
		"resources/rfc":    `{"kind":"doc","title":"RFC"}`,
		"resources/loose":  `{"kind":"note","title":"Loose note"}`,
	} {
		put(t, routes, path, body, http.StatusOK)
	}
	for path, body := range map[string]string{
		"links/l-open":    `{"from":"session:server/main-0000-0000","to":"resource:rfc","relation":"references"}`,
		"links/l-finance": `{"from":"session:server/fin-00-0000","to":"resource:budget","relation":"produced","note":"March bills"}`,
		"links/l-gone":    `{"from":"session:server/main-0000-0000","to":"session:server/not-listed-0000","relation":"parent"}`,
		"links/l-ext":     `{"from":"ext:board/card","to":"resource:rfc","relation":"relates"}`,
	} {
		put(t, routes, path, body, http.StatusOK)
	}
	check := func(role, path string, rev int64, links, resources string) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, root+path, nil)
		if role == "extension" {
			r = ExtensionRead(path)
		} else if role != "" {
			r.Header.Set(assistantwire.RoleHeader, role)
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, r)
		var v proto.EntityLinksView
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
			t.Fatalf("GET %s as %q: %d %s, %v", path, role, w.Code, w.Body, err)
		}
		var ls, rs []string
		for _, l := range v.Links {
			ls = append(ls, string(l.ID))
		}
		for _, res := range v.Resources {
			rs = append(rs, string(res.ID))
		}
		if v.Revision != rev || strings.Join(ls, ",") != links || strings.Join(rs, ",") != resources {
			t.Fatalf("GET %s as %q: %s, want revision %d, links %q, resources %q", path, role, w.Body, rev, links, resources)
		}
		if role != "" && strings.Contains(w.Body.String(), "March bills") {
			t.Fatalf("GET %s as %q disclosed a hidden note", path, role)
		}
	}
	check("", "links", 7, "l-ext,l-finance,l-gone,l-open", "budget,rfc")
	check("", "resources", 7, "", "budget,loose,rfc")
	check("extension", "links", 7, "l-ext,l-open", "rfc")
	check("extension", "links?node=session:server/fin-00-0000", 7, "", "")
	check("extension", "resources", 7, "", "loose,rfc")
	check("extension", "resources?q=budget", 7, "", "")
	check("scoped", "resources", 7, "", "loose,rfc")
	put(t, routes, "links/l-plain", `{"from":"session:server/plain-00-0000","to":"resource:rfc","relation":"references"}`, http.StatusOK)
	check("scoped", "links", 8, "l-ext,l-open,l-plain", "rfc")
}

// CheckSessionLinks verifies that HTTP and session starts share a revision, including
// when a missing resource refuses an entire batch before a later successful start.
func CheckSessionLinks(t *testing.T, routes http.Handler, request rpc.Handler,
	attach func(context.Context, proto.EntityRef, []proto.EntityLinkInput) ([]proto.EntityLink, error), missing error) {
	t.Helper()
	for _, body := range []string{
		`{"from":"resource:missing","to":"session:box/work"}`,
		`{"from":"ext:board/card","to":"resource:missing"}`,
	} {
		put(t, routes, "links/example", body, http.StatusNotFound)
	}
	created, err := attach(t.Context(), "session:box/work", []proto.EntityLinkInput{
		{Peer: "ext:board/card", Relation: proto.EntityLinkRelates}, {Peer: "resource:missing", Direction: "from"},
	})
	if !errors.Is(err, missing) || len(created) != 0 {
		t.Errorf("missing resource in batch: links=%v, err=%v", created, err)
	}
	start := func() error {
		_, err := request(t.Context(), assistantwire.MethodEntitySessionLinks,
			json.RawMessage(`{"session":"session:box/work","links":[{"peer":"ext:board/card"},{"peer":"resource:missing"}]}`))
		return err
	}
	check := func(rev int64, links, resources int) {
		t.Helper()
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, httptest.NewRequest(http.MethodGet, root+"links", nil))
		var v proto.EntityLinksView
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK ||
			v.Revision != rev || len(v.Links) != links || len(v.Resources) != resources {
			t.Fatalf("GET links: %d %s (%v), want revision %d, %d links, %d resources", w.Code, w.Body, err, rev, links, resources)
		}
	}
	var refusal *rpc.Error
	if err := start(); !errors.As(err, &refusal) || refusal.Code != proto.CodeNotFound {
		t.Errorf("missing resource over the bus: %v", err)
	}
	check(0, 0, 0)
	put(t, routes, "resources/missing", `{"title":"Now available"}`, http.StatusOK)
	if err := start(); err != nil {
		t.Fatal(err)
	}
	check(2, 2, 1)
}
