package knowledge

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
)

// The selection's routes and storage (kb_selection.go) against an in-memory settings table and a fake hub, moved
// from the root package (#22701). The candidates, which the knowledge-history module lists, stay with the module's
// tests in the root (kb_history_tools_test.go).

func selectionCall(s *Component, method, path, body, role string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set(assistantwire.RoleHeader, role)
	w := httptest.NewRecorder()
	serveHTTP(s, w, r)
	return w
}

func selectionOf(t *testing.T, w *httptest.ResponseRecorder) kb.Selection {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	sel, err := kb.ParseSelection(w.Body.Bytes())
	if err != nil {
		t.Fatalf("%v: %s", err, w.Body)
	}
	return sel
}

func selectionJSON(t *testing.T, sel kb.Selection) string {
	t.Helper()
	raw, err := json.Marshal(sel)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// ageSelection makes the choice read last d older than it is.
func ageSelection(s *Component, d time.Duration) {
	if cur := s.kb.selection.cur.Load(); cur != nil {
		s.kb.selection.cur.Store(&SelectionCached{sel: cur.sel, at: cur.at.Add(-d)})
	}
}

// No document saved: GET is the defaults. PUT keeps a whole document, which GET then gives back as it was, the
// engine goes by at once (cached, refreshed on PUT), and the apps hear of.
func TestKBSelectionRoundTrip(t *testing.T) {
	f, st := newFakeHub(), newKBStore()
	s := kbServiceOn(t, f, st, t.TempDir(), nil)
	got := selectionOf(t, selectionCall(s, "GET", "/api/v1/kb/selection", "", "full"))
	if selectionJSON(t, got) != selectionJSON(t, kb.Defaults()) {
		t.Fatalf("defaults: %s", selectionJSON(t, got))
	}
	e := kbEng(t, s)
	if sel := e.Selection(); sel.Messages.Rules[kb.RuleGroup].On {
		t.Fatal("the engine's selection is not the defaults")
	}

	want := kb.Defaults()
	r := want.Messages.Rules[kb.RuleGroup]
	r.On, r.Days = true, new(int)
	*r.Days = 30
	want.Messages.Rules[kb.RuleGroup] = r
	want.Messages.Order = [][]string{{kb.RuleMuted}, {kb.RuleMentions, kb.RuleMine}, {kb.RuleDM}, {kb.RuleGroup}, {kb.RuleBot}, {kb.RuleOfficial}, {kb.RuleCollapsed}, {kb.RuleDone}}
	want.Items = []kb.SelectionItem{{Source: "chat", Kind: kb.ItemChat, ID: "g1", Name: "Group One", Read: true, Store: true}}
	back := 90
	want.History = map[string]kb.HistorySelection{"chat": {BackDays: &back}}
	before := len(f.Events())
	put := selectionOf(t, selectionCall(s, "PUT", "/api/v1/kb/selection", selectionJSON(t, want), "full"))
	if selectionJSON(t, put) != selectionJSON(t, want) {
		t.Fatalf("PUT answered %s", selectionJSON(t, put))
	}
	if got := selectionOf(t, selectionCall(s, "GET", "/api/v1/kb/selection", "", "full")); selectionJSON(t, got) != selectionJSON(t, want) {
		t.Fatalf("GET after PUT %s", selectionJSON(t, got))
	}
	if sel := e.Selection(); !sel.Messages.Rules[kb.RuleGroup].On || sel.Item("chat", kb.ItemChat, "g1") == nil || sel.BackDays("chat") != 90 {
		t.Fatalf("the engine still goes by the old document: %+v", sel.Messages.Rules[kb.RuleGroup])
	}
	told := false
	for _, ev := range f.Events()[before:] {
		told = told || ev["type"] == "kb_selection"
	}
	if !told {
		t.Fatalf("no kb_selection event: %v", f.Events()[before:])
	}
	// Stored as JSON in the settings table, under its key.
	var stored json.RawMessage
	if ok, err := st.Setting(context.Background(), SelectionKey, &stored); !ok || err != nil || !strings.Contains(string(stored), `"g1"`) {
		t.Fatalf("stored %s %v %v", stored, ok, err)
	}
}

// PUT validates the whole document and changes nothing when it refuses it.
func TestKBSelectionValidation(t *testing.T) {
	st := newKBStore()
	s := kbServiceOn(t, newFakeHub(), st, t.TempDir(), nil)
	good := selectionJSON(t, kb.Defaults())
	cases := map[string]string{
		"unknown rule":     strings.Replace(good, `"mentions":{`, `"loud":{"on":true,"days":null,"attachment_days":null},"mentions":{`, 1),
		"unknown field":    strings.Replace(good, `"version":1`, `"version":1,"extra":true`, 1),
		"rule twice":       strings.Replace(good, `["mentions","mine"]`, `["mentions","mine","dm"]`, 1),
		"rule missing":     strings.Replace(good, `["done"]`, `[]`, 1),
		"zero days":        strings.Replace(good, `"dm":{"on":true,"days":null`, `"dm":{"on":true,"days":0`, 1),
		"context too wide": strings.Replace(good, `"context":50`, `"context":201`, 1),
		"item without id":  strings.Replace(good, `"items":[]`, `"items":[{"source":"chat","kind":"chat","id":"","read":true,"store":false,"days":null}]`, 1),
		"item kind":        strings.Replace(good, `"items":[]`, `"items":[{"source":"chat","kind":"thread","id":"x","read":true,"store":false,"days":null}]`, 1),
		"store unread":     strings.Replace(good, `"items":[]`, `"items":[{"source":"chat","kind":"chat","id":"x","read":false,"store":true,"days":null}]`, 1),
		"version":          strings.Replace(good, `"version":1`, `"version":2`, 1),
		"not json":         `{"version":`,
	}
	for name, body := range cases {
		if body == good {
			t.Fatalf("%s: the case changed nothing", name)
		}
		if w := selectionCall(s, "PUT", "/api/v1/kb/selection", body, "full"); w.Code != 400 {
			t.Fatalf("%s: HTTP %d %s", name, w.Code, w.Body)
		}
	}
	if w := selectionCall(s, "PUT", "/api/v1/kb/selection", good, "answer"); w.Code != 403 {
		t.Fatalf("a read-only device: HTTP %d", w.Code)
	}
	if ok, _ := st.Setting(context.Background(), SelectionKey, &json.RawMessage{}); ok {
		t.Fatal("a refused document was stored")
	}
	if w := selectionCall(s, "PUT", "/api/v1/kb/selection", good, "full"); w.Code != 200 {
		t.Fatalf("the defaults: HTTP %d %s", w.Code, w.Body)
	}
}

// A selection that cannot be read keeps everything (every rule on), never the defaults that would drop what a chat
// sends; once read, what was read holds while the database is away.
func TestKBSelectionUnreadableKeepsEverything(t *testing.T) {
	st := newKBStore()
	s := kbServiceOn(t, newFakeHub(), st, t.TempDir(), nil)
	e := kbEng(t, s)
	st.setDown(true)
	sel := e.Selection()
	for name, r := range sel.Messages.Rules {
		if !r.On || r.Days != nil {
			t.Fatalf("%s while the database is down: %+v", name, r)
		}
	}
	if w := selectionCall(s, "GET", "/api/v1/kb/selection", "", "full"); w.Code != 503 {
		t.Fatalf("GET while down: HTTP %d", w.Code)
	}
	st.setDown(false)
	s.kb.selection.failedAt.Store(0) // the last failed read forgotten: the next one may read again
	if sel := e.Selection(); sel.Messages.Rules[kb.RuleGroup].On {
		t.Fatal("the defaults were not read once the database was back")
	}
	st.setDown(true)
	ageSelection(s, 2*SelectionFresh)
	if sel := e.Selection(); sel.Messages.Rules[kb.RuleGroup].On {
		t.Fatal("what was read did not hold while the database was down")
	}
}

// While the database is away a document read before holds, and the database is asked again only a minute later: every
// ingest of an outage does not wait on it in turn.
func TestKBSelectionFailedReadBacksOff(t *testing.T) {
	st := newKBStore()
	s := kbServiceOn(t, newFakeHub(), st, t.TempDir(), nil)
	e := kbEng(t, s)
	if sel := e.Selection(); sel.Stopgap() {
		t.Fatal("the defaults did not read")
	}
	st.mu.Lock()
	st.down = true
	st.reads = 0
	st.mu.Unlock()
	ageSelection(s, 2*SelectionFresh)
	for range 20 {
		if sel := e.Selection(); sel.Stopgap() || sel.Messages.Rules[kb.RuleGroup].On {
			t.Fatal("what was read did not hold")
		}
		if _, err := s.Selection(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	st.mu.Lock()
	reads := st.reads
	st.mu.Unlock()
	if reads != 1 {
		t.Fatalf("the database was asked %d times during the outage", reads)
	}
}

// A document that cannot be read and never was stands in as a stopgap: everything is written, and the engine prunes
// nothing, so a line the user keeps longer than text_days survives the outage.
func TestKBSelectionStopgapPrunesNothing(t *testing.T) {
	st := newKBStore()
	s := kbServiceOn(t, newFakeHub(), st, t.TempDir(), nil)
	e := kbEng(t, s)
	st.setDown(true) // and nothing read yet (a restart)
	s.kb.selection.cur.Store(nil)
	s.kb.selection.failedAt.Store(0)
	if !e.Selection().Stopgap() {
		t.Fatal("not a stopgap while the database is down")
	}
	ch := &kb.Chat{ID: "chat-g", Source: "chat", SourceID: "g", Kind: "group", Name: "G"}
	if err := e.Store.PutChat(ch); err != nil {
		t.Fatal(err)
	}
	old := time.Now().AddDate(0, 0, -(e.Retention().Text() + 30))
	if err := e.Store.AppendMessages(ch, []kb.Line{{At: old, Sender: "S", Text: "kept 3650 days by the user"}}); err != nil {
		t.Fatal(err)
	}
	if n := e.Prune(time.Now()); n != 0 || len(e.Store.Days(ch.ID)) != 1 {
		t.Fatalf("pruned %d under the stopgap", n)
	}
}

// The manager-advertised importable sources (K2b of #16266): with the knowledge-history module the
// list is the connectors.archives projection filtered to history-capable sources, sorted by id;
// without the importer layer the manager says unavailable instead of letting clients guess.
func TestKBSelectionSourcesAdvertisesHistorySources(t *testing.T) {
	f := newFakeHub()
	f.answerApp(assistantwire.AppConnectors, assistantwire.ConnectorsArchives, func(json.RawMessage) (any, error) {
		return assistantwire.Archives{Archives: []assistantwire.ArchiveSource{
			{ID: "zebra", History: true},
			{ID: "anchors", History: true, HistoryAnchors: true},
			{ID: "archive-only", History: false},
			{ID: "mail", History: false, Media: true},
		}}, nil
	})
	s := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)
	s.ui = stubUI{} // the module present: the advertisement asks it nothing

	w := selectionCall(s, "GET", "/api/v1/kb/selection/sources", "", "full")
	if w.Code != 200 {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	var out selectionSourcesBody
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Available || out.Reason != "" {
		t.Fatalf("the importer is present: %+v", out)
	}
	if len(out.Sources) != 2 {
		t.Fatalf("only history sources are advertised: %+v", out.Sources)
	}
	if out.Sources[0].ID != "anchors" || !out.Sources[0].HistoryAnchors {
		t.Fatalf("sorted anchors first with its flag: %+v", out.Sources[0])
	}
	if out.Sources[1].ID != "zebra" || out.Sources[1].HistoryAnchors {
		t.Fatalf("zebra second without anchors flag: %+v", out.Sources[1])
	}
	if n := len(f.appParams(assistantwire.AppConnectors, assistantwire.ConnectorsArchives)); n != 1 {
		t.Fatalf("the archives projection was asked %d times", n)
	}
}

// Without the importer layer (compiled out under persona_core_only / persona_without_knowledge_history,
// or switched off) the advertisement is an explicit unavailable list, and the connectors are not asked.
func TestKBSelectionSourcesUnavailableWithoutImporter(t *testing.T) {
	f := newFakeHub() // UI nil: exactly the handler's predicate for a build without the module or a switched-off module
	asked := false
	f.answerApp(assistantwire.AppConnectors, assistantwire.ConnectorsArchives, func(json.RawMessage) (any, error) {
		asked = true
		return assistantwire.Archives{Archives: []assistantwire.ArchiveSource{{ID: "chat", History: true}}}, nil
	})
	s := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)

	w := selectionCall(s, "GET", "/api/v1/kb/selection/sources", "", "full")
	if w.Code != 200 {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	var out selectionSourcesBody
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Available || out.Reason != selectionSourcesReasonHistoryUnavailable || len(out.Sources) != 0 {
		t.Fatalf("expected an explicit unavailable advertisement: %+v", out)
	}
	if asked {
		t.Fatal("the connectors projection must not be asked without the importer")
	}
}

// A disabled knowledge base answers the same 503 codes as the candidates route.
func TestKBSelectionSourcesKBOff(t *testing.T) {
	f := newFakeHub()
	f.hello.KB = &assistantwire.KBSettings{Off: true}
	s := kbServiceOn(t, f, newKBStore(), t.TempDir(), nil)

	w := selectionCall(s, "GET", "/api/v1/kb/selection/sources", "", "full")
	if w.Code != 503 {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != assistantwire.CodeKBDisabled {
		t.Fatalf("code %v body %s", body["code"], w.Body)
	}
}

// selectionSourcesBody is GET /api/v1/kb/selection/sources' answer, as a client reads it.
type selectionSourcesBody struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason"`
	Sources   []struct {
		ID             string `json:"id"`
		HistoryAnchors bool   `json:"history_anchors"`
	} `json:"sources"`
}
