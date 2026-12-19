package views

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Hosts and the root's test helpers that the views' card-action, Dashboard history, Overview card and card-event
// tests use (view_actions_version, pages_history, pages_overview_host and views_events, moved from the root package
// for #7891). Each Host answers as the root's viewsHost does for the Service the root's test built; the rest of the
// Host is nil, so a method none of these tests needs panics instead of answering a guess.

// cardHost is the root's newCardFixture Service (newServiceOn on newFakeHub().withMachine() and a real database): the
// views' routes served on a mux of its own, as the root's Service serves them among its own.
type cardHost struct {
	*fakeHub
	store platform.Store
	mux   *http.ServeMux
}

// newCardHost is the root's newFakeHub().withMachine() for the card tests: the assistant's machine "server", no
// sessions yet.
func newCardHost(t *testing.T) *cardHost {
	t.Helper()
	f := &fakeHub{base: platformtest.NewBase(t)}
	f.withMachine()
	return &cardHost{fakeHub: f, mux: http.NewServeMux()}
}

// newServiceOn is the root's newServiceOn for the card tests: the views on f with database as their store, and the
// card routes served (the root's New serves them).
func newServiceOn(t *testing.T, f *cardHost, database *db.DB) *Component {
	t.Helper()
	f.store = repositorystore.New(database)
	c := New(f)
	c.ViewActionRoutes()
	return c
}

func (h *cardHost) Store() platform.Store { return h.store }

func (h *cardHost) Handle(pattern string, fn http.HandlerFunc) {
	h.base.Handle(pattern, fn)
	h.mux.HandleFunc(pattern, fn)
}

func (h *cardHost) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// OwnerWordsProgress is the module's progress port: its Apply takes only the keys of its own cards (CardPrefix), and
// none of these tests' cards is one, so every answer is the one modapi.NoOwnerWordsProgress gives.
func (h *cardHost) OwnerWordsProgress() modapi.OwnerWordsProgressPort {
	return modapi.NoOwnerWordsProgress{}
}

// pagesSettings are the fields of the root's Settings that the views read in these tests (Service.settings): the
// Dashboards switch. pagesTestService also saves the assistant's machine, the main conversation main-1 on "server" and
// the time zone UTC; no method these tests reach reads them (MainChat and ZoneName are left to the nil Host), and the
// root's location in UTC is the FakeBase's.
type pagesSettings struct {
	Dashboards *bool
}

// pagesHost is the root's pagesTestService Service: a real database, the assistant's machine "server" with its main
// conversation main-1 and conversation conv-1, the hub's web address https://hub.example.com (its Feishu status's
// public URL, which the root's webBase reads), no device layer, and the settings pagesTestService saves.
type pagesHost struct {
	*fakeHub
	store platform.Store
	mu    sync.Mutex
	set   pagesSettings
}

func (h *pagesHost) Store() platform.Store { return h.store }

// AssistantID is the root's Service.id: none, as newServiceOn passes Options{}.
func (h *pagesHost) AssistantID() string { return "" }

// DashboardsSetting is the root's dashboardsSetting: the owner turned Dashboards on.
func (h *pagesHost) DashboardsSetting(context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.set.Dashboards != nil && *h.set.Dashboards
}

// The page routines the pages call when a page is removed or deleted (pageroutine's Removed and Deleted,
// assistant/pageroutine/pages_routine.go) reach the schedule, which a views test does not have. For a page with no
// routine (routineID "") and no scheduled routine bound to it, which is every page these tests make, the root changes
// nothing: it reads the schedule, finds no task with the page's id, and neither saves nor deletes one. That is what
// these answer. A page with a routine needs the schedule and its test stays in the root, so a routine id panics here.

func (h *pagesHost) PageRoutineRemoved(_ context.Context, _ string, routineID string) {
	noPageRoutine(routineID)
}

func (h *pagesHost) PageRoutineDeleted(_ context.Context, _ string, routineID string) {
	noPageRoutine(routineID)
}

func noPageRoutine(routineID string) {
	if routineID != "" {
		panic("views test host: page routine " + routineID + " needs the root's schedule")
	}
}

// pagesTestService is the root's pagesTestService (pages_test.go): the views on a clean real database with no pages
// yet, the main conversation main-1 and conversation conv-1 on machine "server", and Dashboards on. The root's extra
// loggers (also) are left out: no test here passes one.
func pagesTestService(t *testing.T) (*Component, *pagesHost, *db.DB) {
	t.Helper()
	url := os.Getenv("PERSONA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PERSONA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	database, err := db.Open(ctx, url, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	// A clean database, as todoTestDB leaves one: not only the pages. A page alert's push reads the Manager's attention
	// digest (tw_attention_prefs), which a test before it may have saved (#21876).
	if err := database.TruncateForTest(ctx); err != nil {
		t.Fatal(err)
	}
	f := &fakeHub{base: platformtest.NewBase(t)}
	f.withMachine()
	f.base.SetSessions("server", proto.Session{SessionID: "main-1", Assistant: true}, proto.Session{SessionID: "conv-1", Assistant: true})
	f.base.SetWebBase("https://hub.example.com")
	on := true
	h := &pagesHost{fakeHub: f, store: repositorystore.New(database), set: pagesSettings{Dashboards: &on}}
	return New(h), h, database
}

// setSettings is the root's setSettings for the views: fn applied to the settings the host answers from, read again
// at once (the root's updateSettings refreshes its cache, and its settingsChanged has no part in the views).
func setSettings(t testing.TB, s *Component, fn func(*pagesSettings)) {
	t.Helper()
	h := s.host.(*pagesHost)
	h.mu.Lock()
	defer h.mu.Unlock()
	fn(&h.set)
}

// A page with a metric, a table (UI version 3), a form sent by Done today, a confirmed Skip today, a detail page that
// pops, and a link.
const runPageView = `{"fallback":"Morning run","sections":[{"key":"streak","items":[
	{"type":"metric","key":"streak","label":"Streak","value":"12 days"},
	{"type":"table","key":"week","columns":[{"title":"Day"}],"rows":[["Mon"]]},
	{"type":"field","key":"minutes","name":"minutes","label":"Minutes","kind":"number"},
	{"type":"button","key":"done","title":"Done today","action":{"id":"done","reply":"Done today","submit":true}},
	{"type":"button","key":"skip","title":"Skip today","action":{"id":"skip","reply":"Skip today","confirm":"Skip today?"}},
	{"type":"button","key":"history","title":"History","action":{"id":"history","push":{"page":"history"}}},
	{"type":"button","key":"guide","title":"Guide","action":{"id":"guide","open":"https://example.com/guide"}}]}],
	"pages":{"history":{"fallback":"History","sections":[{"key":"h","items":[{"type":"text","key":"h1","text":"Last week"},
	{"type":"button","key":"back","title":"Back","action":{"id":"back","pop":true}}]}]}}}`

// keptPage is a page of conversation conv-1 on server (owner "main": the main conversation's) titled title, drafted at
// at, kept now (pinned when pin).
func keptPage(t *testing.T, database *db.DB, title, owner string, at time.Time, pin bool) *db.AssistantPageRow {
	t.Helper()
	ctx := context.Background()
	id := db.NewAssistantPageID()
	p := db.NewAssistantPage{ID: id, Title: title, Icon: "heart", OwnerKind: db.AssistantPageOwnerConversation, OwnerMachine: "server", OwnerRef: owner,
		CreatedMachine: "server", CreatedSession: "conv-1", OfferView: "view-" + id, View: json.RawMessage(runPageView), At: at}
	if owner == "main" {
		p.OwnerKind, p.OwnerMachine, p.OwnerRef = db.AssistantPageOwnerMain, "", ""
	}
	if _, err := database.CreateAssistantPage(ctx, p); err != nil {
		t.Fatal(err)
	}
	row, _, err := database.KeepAssistantPage(ctx, db.AssistantPageKeep{OfferView: "view-" + id, Device: "phone", Pin: pin, At: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// keptWatchPage is the root's keptWatchPage (pages_watch_ui_test.go): a watch page of the main conversation, kept.
func keptWatchPage(t *testing.T, database *db.DB, title, icon string, watchJSON string, viewJSON string, onOverview, alertOn bool, at time.Time) *db.AssistantPageRow {
	t.Helper()
	ctx := context.Background()
	id := db.NewAssistantPageID()
	var view json.RawMessage
	if viewJSON != "" {
		view = json.RawMessage(viewJSON)
	}
	if _, err := database.CreateAssistantPage(ctx, db.NewAssistantPage{
		ID:             id,
		Title:          title,
		Icon:           icon,
		OwnerKind:      db.AssistantPageOwnerMain,
		CreatedMachine: "server",
		CreatedSession: "main-1",
		OfferView:      "view-" + id,
		View:           view,
		Watch:          json.RawMessage(watchJSON),
		At:             at,
	}); err != nil {
		t.Fatal(err)
	}
	row, _, err := database.KeepAssistantPage(ctx, db.AssistantPageKeep{
		OfferView:  "view-" + id,
		Device:     "phone",
		AlertOn:    alertOn,
		OnOverview: onOverview,
		At:         at,
	})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

// pagesUI asks the pages for ui as the phone does, at UI version 10 unless the request says.
func pagesUI(t *testing.T, s *Component, ui string, in wire.UIRequest) (extension.ActionResult, error) {
	t.Helper()
	if in.Context == nil {
		in.Context = &wire.UIContext{UIVersion: 10}
	}
	return s.PageUI(context.Background(), i18n.En, ui, in, "phone")
}

func mustPage(t *testing.T, s *Component, ui string, in wire.UIRequest) extension.ActionResult {
	t.Helper()
	res, err := pagesUI(t, s, ui, in)
	if err != nil {
		t.Fatalf("%s %+v: %v", ui, in, err)
	}
	return res
}

// pageItem is the component keyed key in v ({} when it has none).
func pageItem(v *wire.View, key string) wire.Component {
	for _, s := range v.Sections {
		for _, e := range s.Items {
			if e.Key == key {
				return e
			}
		}
	}
	return wire.Component{}
}

func pageSection(v *wire.View, key string) (wire.Section, bool) {
	for _, s := range v.Sections {
		if s.Key == key {
			return s, true
		}
	}
	return wire.Section{}, false
}

func pagesRefused(err error, status int) bool {
	var pe *extmgr.PagesError
	return errors.As(err, &pe) && pe.Status == status
}

// viewEventsWaiting counts the card notifications waiting to be coalesced (views.go): what the root's test read
// through the ViewEventsWaiting hook.
func viewEventsWaiting(c *Component) int {
	c.viewEvents.mu.Lock()
	defer c.viewEvents.mu.Unlock()
	return len(c.viewEvents.pending)
}
