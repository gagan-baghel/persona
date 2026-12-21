package knowledge

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// New groups over RPC and the app's routes (kb_topic_organize.go): an extension makes a group with kb.update, alone or
// in a pending batch ahead of the parents that name it; the user confirms through the group's own slug; the groups a
// client draws and the list of batches show it. The examples are made up.

// extGroup sends an extension's kb.update on topic id and answers it.
func extGroup(t *testing.T, s *Component, id, params string) (assistantwire.KBUpdateResult, error) {
	t.Helper()
	return organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"`+id+`",`+params+`}}`)
}

func httpDo(s *Component, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	serveHTTP(s, w, r)
	return w
}

// A group is made without a fingerprint (one given is answered as ignored), dry-run first; it is a topic after, held
// by the extension that made it, and a project call or a call with the topic's own fields cannot carry one.
func TestKBTopicNewGroupExtensionRPC(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "beds", "Beds", 2)

	dry, err := extGroup(t, s, "workshop", `"new_group":{"name":"Workshop","note":"Tools and the shed"},"dry_run":true,"expected_fingerprint":"not needed"`)
	if err != nil {
		t.Fatal(err)
	}
	if o := dry.Organize; o == nil || !o.DryRun || len(o.Ops) != 1 || o.Ops[0].Op != kbwire.TopicOpNewGroup || o.Ops[0].Outcome != kbwire.TopicOpApplied || o.Batch != "" {
		t.Fatalf("dry run: %+v", dry.Organize)
	}
	if len(dry.Ignored) != 1 || dry.Ignored[0].Field != "expected_fingerprint" {
		t.Errorf("a fingerprint on a new group is answered as ignored: %+v", dry.Ignored)
	}
	if _, ok := kbEng(t, s).Store.Topic("workshop"); ok {
		t.Fatal("a dry run made the group")
	}

	made, err := extGroup(t, s, "workshop", `"new_group":{"name":"Workshop","note":"Tools and the shed"},"why":"a place for the tools"`)
	if err != nil {
		t.Fatal(err)
	}
	if o := made.Organize; o == nil || o.Batch == "" || o.Ops[0].Outcome != kbwire.TopicOpApplied || o.Fingerprint == "" || len(made.Ignored) != 0 {
		t.Fatalf("made: %+v ignored %+v", made.Organize, made.Ignored)
	}
	g, ok := kbEng(t, s).Store.Topic("workshop")
	if !ok || g.Name != "Workshop" || g.Note != "Tools and the shed" || g.Points != 0 {
		t.Fatalf("the group: %+v %v", g, ok)
	}
	if got := fingerprint(t, s, "workshop"); got != made.Organize.Fingerprint {
		t.Errorf("the fingerprint the call answered with is %q, kb.get's %q", made.Organize.Fingerprint, got)
	}
	// The detail a pass reads shows the hold (locked_fields and provenance in meta).
	out, _, err := s.Request(t.Context(), assistantwire.MethodKBGet, json.RawMessage(`{"kind":"topics","id":"workshop"}`))
	if err != nil {
		t.Fatal(err)
	}
	var meta struct {
		LockedFields []string `json:"locked_fields"`
		Provenance   map[string]struct {
			By string `json:"by"`
		} `json:"provenance"`
	}
	if err := json.Unmarshal(out.(assistantwire.KBGetResult).Detail.Meta, &meta); err != nil ||
		strings.Join(meta.LockedFields, ",") != "group" || meta.Provenance["group"].By != "ext:curator" {
		t.Errorf("meta does not show who holds the group: %v %+v", err, meta)
	}

	// A slug that is taken is a dropped edit, not an error.
	again, err := extGroup(t, s, "workshop", `"new_group":{"name":"Another"}`)
	if err != nil || again.Organize.Ops[0].Outcome != kbwire.TopicOpDropped || again.Organize.Ops[0].Reason != kbwire.TopicOpSlugTaken {
		t.Fatalf("the same slug again: %+v %v", again.Organize, err)
	}

	// Refused whole: points to arrange, the topic's own fields, another kind, a name that is not there, an unknown key.
	for name, params := range map[string]string{
		"points to arrange": `"new_group":{"name":"Cellar"},"move_points":[{"ids":["p1"],"to":["x"]}]`,
		"the topic's name":  `"new_group":{"name":"Cellar"},"name":"Cellar"`,
		"a name missing":    `"new_group":{"note":"no name"}`,
		"an unknown key":    `"new_group":{"name":"Cellar","slug":"cellar"}`,
		"confirm with it":   `"new_group":{"name":"Cellar"},"confirm_batch":"` + string(made.Organize.Batch) + `"`,
		"a merge with it":   `"new_group":{"name":"Cellar"},"merge_into":"beds"`,
	} {
		if res, err := extGroup(t, s, "cellar", params); err == nil && (name != "a name missing" || res.Organize.Ops[0].Outcome != kbwire.TopicOpDropped) {
			t.Errorf("%s: taken: %+v", name, res.Organize)
		}
	}
	if _, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"projects","id":"example","new_group":{"name":"Cellar"}}}`); err == nil {
		t.Error("a project call carried a new group")
	}
	if _, ok := kbEng(t, s).Store.Topic("cellar"); ok {
		t.Error("a refused call made the group")
	}
	// The user does not make groups by this: the user's kb.update with no extension takes batch answers only.
	if _, err := organizeRPC(t, s, assistantwire.MethodKBUpdate, `{"kind":"topics","id":"cellar","new_group":{"name":"Cellar"}}`); err == nil {
		t.Error("the user's kb.update made a group through the organizing fields")
	}
}

// The first grouping: a pending batch makes a group and puts topics under it, nothing written; the user confirms
// through the group's own slug, by kb.update and by the route; then the groups a client draws and the list of batches
// show it; the user's undo takes it away again.
func TestKBTopicNewGroupPendingBatchConfirmedByTheUser(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "beds", "Beds", 2)
	organizeTopic(t, s, "tools", "Tools", 1)
	organizeTopic(t, s, "compost", "Compost", 0)

	first, err := extGroup(t, s, "workshop", `"new_group":{"name":"Workshop","note":"Tools and the shed"},"pending":true,"why":"the first grouping"`)
	if err != nil {
		t.Fatal(err)
	}
	batch := string(first.Organize.Batch)
	if batch == "" || first.Organize.Ops[0].Outcome != kbwire.TopicOpPending {
		t.Fatalf("pending: %+v", first.Organize)
	}
	// A call that names the group before it exists: dry-run, then kept, in the batch.
	attach := func(slug, extra string) assistantwire.KBUpdateResult {
		t.Helper()
		res, err := extGroup(t, s, slug, `"expected_fingerprint":"`+fingerprint(t, s, slug)+`","parent":"workshop","pending":true,"batch":"`+batch+`"`+extra)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := attach("tools", `,"dry_run":true`); res.Organize.Ops[0].Outcome != kbwire.TopicOpPending || res.Organize.Ops[0].Reason != "" {
		t.Fatalf("a dry run naming the group of the batch: %+v", res.Organize)
	}
	attach("tools", "")
	attach("beds", "")
	if _, ok := kbEng(t, s).Store.Topic("workshop"); ok {
		t.Fatal("a pending group was made")
	}
	// kb.get on a topic of the batch shows the group in it.
	out, _, err := s.Request(t.Context(), assistantwire.MethodKBGet, json.RawMessage(`{"kind":"topics","id":"tools"}`))
	if err != nil {
		t.Fatal(err)
	}
	if org := out.(assistantwire.KBGetResult).Detail.Organizing; len(org) != 1 || org[0].Edits[0].NewGroup == nil || org[0].Edits[0].NewGroup.Name != "Workshop" || org[0].Edits[0].TreeFingerprint != "" {
		t.Fatalf("kb.get's organizing: %+v", org)
	}

	// An extension does not confirm; the user does, through the group's own slug.
	if _, err := extGroup(t, s, "workshop", `"confirm_batch":"`+batch+`"`); err == nil {
		t.Error("an extension confirmed a batch")
	}
	done, err := organizeRPC(t, s, assistantwire.MethodKBUpdate, `{"kind":"topics","id":"workshop","confirm_batch":"`+batch+`"}`)
	if err != nil || done.Organize == nil || done.Organize.Stale {
		t.Fatalf("confirm: %+v %v", done.Organize, err)
	}
	if ops := done.Organize.Ops; len(ops) != 3 || ops[0].Op != kbwire.TopicOpNewGroup || ops[0].Topic != "workshop" {
		t.Fatalf("the confirmation's answer: %+v", ops)
	}
	st := kbEng(t, s).Store
	g, ok := st.Topic("workshop")
	if !ok || g.Name != "Workshop" || len(g.Provenance) != 0 || !strings.Contains(strings.Join(g.LockedFields, ","), "group") {
		t.Fatalf("the group after: %+v %v", g, ok)
	}
	for _, slug := range []string{"tools", "beds"} {
		if tp, _ := st.Topic(slug); tp.Parent != "workshop" {
			t.Errorf("%s sits under %q", slug, tp.Parent)
		}
	}

	// What a client draws (the web's topic tree asks for groups) and the user's list.
	w := httpDo(s, "GET", "/api/v1/kb/topics?groups=1", "")
	var list struct {
		Items []struct {
			ID     string `json:"id"`
			Parent string `json:"parent"`
			Extra  string `json:"extra"`
		} `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 {
		t.Fatalf("topics: %d %v %s", w.Code, err, w.Body.String())
	}
	var found bool
	for _, it := range list.Items {
		if it.ID == "workshop" {
			found = true
		}
	}
	if !found {
		t.Errorf("the group is not in the list a tree client reads: %s", w.Body.String())
	}
	var plain struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	w = httpDo(s, "GET", "/api/v1/kb/topics", "")
	if err := json.Unmarshal(w.Body.Bytes(), &plain); err != nil || len(plain.Items) != 2 {
		t.Fatalf("the plain list: %v %s", err, w.Body.String())
	}
	for _, it := range plain.Items {
		if it.ID == "workshop" {
			t.Errorf("a group is in the plain list: %s", w.Body.String())
		}
	}
	w = httpDo(s, "GET", "/api/v1/kb-organizing", "")
	var batches struct {
		Batches []kbwire.TopicBatch `json:"batches"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &batches); err != nil || len(batches.Batches) != 1 || batches.Batches[0].State != kbwire.TopicBatchApplied ||
		batches.Batches[0].Edits[0].NewGroup == nil {
		t.Fatalf("the user's list: %v %s", err, w.Body.String())
	}

	// The undo through the route takes the group away: the topics come out first.
	if w := httpDo(s, "PUT", "/api/v1/kb/topics/workshop/organizing", `{"action":"undo","batch":"`+batch+`"}`); w.Code/100 != 2 {
		t.Fatalf("undo: %d %s", w.Code, w.Body.String())
	}
	if _, ok := st.Topic("workshop"); ok {
		t.Error("the group is still there")
	}
	for _, slug := range []string{"tools", "beds"} {
		if tp, _ := st.Topic(slug); tp.Parent != "" {
			t.Errorf("%s after the undo: %q", slug, tp.Parent)
		}
	}
}

// A batch the user rejects leaves no group, and a pending batch whose confirmation cannot make its group (the slug was
// taken since) is stale: the route answers it, and nothing was made or moved.
func TestKBTopicNewGroupRejectedOrStale(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "tools", "Tools", 1)
	propose := func(slug string) string {
		t.Helper()
		first, err := extGroup(t, s, slug, `"new_group":{"name":"`+strings.ToUpper(slug[:1])+slug[1:]+`"},"pending":true`)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := extGroup(t, s, "tools", `"expected_fingerprint":"`+fingerprint(t, s, "tools")+`","parent":"`+slug+`","pending":true,"batch":"`+string(first.Organize.Batch)+`"`); err != nil {
			t.Fatal(err)
		}
		return string(first.Organize.Batch)
	}
	rejected := propose("workshop")
	if _, err := organizeRPC(t, s, assistantwire.MethodKBUpdate, `{"kind":"topics","id":"tools","reject_batch":"`+rejected+`"}`); err != nil {
		t.Fatal(err)
	}
	if _, ok := kbEng(t, s).Store.Topic("workshop"); ok {
		t.Error("a rejected batch made its group")
	}
	stale := propose("atelier")
	organizeTopic(t, s, "atelier", "Atelier", 0) // the slug is taken since (a topic made by hand)
	w := httpDo(s, "PUT", "/api/v1/kb/topics/atelier/organizing", `{"action":"confirm","batch":"`+stale+`"}`)
	if w.Code/100 != 2 || !strings.Contains(w.Body.String(), `"stale":true`) || !strings.Contains(w.Body.String(), `"slug_taken"`) {
		t.Fatalf("confirming a batch whose group cannot be made: %d %s", w.Code, w.Body.String())
	}
	if tp, _ := kbEng(t, s).Store.Topic("tools"); tp.Parent != "" {
		t.Errorf("tools was moved under %q", tp.Parent)
	}
	if tp, _ := kbEng(t, s).Store.Topic("atelier"); strings.Contains(strings.Join(tp.LockedFields, ","), "group") {
		t.Error("the topic that took the slug was made a group")
	}
}
