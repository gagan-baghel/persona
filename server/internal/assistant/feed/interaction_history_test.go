package feed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// cardStore is the cards' store in the history's tests: the records it answers, in its order, and every read it was
// asked for. It does not page by time; pagingStore does.
type cardStore struct {
	recs  []db.InteractionRecord
	err   error
	reads []cardRead
}

// cardRead is one read of the newest cards: its machine, session and limit.
type cardRead struct {
	machine, session string
	limit            int
}

func (st *cardStore) Interactions(_ context.Context, machine, session string, limit int) ([]db.InteractionRecord, error) {
	st.reads = append(st.reads, cardRead{machine, session, limit})
	return st.recs, st.err
}

// pagingStore is a cardStore that also pages back by time: every query it was asked, and the page (or error) it
// answers.
type pagingStore struct {
	cardStore
	page    db.InteractionPage
	pageErr error
	queries []db.InteractionQuery
}

func (st *pagingStore) InteractionsPage(_ context.Context, q db.InteractionQuery) (db.InteractionPage, error) {
	st.queries = append(st.queries, q)
	return st.page, st.pageErr
}

var historyAt = time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)

// asked is a question card raised in session's directory cwd on machine, m minutes after historyAt.
func asked(id, machine, session, cwd string, m int) proto.Interaction {
	return proto.Interaction{ID: id, MachineID: machine, SessionID: session, Cwd: cwd, Kind: proto.IxQuestion,
		CreatedAt: historyAt.Add(time.Duration(m) * time.Minute),
		Questions: []proto.Question{{Question: "Which one?", Options: []proto.QuestionOption{{Label: "A"}, {Label: "B"}}}}}
}

// history is GET /api/v1/interactions/history?query on c with the request's headers: its status and its body.
func history(t *testing.T, c *Component, query url.Values, headers map[string]string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/interactions/history?"+query.Encode(), nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	c.ServeInteractionHistory(w, r)
	return w.Code, w.Body.String()
}

// encoded is v as the history writes it.
func encoded(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

// errorOf is the error an answer's body carries.
func errorOf(t *testing.T, body string) string {
	t.Helper()
	var b struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatalf("%q: %v", body, err)
	}
	return b.Error
}

// extensionToken is the headers of a request an extension's token makes.
var extensionToken = map[string]string{assistantwire.RoleHeader: roleExtension}

// Without since, before or kind the history is the store's newest cards of the machine (as the fleet names it) and
// the session, up to limit, in the store's order, each saying whether the user may still change an answer the
// assistant gave; an elicitation only for an app that takes them. Without a store it is empty; a store that fails is
// a 500.
func TestHistoryReadsTheNewestCards(t *testing.T) {
	h := memoryHost(t)
	c := New(h)
	if code, body := history(t, c, url.Values{"machine_id": {"mac"}}, nil); code != http.StatusOK || body != "{\"interactions\":[]}\n" {
		t.Fatalf("no store: %d %q", code, body)
	}

	picked := &proto.Resolution{Answers: map[string]string{"Which one?": "A"}}
	delegated := &proto.Resolution{Answers: map[string]string{"Which one?": "B"}, AnsweredBy: proto.AnsweredByAssistant, Reason: "usual pick"}
	permission := proto.Interaction{ID: "p1", MachineID: "mac", SessionID: "s1", Kind: proto.IxPermission}
	elicitation := proto.Interaction{ID: "e1", MachineID: "mac", SessionID: "s1", Kind: proto.IxElicitation}
	recs := []db.InteractionRecord{
		{Interaction: asked("q1", "mac", "s1", "/work/a", 1), Status: "resolved", Resolution: picked},
		{Interaction: asked("q2", "mac", "s1", "/work/a", 2), Status: "resolved", Resolution: delegated},
		{Interaction: asked("q3", "mac", "s1", "/work/a", 3), Status: "expired", Resolution: &proto.Resolution{
			Answers: map[string]string{"Which one?": "A"}, AnsweredBy: proto.AnsweredByDefault, Late: true}},
		{Interaction: asked("q4", "mac", "s1", "/work/a", 4), Status: "pending", Resolution: delegated},
		{Interaction: permission, Status: "resolved", Resolution: &proto.Resolution{Allow: new(true), AnsweredBy: proto.AnsweredByAssistant}},
		{Interaction: elicitation, Status: "resolved"},
	}
	st := &pagingStore{cardStore: cardStore{recs: recs}}
	h.interactions, h.fleetNames = st, map[string]string{"old-mac": "mac"}
	code, body := history(t, c, url.Values{"machine_id": {"old-mac"}, "session_id": {"s1"}, "limit": {"7"}}, nil)
	want := encoded(t, map[string]any{"interactions": []historyRecord{
		{InteractionRecord: recs[0]}, {InteractionRecord: recs[1], Reanswerable: true}, {InteractionRecord: recs[2]},
		{InteractionRecord: recs[3]}, {InteractionRecord: recs[4]},
	}})
	if code != http.StatusOK || body != want {
		t.Fatalf("history: %d\n%s\nwant\n%s", code, body, want)
	}
	code, body = history(t, c, url.Values{}, map[string]string{assistantwire.ElicitationHeader: "1"})
	want = encoded(t, map[string]any{"interactions": []historyRecord{
		{InteractionRecord: recs[0]}, {InteractionRecord: recs[1], Reanswerable: true}, {InteractionRecord: recs[2]},
		{InteractionRecord: recs[3]}, {InteractionRecord: recs[4]}, {InteractionRecord: recs[5]},
	}})
	if code != http.StatusOK || body != want {
		t.Fatalf("history for an app that takes elicitations: %d\n%s\nwant\n%s", code, body, want)
	}
	if want := []cardRead{{"mac", "s1", 7}, {"", "", 0}}; !slices.Equal(st.reads, want) || st.queries != nil {
		t.Fatalf("reads %v and pages %v, want %v and none", st.reads, st.queries, want)
	}

	st.err = errors.New("the history cannot be read")
	if code, body := history(t, c, url.Values{}, nil); code != http.StatusInternalServerError || errorOf(t, body) != "the history cannot be read" {
		t.Fatalf("a store that fails: %d %q", code, body)
	}
}

// With since, before or kind the history pages back by time: the store gets the whole query, the machine as the fleet
// names it, and a full page's cursor goes back as next_before and next_before_id. A time that is not RFC 3339, or a
// before_id without before, is refused before the store is asked; a store that does not page, or fails, is a 500.
func TestHistoryPagesBackByTime(t *testing.T) {
	h := memoryHost(t)
	c := New(h)
	st := &pagingStore{}
	h.interactions, h.fleetNames = st, map[string]string{"old-mac": "mac"}
	before := historyAt.Add(30*time.Minute + 500*time.Millisecond)
	next := historyAt.Add(10*time.Minute + 250*time.Millisecond)
	recs := []db.InteractionRecord{
		{Interaction: asked("q3", "mac", "s1", "/work/a", 20), Status: "pending"},
		{Interaction: asked("q2", "mac", "s1", "/work/a", 10), Status: "resolved"},
	}
	st.page = db.InteractionPage{Records: recs, NextBefore: &next, NextBeforeID: "q2"}
	code, body := history(t, c, url.Values{"machine_id": {"old-mac"}, "session_id": {"s1"}, "kind": {proto.IxQuestion},
		"since": {historyAt.Format(time.RFC3339)}, "before": {before.Format(time.RFC3339Nano)}, "before_id": {"q4"},
		"limit": {"2"}}, nil)
	want := encoded(t, map[string]any{"interactions": []historyRecord{{InteractionRecord: recs[0]}, {InteractionRecord: recs[1]}},
		"next_before": next.Format(time.RFC3339Nano), "next_before_id": "q2"})
	if code != http.StatusOK || body != want {
		t.Fatalf("a page: %d\n%s\nwant\n%s", code, body, want)
	}
	wantQuery := db.InteractionQuery{Machine: "mac", Session: "s1", Kind: proto.IxQuestion, Since: historyAt, Before: before,
		BeforeID: "q4", Limit: 2}
	if len(st.queries) != 1 || !reflect.DeepEqual(st.queries[0], wantQuery) || st.reads != nil {
		t.Fatalf("queries %+v and reads %v, want [%+v] and none", st.queries, st.reads, wantQuery)
	}

	// kind alone pages too; a page that is not full carries no cursor.
	st.page = db.InteractionPage{Records: recs[:1]}
	code, body = history(t, c, url.Values{"kind": {proto.IxPermission}}, nil)
	if want := encoded(t, map[string]any{"interactions": []historyRecord{{InteractionRecord: recs[0]}}}); code != http.StatusOK || body != want {
		t.Fatalf("kind alone: %d\n%s\nwant\n%s", code, body, want)
	}
	if got := st.queries[1:]; !reflect.DeepEqual(got, []db.InteractionQuery{{Kind: proto.IxPermission}}) {
		t.Fatalf("kind alone asked %+v", got)
	}

	for _, bad := range []struct {
		query url.Values
		err   string
	}{
		{url.Values{"since": {"yesterday"}}, "since must be an RFC 3339 time"},
		{url.Values{"before": {"2026-03-01"}}, "before must be an RFC 3339 time"},
		{url.Values{"since": {historyAt.Format(time.RFC3339)}, "before_id": {"q1"}}, "before_id goes with before"},
	} {
		if code, body := history(t, c, bad.query, nil); code != http.StatusBadRequest || errorOf(t, body) != bad.err {
			t.Errorf("%v: %d %q, want 400 %q", bad.query, code, body, bad.err)
		}
	}
	if len(st.queries) != 2 || st.reads != nil {
		t.Fatalf("a bad request reached the store: queries %+v, reads %v", st.queries, st.reads)
	}

	st.pageErr = errors.New("the page cannot be read")
	if code, body := history(t, c, url.Values{"kind": {proto.IxQuestion}}, nil); code != http.StatusInternalServerError || errorOf(t, body) != "the page cannot be read" {
		t.Fatalf("a page that fails: %d %q", code, body)
	}
	plain := &cardStore{recs: recs}
	h.interactions = plain
	if code, body := history(t, c, url.Values{"kind": {proto.IxQuestion}}, nil); code != http.StatusInternalServerError || errorOf(t, body) != errNoTable.Error() {
		t.Fatalf("a store that does not page: %d %q", code, body)
	}
	if code, _ := history(t, c, url.Values{}, nil); code != http.StatusOK || !slices.Equal(plain.reads, []cardRead{{"", "", 0}}) {
		t.Fatalf("a store that does not page, read without since, before or kind: %d, reads %v", code, plain.reads)
	}
}

// An extension's token is never shown a private card, a card of a space hidden from extensions by its directory or by
// its conversation's (listed by its computer), or a card without a directory whose conversation cannot be found (not
// listed, or its computer's list unreadable); of what it is shown, the values filled into a card's fields and the
// answering device are left out, in its answer only. Each computer's list is read once, and none for a token that is
// not an extension's.
func TestHistoryForAnExtensionFailsClosed(t *testing.T) {
	const healthDir = "/home/me/.persona/" + identity.SpaceHealth
	if identity.SpaceAt(healthDir+"/reports") != identity.SpaceHealth {
		t.Fatalf("%s is not in the health space", healthDir)
	}
	h := memoryHost(t)
	h.hiddenSpaces = map[string]bool{identity.SpaceHealth: true}
	h.SetSessions("mac",
		proto.Session{MachineID: "mac", SessionID: "s1", Cwd: "/work/project"},
		proto.Session{MachineID: "mac", SessionID: "h1", Cwd: "/work/elsewhere", Space: identity.SpaceHealth},
		proto.Session{MachineID: "mac", SessionID: "h2", Cwd: healthDir},              // the space from its directory
		proto.Session{MachineID: "mac", SessionID: "h3", Cwd: healthDir + "/reports"}, // and from a folder inside it
	)
	private := asked("private", "mac", "s1", "/work/project", 2)
	private.Private = true
	form := proto.Interaction{ID: "form", MachineID: "mac", SessionID: "s1", Cwd: "/work/project", Kind: proto.IxPermission}
	via := &db.CardAnswerer{Kind: "device", DeviceID: "phone-1", Device: "Phone", Platform: "ios", Owner: true}
	recs := []db.InteractionRecord{
		{Interaction: asked("plain", "mac", "s1", "/work/project", 1), Status: "resolved", AnsweredVia: via,
			Resolution: &proto.Resolution{Answers: map[string]string{"Which one?": "B"}}},
		{Interaction: private, Status: "resolved"},
		{Interaction: asked("health-cwd", "mac", "s1", healthDir+"/reports", 3), Status: "pending"},
		{Interaction: asked("health-session", "mac", "h1", "", 4), Status: "pending"},
		{Interaction: asked("health-dir-session", "mac", "h2", "", 5), Status: "pending"},
		{Interaction: asked("health-subdir-session", "mac", "h3", "", 6), Status: "pending"},
		{Interaction: asked("unknown-session", "mac", "gone", "", 7), Status: "pending"},
		{Interaction: asked("offline-dir", "offline", "o1", "/work/project", 8), Status: "pending"},
		{Interaction: asked("offline-no-dir", "offline", "o2", "", 9), Status: "pending"},
		{Interaction: form, Status: "resolved", AnsweredVia: via,
			Resolution: &proto.Resolution{Allow: new(true), Values: map[string]string{"password": "example-secret"}}},
	}
	h.interactions = &cardStore{recs: recs}
	c := New(h)

	code, body := history(t, c, url.Values{}, nil)
	all := make([]historyRecord, 0, len(recs))
	for _, rec := range recs {
		all = append(all, historyRecord{InteractionRecord: rec})
	}
	if want := encoded(t, map[string]any{"interactions": all}); code != http.StatusOK || body != want {
		t.Fatalf("full credentials: %d\n%s\nwant\n%s", code, body, want)
	}
	if h.sessionReads != nil {
		t.Fatalf("full credentials read the sessions of %v", h.sessionReads)
	}

	code, body = history(t, c, url.Values{}, extensionToken)
	shownVia := &db.CardAnswerer{Kind: "device", Platform: "ios", Owner: true}
	shownPlain, shownForm := recs[0], recs[9]
	shownPlain.AnsweredVia, shownForm.AnsweredVia = shownVia, shownVia
	shownForm.Resolution = &proto.Resolution{Allow: new(true)}
	want := encoded(t, map[string]any{"interactions": []historyRecord{
		{InteractionRecord: shownPlain}, {InteractionRecord: recs[7]}, {InteractionRecord: shownForm},
	}})
	if code != http.StatusOK || body != want {
		t.Fatalf("extension: %d\n%s\nwant\n%s", code, body, want)
	}
	if want := []string{"mac", "offline"}; !slices.Equal(h.sessionReads, want) {
		t.Fatalf("the extension's history read the sessions of %v, want %v", h.sessionReads, want)
	}
	if kept := recs[9]; kept.Resolution.Values["password"] != "example-secret" || kept.AnsweredVia != via || via.DeviceID != "phone-1" {
		t.Fatalf("the extension's answer changed the store's record: %+v %+v", kept.Resolution, kept.AnsweredVia)
	}
}

// ExtensionHidesInteraction bars an extension's token from a card the history does not show it, and from one whose
// conversation is noted in a space hidden from extensions even when its computer no longer lists it (#12216).
func TestExtensionHidesInteraction(t *testing.T) {
	h := memoryHost(t)
	h.hiddenSpaces = map[string]bool{identity.SpaceHealth: true}
	h.noted = map[string]string{"noted-hidden": identity.SpaceHealth, "noted-shown": "work"}
	h.SetSessions("mac", proto.Session{MachineID: "mac", SessionID: "s1", Cwd: "/work/project"})
	c, ctx := New(h), context.Background()
	private := asked("private", "mac", "s1", "/work/project", 2)
	private.Private = true
	for _, tc := range []struct {
		ix   proto.Interaction
		want bool
	}{
		{asked("listed", "mac", "s1", "/work/project", 1), false},
		{private, true},
		{asked("noted-hidden", "mac", "noted-hidden", "/work/project", 3), true},
		{asked("noted-shown", "mac", "noted-shown", "/work/project", 4), false},
		{asked("no-session", "mac", "", "/work/project", 5), false},
		{asked("unknown-session", "mac", "gone", "", 6), true},
	} {
		if got := c.ExtensionHidesInteraction(ctx, db.InteractionRecord{Interaction: tc.ix}); got != tc.want {
			t.Errorf("%s: hidden %v, want %v", tc.ix.ID, got, tc.want)
		}
	}

	// Anyone else is shown every card, and no computer is asked for its list.
	h.sessionReads = nil
	recs := []db.InteractionRecord{{Interaction: private}, {Interaction: asked("unknown-session", "mac", "gone", "", 6)}}
	if got := c.extensionHiddenCards(ctx, false, recs); !slices.Equal(got, []bool{false, false}) || h.sessionReads != nil {
		t.Fatalf("not an extension: hidden %v, sessions read of %v", got, h.sessionReads)
	}
}

// A brief's waiting rows reach an extension's token only for the cards it may see: a private card, one of a hidden
// space or one noted in a hidden space is left out, and so is one that is neither pending nor kept.
func TestExtensionBriefWaitsOnlyOnCardsItMaySee(t *testing.T) {
	const healthDir = "/home/me/.persona/" + identity.SpaceHealth
	h := memoryHost(t)
	h.hiddenSpaces = map[string]bool{identity.SpaceHealth: true}
	h.noted = map[string]string{"s2": identity.SpaceHealth}
	h.SetSessions("mac", proto.Session{MachineID: "mac", SessionID: "s1", Cwd: "/work/project"})
	private := asked("w-private", "mac", "s1", "/work/project", 2)
	private.Private = true
	h.pending = []proto.Interaction{
		asked("w-shown", "mac", "s1", "/work/project", 1),
		private,
		asked("w-health", "mac", "s1", healthDir+"/reports", 3),
		asked("w-noted", "mac", "s2", "/work/project", 4),
	}
	brief := ExtBriefBody{Title: "Brief", Waiting: []modapi.BriefBodyRow{
		{ID: "w-shown", Title: "shown"}, {ID: "w-private", Title: "private"}, {ID: "w-health", Title: "health"},
		{ID: "w-noted", Title: "noted"}, {ID: "w-unknown", Title: "unknown"},
	}}
	items := []assistantwire.FeedItem{card("i-brief", modapi.FeedKindBrief, "", historyAt, brief)}
	out, _, _ := ExtensionFeed(New(h), context.Background(), items, map[string]*testPlan{}, planTasks)
	if len(out) != 1 {
		t.Fatalf("items %v, want the brief", ids(out))
	}
	var got ExtBriefBody
	if err := json.Unmarshal(out[0].Body, &got); err != nil {
		t.Fatal(err)
	}
	if want := []modapi.BriefBodyRow{{ID: "w-shown", Title: "shown"}}; !reflect.DeepEqual(got.Waiting, want) {
		t.Fatalf("waiting %+v, want %+v", got.Waiting, want)
	}
}
