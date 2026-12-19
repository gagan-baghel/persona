package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// A topic with points, made through the app's route and given points as the curation writes them.
func organizeTopic(t *testing.T, s *Component, slug, name string, points int) {
	t.Helper()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		serveHTTP(s, w, r)
		return w
	}
	if w := do("PUT", "/api/v1/kb/topics/"+slug, `{"name":"`+name+`","create":true}`); w.Code/100 != 2 {
		t.Fatalf("create %s: %d %s", slug, w.Code, w.Body.String())
	}
	if points == 0 {
		return
	}
	st := kbEng(t, s).Store
	var list []string
	for i := 1; i <= points; i++ {
		list = append(list, fmt.Sprintf(`{"id":"p%d","kind":"fact","text":"Point %d","path":["Loose"]}`, i, i))
	}
	file := fmt.Sprintf(`{"next":%d,"points":[%s]}`, points+1, strings.Join(list, ","))
	if err := os.WriteFile(filepath.Join(st.Path("topics", slug), "points.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(st.Path("topics", slug), "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	meta["points"] = points
	if out, err := json.Marshal(meta); err == nil {
		if err := os.WriteFile(filepath.Join(st.Path("topics", slug), "meta.json"), out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// fingerprint asks the service for a topic's fingerprint, as a pass reads it with kb.get.
func fingerprint(t *testing.T, s *Component, slug string) string {
	t.Helper()
	out, ok, err := s.Request(context.Background(), assistantwire.MethodKBGet,
		json.RawMessage(`{"kind":"topics","id":"`+slug+`"}`))
	if !ok || err != nil {
		t.Fatalf("kb.get %s: %v %v", slug, ok, err)
	}
	res, ok := out.(assistantwire.KBGetResult)
	if !ok || res.Detail == nil {
		t.Fatalf("kb.get %s: %T", slug, out)
	}
	if res.Detail.Fingerprint == "" {
		t.Fatalf("kb.get %s: no fingerprint", slug)
	}
	return res.Detail.Fingerprint
}

func organizeRPC(t *testing.T, s *Component, method, body string) (assistantwire.KBUpdateResult, error) {
	t.Helper()
	out, ok, err := s.Request(context.Background(), method, json.RawMessage(body))
	if !ok {
		t.Fatalf("%s is not a module method", method)
	}
	if err != nil {
		return assistantwire.KBUpdateResult{}, err
	}
	res, ok := out.(assistantwire.KBUpdateResult)
	if !ok {
		t.Fatalf("%s answered %T", method, out)
	}
	return res, nil
}

// An extension organizes a topic through kb.update: dry run, then applied; a second call against a tree that changed
// since is stale and writes nothing.
func TestKBTopicOrganizeExtensionRPC(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "garden", "Garden", 0)
	organizeTopic(t, s, "beds", "Beds", 4)
	organizeTopic(t, s, "compost", "Compost", 0)
	before := fingerprint(t, s, "beds")
	send := func(extra string) assistantwire.KBUpdateResult {
		t.Helper()
		res, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
			`{"extension":"curator","params":{"kind":"topics","id":"beds","expected_fingerprint":"`+before+`",`+extra+`}}`)
		if err != nil {
			t.Fatalf("organize: %v", err)
		}
		if res.Organize == nil {
			t.Fatal("no organize answer")
		}
		return res
	}
	dry := send(`"dry_run":true,"move_points":[{"ids":["p1","p2"],"to":["Soil","Drainage"]}]`)
	if o := dry.Organize; !o.DryRun || len(o.Ops) != 1 || o.Ops[0].Outcome != kbwire.TopicOpApplied || o.Batch != "" {
		t.Fatalf("dry run: %+v", o)
	}
	if got := kbEng(t, s).Store.TopicPoints("beds"); strings.Join(got[0].Path, "/") != "Loose" {
		t.Fatalf("a dry run moved a point: %q", got[0].Path)
	}
	applied := send(`"move_points":[{"ids":["p1","p2"],"to":["Soil","Drainage"]}],"why":"raised beds"`)
	if applied.Organize.Batch == "" {
		t.Fatal("an applied call made no batch")
	}
	if got := kbEng(t, s).Store.TopicPoints("beds"); strings.Join(got[0].Path, "/") != "Soil/Drainage" {
		t.Fatalf("after the move: %q", got[0].Path)
	}
	// The old fingerprint now names a tree that changed.
	stale := send(`"move_points":[{"ids":["p3"],"to":["Soil"]}]`)
	if !stale.Organize.Stale || len(stale.Organize.Ops) != 1 || stale.Organize.Ops[0].Reason != kbwire.TopicOpStale {
		t.Fatalf("a stale call: %+v", stale.Organize)
	}
	if got := kbEng(t, s).Store.TopicPoints("beds"); strings.Join(got[2].Path, "/") != "Loose" {
		t.Fatalf("a stale call moved a point: %q", got[2].Path)
	}
	// An extension does not confirm or reject, and the call does not mix the topic's own fields into an organizing call.
	if _, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"beds","confirm_batch":"`+string(applied.Organize.Batch)+`"}}`); err == nil {
		t.Error("an extension confirmed a batch")
	}
	if _, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"beds","expected_fingerprint":"`+before+`","name":"Other"}}`); err == nil {
		t.Error("an organizing call carried the topic's own fields")
	}
	if _, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"projects","id":"example","expected_fingerprint":"x"}}`); err == nil {
		t.Error("a project call carried organizing fields")
	}
}

// The user confirms a pending batch through kb.update (the hub and the app) with the batch's topic as the id: the
// parents it sets are the user's, locked, without provenance.
func TestKBTopicOrganizeUserConfirm(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "garden", "Garden", 0)
	organizeTopic(t, s, "beds", "Beds", 0)
	before := fingerprint(t, s, "beds")
	res, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"beds","expected_fingerprint":"`+before+`","parent":"garden","pending":true,"why":"the first grouping"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if o := res.Organize; len(o.Ops) != 1 || o.Ops[0].Outcome != kbwire.TopicOpPending || o.Batch == "" {
		t.Fatalf("pending: %+v", o)
	}
	if tp, _ := kbEng(t, s).Store.Topic("beds"); tp.Parent != "" {
		t.Fatalf("a pending edit was written: parent %q", tp.Parent)
	}
	id := string(res.Organize.Batch)
	// kb.update without an extension is the user's.
	out, err := organizeRPC(t, s, assistantwire.MethodKBUpdate, `{"kind":"topics","id":"beds","confirm_batch":"`+id+`"}`)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if o := out.Organize; len(o.Ops) != 1 || o.Ops[0].Outcome != kbwire.TopicOpApplied {
		t.Fatalf("confirmed: %+v", o)
	}
	tp, _ := kbEng(t, s).Store.Topic("beds")
	if tp.Parent != "garden" || len(tp.Provenance) != 0 {
		t.Fatalf("the confirmed parent: %q provenance %v", tp.Parent, tp.Provenance)
	}
	if !strings.Contains(fmt.Sprint(tp.LockedFields), "parent") {
		t.Fatalf("the confirmed parent is not locked: %v", tp.LockedFields)
	}
	// The HTTP route answers the same: confirm again answers as the first time did, writing nothing; a bad action and
	// an unknown batch are bad requests.
	do := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("PUT", "/api/v1/kb/topics/beds/organizing", strings.NewReader(body))
		w := httptest.NewRecorder()
		serveHTTP(s, w, r)
		return w
	}
	if w := do(`{"action":"confirm","batch":"` + id + `"}`); w.Code/100 != 2 || !strings.Contains(w.Body.String(), "confirmed already") {
		t.Errorf("confirming twice: %d %s", w.Code, w.Body.String())
	}
	if w := do(`{"action":"maybe","batch":"` + id + `"}`); w.Code != 400 {
		t.Errorf("a bad action: %d", w.Code)
	}
	if w := do(`{"action":"undo","batch":"nope"}`); w.Code != 404 {
		t.Errorf("an unknown batch: %d", w.Code)
	}
	if w := do(`{"action":"undo","batch":"` + id + `"}`); w.Code/100 != 2 {
		t.Fatalf("undo: %d %s", w.Code, w.Body.String())
	}
	if tp, _ := kbEng(t, s).Store.Topic("beds"); tp.Parent != "" {
		t.Errorf("after the undo: parent %q", tp.Parent)
	}
}

// Fields an organizing call does not use are answered as ignored, each with why, not dropped silently (issue 12);
// an extension undoes its own batch over kb.update; the user lists every batch.
func TestKBTopicOrganizeIgnoredUndoAndList(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "garden", "Garden", 0)
	organizeTopic(t, s, "beds", "Beds", 2)
	res, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"beds","expected_fingerprint":"`+fingerprint(t, s, "beds")+`","parent":"garden",`+
			`"evidence":[{"chat":"c1","day":"2026-03-01"}],"unlock":["note"],"log":"moved","source":"curator"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var ignored []string
	for _, f := range res.Ignored {
		ignored = append(ignored, f.Field)
	}
	if strings.Join(ignored, ",") != "evidence,log,source,unlock" {
		t.Fatalf("ignored: %v", res.Ignored)
	}
	// unlock's reason says what the docs say: lock: false frees nothing, only an undo hands a parent back.
	if r := res.Ignored[3].Reason; !strings.Contains(r, "undo_batch") || strings.Contains(r, "leave it free") {
		t.Errorf("unlock's reason: %q", r)
	}
	if tp, _ := kbEng(t, s).Store.Topic("beds"); tp.Parent != "garden" || len(tp.Provenance["parent"].Evidence) != 0 {
		t.Fatalf("beds: parent %q provenance %+v", tp.Parent, tp.Provenance)
	}
	// The extension undoes its own batch.
	undo, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"beds","undo_batch":"`+string(res.Organize.Batch)+`"}}`)
	if err != nil || len(undo.Organize.Ops) != 1 || undo.Organize.Ops[0].Outcome != kbwire.TopicOpUndone {
		t.Fatalf("the extension's undo: %+v %v", undo.Organize, err)
	}
	if tp, _ := kbEng(t, s).Store.Topic("beds"); tp.Parent != "" {
		t.Fatalf("after the undo: parent %q", tp.Parent)
	}
	// The user's list holds it, undone.
	r := httptest.NewRequest("GET", "/api/v1/kb-organizing", nil)
	w := httptest.NewRecorder()
	serveHTTP(s, w, r)
	var list struct {
		Batches []kbwire.TopicBatch `json:"batches"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || w.Code != 200 {
		t.Fatalf("list: %d %v %s", w.Code, err, w.Body.String())
	}
	if len(list.Batches) != 1 || list.Batches[0].State != kbwire.TopicBatchUndone {
		t.Fatalf("list: %+v", list.Batches)
	}
}

// An extension's merge_into on a topic is only ever proposed: a pending batch of its own, shown by kb.get on both
// topics, never applied; it goes alone, and it needs expected_fingerprint like any organizing call.
func TestKBTopicMergeIntoProposed(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "garden", "Garden", 0)
	organizeTopic(t, s, "beds", "Beds", 2)
	organizeTopic(t, s, "compost", "Compost", 1)
	merge, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"compost","expected_fingerprint":"`+fingerprint(t, s, "compost")+`","merge_into":"beds","why":"one area"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if o := merge.Organize; len(o.Ops) != 1 || o.Ops[0].Outcome != kbwire.TopicOpProposed || o.Batch == "" {
		t.Fatalf("a merge: %+v", o)
	}
	if n := len(kbEng(t, s).Store.TopicPoints("beds")); n != 2 {
		t.Fatalf("a proposed merge changed the kept topic: %d points", n)
	}
	for _, slug := range []string{"compost", "beds"} {
		out, _, err := s.Request(context.Background(), assistantwire.MethodKBGet, json.RawMessage(`{"kind":"topics","id":"`+slug+`"}`))
		if err != nil {
			t.Fatal(err)
		}
		d := out.(assistantwire.KBGetResult).Detail
		if len(d.Organizing) != 1 || d.Organizing[0].State != kbwire.TopicBatchPending || d.Organizing[0].Edits[0].MergeInto != "beds" {
			t.Fatalf("%s's organizing: %+v", slug, d.Organizing)
		}
	}
	// Without the fingerprint, or with other edits, it is refused.
	if _, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"compost","merge_into":"garden"}}`); err == nil {
		t.Error("a merge without expected_fingerprint was taken")
	}
	if _, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate,
		`{"extension":"curator","params":{"kind":"topics","id":"compost","expected_fingerprint":"`+fingerprint(t, s, "compost")+`","merge_into":"garden","parent":"garden"}}`); err == nil {
		t.Error("a merge with a parent edit was taken")
	}
	// The user rejects it through kb.update.
	if _, err := organizeRPC(t, s, assistantwire.MethodKBUpdate, `{"kind":"topics","id":"beds","reject_batch":"`+string(merge.Organize.Batch)+`"}`); err != nil {
		t.Fatalf("the user's rejection: %v", err)
	}
}

// A topic a stopped write left half written, and that cannot be settled yet (its points do not read), holds calls on
// it: the user's confirmation of another batch on it is a conflict (409), not a server error; other topics go on.
func TestKBTopicOrganizeWaitsForAStoppedWrite(t *testing.T) {
	s := newKBService(t, newFakeHub())
	organizeTopic(t, s, "garden", "Garden", 0)
	organizeTopic(t, s, "beds", "Beds", 2)
	organizeTopic(t, s, "compost", "Compost", 0)
	send := func(slug, extra string) assistantwire.KBUpdateResult {
		t.Helper()
		res, err := organizeRPC(t, s, assistantwire.MethodKBExtensionUpdate, `{"extension":"curator","params":{"kind":"topics","id":"`+
			slug+`","expected_fingerprint":"`+fingerprint(t, s, slug)+`",`+extra+`}}`)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	pending := send("beds", `"parent":"garden","pending":true`)
	direct := send("beds", `"move_points":[{"ids":["p1"],"to":["Kept"]}]`)
	// What a stop leaves: the direct write's batch still applying.
	st := kbEng(t, s).Store
	logPath := filepath.Join(filepath.Dir(st.Path("topics", "garden")), ".organize.json")
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	var l map[string][]map[string]any
	if err := json.Unmarshal(raw, &l); err != nil {
		t.Fatal(err)
	}
	for _, b := range l["batches"] {
		if b["id"] == string(direct.Organize.Batch) {
			b["state"], b["inflight"] = "applying", map[string]any{"edits": 0, "undo": 0}
		}
	}
	if raw, err = json.Marshal(l); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.Path("topics", "beds"), "points.json"), []byte("{ trunc"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("PUT", "/api/v1/kb/topics/beds/organizing", strings.NewReader(`{"action":"confirm","batch":"`+string(pending.Organize.Batch)+`"}`))
	w := httptest.NewRecorder()
	serveHTTP(s, w, r)
	if w.Code != 409 {
		t.Errorf("confirming on a topic that waits: %d %s", w.Code, w.Body.String())
	}
	if res := send("compost", `"parent":"garden","dry_run":true`); len(res.Organize.Ops) != 1 || res.Organize.Ops[0].Outcome != kbwire.TopicOpApplied {
		t.Errorf("another topic: %+v", res.Organize)
	}
}
