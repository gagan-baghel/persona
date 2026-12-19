package entitylinks

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestPeerEntityResourcesAndArbitraryLinks(t *testing.T) {
	c, h := newFake(t)

	// 1. Create peer ResourceEntity nodes (PR, Doc, Issue)
	for id, body := range map[string]string{
		"pr-17648":    `{"kind":"pr","uri":"https://github.com/nwverse/persona/pull/17648","title":"Execution Pools","status":"open"}`,
		"rfc-pools":   `{"kind":"doc","uri":"https://github.com/nwverse/persona/blob/main/docs/assistant/execution-pools.md","title":"Pools Design"}`,
		"issue-17648": `{"kind":"issue","uri":"https://github.com/nwverse/persona/issues/17648","title":"Execution Pools Tracking","status":"open"}`,
	} {
		w := request(h, http.MethodPut, "/api/v1/entities/resources/"+id, body)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT resource %s: %d %s", id, w.Code, w.Body.String())
		}
	}

	// 2. Link arbitrary peers:
	//   - Session -> Session (parent across machines!)
	//   - Session -> Resource (produced PR)
	//   - Resource -> Resource (PR fixes Issue, PR references RFC Doc)
	//   - Extension node -> Session (relates)
	for id, body := range map[string]string{
		"lnk-sess-parent": `{"from":"session:devbox/s1","to":"session:mac/s2","relation":"parent"}`,
		"lnk-sess-pr":     `{"from":"session:devbox/s1","to":"resource:pr-17648","relation":"produced"}`,
		"lnk-pr-issue":    `{"from":"resource:pr-17648","to":"resource:issue-17648","relation":"fixes"}`,
		"lnk-pr-rfc":      `{"from":"resource:pr-17648","to":"resource:rfc-pools","relation":"references"}`,
		"lnk-ext-sess":    `{"from":"ext:workboard/card-1","to":"session:devbox/s1","relation":"relates"}`,
	} {
		w := request(h, http.MethodPut, "/api/v1/entities/links/"+id, body)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT link %s: %d %s", id, w.Code, w.Body.String())
		}
	}

	// 3. Cycle prevention on parent relation: mac/s2 -> devbox/s1 must return 409 Conflict
	w := request(h, http.MethodPut, "/api/v1/entities/links/lnk-cycle", `{"from":"session:mac/s2","to":"session:devbox/s1","relation":"parent"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 on parent cycle, got %d %s", w.Code, w.Body.String())
	}

	// 4. Query 1-hop links by node=resource:pr-17648 returns all 3 connected edges + inline resources
	w = request(h, http.MethodGet, "/api/v1/entities/links?node=resource:pr-17648", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET links: %d %s", w.Code, w.Body.String())
	}
	var view proto.EntityLinksView
	if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Links) != 3 {
		t.Fatalf("expected 3 links touching pr-17648, got %d: %+v", len(view.Links), view.Links)
	}
	if len(view.Resources) != 3 {
		t.Fatalf("expected 3 inline referenced resources, got %d: %+v", len(view.Resources), view.Resources)
	}

	// 5. AttachStartLinks attaches initial links when starting a session (both directions)
	created, err := c.AttachStartLinks(t.Context(), proto.SessionEntityRef("mac", "s3"), []proto.EntityLinkInput{
		{Peer: proto.SessionEntityRef("devbox", "s1"), Direction: "from", Relation: proto.EntityLinkParent},
		{Peer: proto.ResourceEntityRef("rfc-pools"), Direction: "to", Relation: proto.EntityLinkReferences},
	})
	if err != nil {
		t.Fatalf("AttachStartLinks: %v", err)
	}
	if len(created) != 2 {
		t.Fatalf("expected 2 created links, got %d", len(created))
	}
	if created[0].From != "session:devbox/s1" || created[0].To != "session:mac/s3" || created[0].Relation != proto.EntityLinkParent {
		t.Fatalf("unexpected parent link: %+v", created[0])
	}
	if created[1].From != "session:mac/s3" || created[1].To != "resource:rfc-pools" {
		t.Fatalf("unexpected ref link: %+v", created[1])
	}

	// 6. Deleting a resource cleans up its dangling links while preserving unrelated links
	w = request(h, http.MethodDelete, "/api/v1/entities/resources/pr-17648", "")
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE resource: %d %s", w.Code, w.Body.String())
	}
	w = request(h, http.MethodGet, "/api/v1/entities/links?node=resource:pr-17648", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"links":[]`) {
		t.Fatalf("expected dangling links cleaned up, got %d %s", w.Code, w.Body.String())
	}
}

func TestAttachSessionStartLinksAutoIDsDoNotCollide(t *testing.T) {
	c, _ := newFake(t)
	parent := proto.SessionEntityRef("devbox", "root")
	const n = 40
	seen := make(map[proto.EntityLinkID]bool, n)
	for i := range n {
		child := proto.SessionEntityRef("mac", "s-"+string(rune('a'+i/26))+string(rune('a'+i%26)))
		created, err := c.AttachStartLinks(t.Context(), child, []proto.EntityLinkInput{
			{Peer: parent, Direction: "from", Relation: proto.EntityLinkParent},
		})
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if len(created) != 1 {
			t.Fatalf("call %d: expected 1 link, got %d", i, len(created))
		}
		if seen[created[0].ID] {
			t.Fatalf("call %d: duplicate auto-generated link ID %q", i, created[0].ID)
		}
		seen[created[0].ID] = true
	}
	view, err := c.listEntityLinks(t.Context(), string(parent), "", "", string(proto.EntityLinkParent))
	if err != nil {
		t.Fatalf("listEntityLinks: %v", err)
	}
	if len(view.Links) != n {
		t.Fatalf("expected %d persisted parent links without overwrites, got %d", n, len(view.Links))
	}
}

// The links a start asks for are kept together or not at all, and each is new: a start never replaces a link.
func TestAttachSessionStartLinksAreAllOrNothing(t *testing.T) {
	c, _ := newFake(t)
	if _, _, err := c.upsertEntityResource(t.Context(), proto.ResourceEntity{ID: "rfc-pools", Title: "Pools design"}); err != nil {
		t.Fatal(err)
	}
	root, child := proto.SessionEntityRef("devbox", "root"), proto.SessionEntityRef("mac", "child")
	if _, err := c.AttachStartLinks(t.Context(), child, []proto.EntityLinkInput{
		{Peer: root, Direction: "from", Relation: proto.EntityLinkParent},
	}); err != nil {
		t.Fatal(err)
	}
	before, err := c.listEntityLinks(t.Context(), "", "", "", "")
	if err != nil || len(before.Links) != 1 {
		t.Fatalf("links before = %+v err=%v", before.Links, err)
	}

	// The second link would make the child its own ancestor: the first, valid one is not kept either.
	created, err := c.AttachStartLinks(t.Context(), root, []proto.EntityLinkInput{
		{Peer: proto.ResourceEntityRef("rfc-pools"), Relation: proto.EntityLinkReferences},
		{Peer: child, Direction: "from", Relation: proto.EntityLinkParent},
	})
	if !errors.Is(err, errEntityCycle) || len(created) != 0 {
		t.Fatalf("a batch that closes a cycle = %+v err=%v, want errEntityCycle and nothing kept", created, err)
	}
	after, err := c.listEntityLinks(t.Context(), "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision || len(after.Links) != 1 || after.Links[0] != before.Links[0] {
		t.Fatalf("a refused batch changed the graph: revision %d -> %d, links %+v", before.Revision, after.Revision, after.Links)
	}

	// Two links of one batch that close a cycle between them are refused as well.
	a, b := proto.SessionEntityRef("mac", "a"), proto.SessionEntityRef("mac", "b")
	if _, err := c.AttachStartLinks(t.Context(), a, []proto.EntityLinkInput{
		{Peer: b, Direction: "from", Relation: proto.EntityLinkParent},
		{Peer: b, Direction: "to", Relation: proto.EntityLinkParent},
	}); !errors.Is(err, errEntityCycle) {
		t.Fatalf("a batch that is a cycle in itself: err=%v, want errEntityCycle", err)
	}
	if again, err := c.listEntityLinks(t.Context(), "", "", "", ""); err != nil || len(again.Links) != 1 {
		t.Fatalf("links = %+v err=%v, want the one kept before", again.Links, err)
	}
}

// A resource's status is one of a closed set: another value is refused, and nothing is written.
func TestEntityResourceStatusIsAClosedSet(t *testing.T) {
	_, h := newFake(t)
	for body, want := range map[string]int{
		`{"kind":"pr","title":"A PR","status":"merged"}`:  http.StatusOK,
		`{"kind":"pr","title":"A PR","status":" open "}`:  http.StatusOK,
		`{"kind":"doc","title":"A doc"}`:                  http.StatusOK,
		`{"kind":"pr","title":"A PR","status":"shipped"}`: http.StatusBadRequest,
	} {
		if w := request(h, http.MethodPut, "/api/v1/entities/resources/res-1", body); w.Code != want {
			t.Errorf("PUT %s = %d %s, want %d", body, w.Code, w.Body.String(), want)
		}
	}
	w := request(h, http.MethodGet, "/api/v1/entities/resources", "")
	if strings.Contains(w.Body.String(), "shipped") {
		t.Fatalf("a refused status was kept: %s", w.Body.String())
	}
}

func TestAttachSessionStartLinksDirection(t *testing.T) {
	c, _ := newFake(t)
	const sess = "session:box/work"
	links, err := c.AttachStartLinks(t.Context(), sess, []proto.EntityLinkInput{
		{Peer: "ext:test/one"}, {Peer: "ext:test/two", Direction: " To "}, {Peer: "ext:test/three", Direction: " FROM "},
	})
	if err != nil || len(links) != 3 || links[0].From != sess || links[1].From != sess || links[2].To != sess {
		t.Fatalf("normalized directions: %+v, %v", links, err)
	}
	_, err = c.AttachStartLinks(t.Context(), sess, []proto.EntityLinkInput{
		{Peer: "ext:test/four"}, {Peer: "ext:test/five", Direction: "both"},
	})
	view, readErr := c.listEntityLinks(t.Context(), "", "", "", "")
	if err == nil || readErr != nil || view.Revision != 1 || len(view.Links) != 3 {
		t.Fatalf("invalid direction: err=%v, revision=%d, links=%d, read=%v", err, view.Revision, len(view.Links), readErr)
	}
}
