package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/feedwindow"
	"github.com/nwverse/persona/server/internal/assistant/kbsent"
	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// The knowledge base's tests run the component on a fake Host: fakeHub is the hub and the rest of the assistant as
// they see it. It is a platformtest.FakeBase for the base, with the hub's hello and the apps' answers the tests set
// under mu, the saved settings the knowledge base reads, and a mux for the routes it registers. The names follow the
// root package's fixtures (fake_test.go) the tests were written against.

// appAnswer answers one app method's params.
type appAnswer func(params json.RawMessage) (any, error)

// appCall is one call an app got.
type appCall struct {
	app, method string
	params      json.RawMessage
}

type fakeHub struct {
	*platformtest.FakeBase
	mu           sync.Mutex
	hello        assistantwire.Hello
	apps         map[string]appAnswer
	appCalls     []appCall
	zone         *time.Location // the saved settings' time zone (Local when none is saved)
	ownerAliases []string
	logf         func(string, ...any)
	mux          *http.ServeMux
	disconnected bool

	// What the rest of the assistant answers, as a test sets it (the root's knowledge_wire.go asks the Service).
	modules  moduleswitch.Set                                                   // the modules row (ModuleSwitch); none off unless set
	grants   map[string]DocGrant                                                // ExtensionGrant by extension; none: nil, every sensitive document hidden
	openWork []string                                                           // OpenTodoProjects: the projects unfinished to-dos are filed under
	workErr  error                                                              // OpenTodoProjects fails with it (the to-dos cannot be read)
	daySent  func(assistantwire.KBDayParams) (assistantwire.KBDayResult, error) // DaySent; nil: no recording module
	// sentMarks: DaySent is the root's own (rootDayHub), the day with the owner's sends marked from the store's ledger.
	sentMarks bool
	// topicsOn is what TopicsNow answers (the topics are off unless a test turns them on).
	topicsOn bool
	// ownerLang is what OwnerLanguage answers once a test sets it (setOwnerLanguage); until then the hub's default.
	ownerLang    i18n.Lang
	ownerLangSet bool
}

var _ Host = (*fakeHub)(nil)

// newFakeHub is a hub with no knowledge base settings yet (newKBService gives it the defaults).
func newFakeHub() *fakeHub {
	return &fakeHub{FakeBase: &platformtest.FakeBase{}, apps: map[string]appAnswer{}, mux: http.NewServeMux()}
}

// withMachine gives the hub's assistant a machine of its own, as the root's fake does.
func (f *fakeHub) withMachine() *fakeHub {
	f.hello.Assistant.MachineID = "server"
	return f
}

func (f *fakeHub) Hello(context.Context) assistantwire.Hello {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hello
}

func (f *fakeHub) Lang(ctx context.Context) i18n.Lang {
	return i18n.Lang(f.Hello(ctx).Locale).Or(i18n.Default)
}

// answerApp has the hub answer app's method with answer.
func (f *fakeHub) answerApp(app, method string, answer appAnswer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.apps[app+" "+method] = answer
}

// appParams are the params of each call to app's method, in order.
func (f *fakeHub) appParams(app, method string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, c := range f.appCalls {
		if c.app == app && c.method == method {
			var m map[string]any
			_ = json.Unmarshal(c.params, &m)
			out = append(out, m)
		}
	}
	return out
}

// AppCall answers through answerApp, as the root's appCall carries it: the params and the answer through JSON.
func (f *fakeHub) AppCall(ctx context.Context, app, method string, params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	f.mu.Lock()
	answer := f.apps[app+" "+method]
	if answer != nil {
		f.appCalls = append(f.appCalls, appCall{app, method, raw})
	}
	f.mu.Unlock()
	if answer == nil {
		return fmt.Errorf("unexpected %s %s", app, method)
	}
	v, err := answer(raw)
	if err != nil {
		return err
	}
	res, err := json.Marshal(v)
	if err != nil || out == nil || len(res) == 0 {
		return err
	}
	return json.Unmarshal(res, out)
}

func (f *fakeHub) Logf(format string, args ...any) {
	f.mu.Lock()
	logf := f.logf
	f.mu.Unlock()
	if logf != nil {
		logf(format, args...)
		return
	}
	f.FakeBase.Logf(format, args...)
}

// ServeHTTP serves the routes the component registered.
func (f *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) { f.mux.ServeHTTP(w, r) }

func (f *fakeHub) HandleFallback(pattern string, fn http.HandlerFunc) { f.mux.HandleFunc(pattern, fn) }

// The ports a test registry takes (kernel/seam), so the component registers its routes the way the assistant's
// kernel installs them: the fake serves them on its own mux, and a defect a route raises fails the test.
func (f *fakeHub) Install(r seam.Route) { r.Accept(f) }
func (f *fakeHub) VisitRoute(pattern string, serve http.HandlerFunc) {
	f.mux.HandleFunc(pattern, serve)
}
func (f *fakeHub) Write(w http.ResponseWriter, _, bad error) { f.BodyError(w, nil, bad) }
func (f *fakeHub) Report(r *http.Request, d defect.Defect) {
	f.Logf("knowledge: defect on %s: %v", r.Pattern, d)
}

// Full is the root's fullRole: no role, or the full one.
func (f *fakeHub) Full(r *http.Request) bool {
	role := r.Header.Get(assistantwire.RoleHeader)
	return role == "" || role == "full"
}

func (f *fakeHub) BodyError(w http.ResponseWriter, _, bad error) {
	http.Error(w, bad.Error(), http.StatusBadRequest)
}

func (f *fakeHub) Connected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.disconnected
}

// EventPublisher: the fake hub has none (kbEventTestHub, in kb_events_test.go, has one).
func (f *fakeHub) EventPublisher() EventPublisher { return nil }

func (f *fakeHub) Owner(ctx context.Context) string { return f.Hello(ctx).Owner }

func (f *fakeHub) OwnerLanguage() i18n.Lang {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ownerLangSet {
		return f.ownerLang
	}
	return i18n.Default
}

// setOwnerLanguage has OwnerLanguage answer l from now on, "" (no language) included.
func (f *fakeHub) setOwnerLanguage(l i18n.Lang) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ownerLang, f.ownerLangSet = l, true
}

// SavedZone and SavedOwnerAliases cannot be read while the database is down (a kbStore that is), as the root reads
// the saved settings from it.
func (f *fakeHub) SavedZone(context.Context) (*time.Location, bool) {
	if f.settingsDown() {
		return nil, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.zone == nil {
		return time.Local, true
	}
	return f.zone, true
}

func (f *fakeHub) SavedOwnerAliases(context.Context) ([]string, bool) {
	if f.settingsDown() {
		return nil, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ownerAliases, true
}

// setZone saves tz as the user's time zone.
func (f *fakeHub) setZone(t testing.TB, tz string) {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.zone = loc
	f.mu.Unlock()
}

// setLogf has the hub log through logf.
func (f *fakeHub) setLogf(logf func(string, ...any)) {
	f.mu.Lock()
	f.logf = logf
	f.mu.Unlock()
}

// setOwnerAliases saves the owner's aliases.
func (f *fakeHub) setOwnerAliases(aliases ...string) {
	f.mu.Lock()
	f.ownerAliases = aliases
	f.mu.Unlock()
}

func (f *fakeHub) TopicsNow() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.topicsOn
}

// setTopics turns the topics on or off, as the assistant's setting does.
func (f *fakeHub) setTopics(on bool) {
	f.mu.Lock()
	f.topicsOn = on
	f.mu.Unlock()
}
func (f *fakeHub) ModuleSwitch() moduleswitch.Set {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.modules
}
func (f *fakeHub) PurposeModel(string) *ai.Client { return ai.New(ai.Config{}) } // none configured

func (f *fakeHub) ExtensionGrant(_ context.Context, ext string) DocGrant {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.grants[ext]
}

func (f *fakeHub) OpenTodoProjects(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.openWork), f.workErr
}

func (f *fakeHub) InboxOfKBChat(context.Context, *kb.Chat) []ChatInboxItem { return nil }

func (f *fakeHub) AttendResume(*kb.Engine) {}
func (f *fakeHub) DaySent(ctx context.Context, e *kb.Engine, p assistantwire.KBDayParams) (assistantwire.KBDayResult, error) {
	f.mu.Lock()
	daySent, sentMarks := f.daySent, f.sentMarks
	f.mu.Unlock()
	if sentMarks {
		return kbsent.Day(ctx, f.Store(), feedwindow.DayStart, e, p)
	}
	if daySent == nil {
		return assistantwire.KBDayResult{}, errors.New("no recording module")
	}
	return daySent(p)
}
func (f *fakeHub) EveningClock() (int, int)                                             { return 21, 0 }
func (f *fakeHub) FinalPasses(context.Context)                                          {}
func (f *fakeHub) HubSweep(*kb.Engine)                                                  {}
func (f *fakeHub) MeetingRoomsSweep(context.Context, *kb.Engine)                        {}
func (f *fakeHub) MinutesDaysNow() int                                                  { return 0 }
func (f *fakeHub) RecordingAudioDaysNow() int                                           { return 0 }
func (f *fakeHub) RecordingHook(*kb.Engine)                                             {}
func (f *fakeHub) RecordingOn() bool                                                    { return false }
func (f *fakeHub) RecordingRoutes(func(http.ResponseWriter, *http.Request) *kb.Engine)  {}
func (f *fakeHub) RecordingTextDaysNow() int                                            { return 0 }
func (f *fakeHub) RecordingWait(time.Duration)                                          {}
func (f *fakeHub) TranscriptionReadyCached() bool                                       { return false }
func (f *fakeHub) TaskLessonRoutes(func(http.ResponseWriter, *http.Request) *kb.Engine) {}

// HistoryNotice pushes the notice through the fake base (Pushes), as the root pushes it with the import's card.
func (f *fakeHub) HistoryNotice(ctx context.Context, title, body string) {
	f.Push(ctx, assistantwire.Notification{Subtitle: "Persona", Title: title, Body: body})
}

func (f *fakeHub) OutageNotice(ctx context.Context, id, title, body string) error {
	f.Push(ctx, assistantwire.Notification{ID: id, Title: title, Body: body})
	return nil
}

// settingsDown: the saved settings cannot be read, the database (a kbStore) being down.
func (f *fakeHub) settingsDown() bool {
	k, ok := f.Store().(*kbStore)
	if !ok {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.down
}

// setDown has the database go down or come back.
func (k *kbStore) setDown(down bool) {
	k.mu.Lock()
	k.down = down
	k.mu.Unlock()
}

// docGrant is an extension's grant (Host.ExtensionGrant): owner sees every document; categories are the sensitive
// categories a third party was granted (the root's extensionGrantOf, by the extension's trust).
type docGrant struct {
	owner      bool
	categories []string
}

func (g docGrant) Hides(sensitive bool, category string) bool {
	return DocSensitive(sensitive, category) && !g.owner && (category == "" || !slices.Contains(g.categories, category))
}

// stubUI is the knowledge-history module's layer present, answering nothing: the handlers that only ask whether the
// module is there.
type stubUI struct{ knowledgeuihost.Layer }

// runRound does what a round of the loop starts, every lane once, one after another on this goroutine (the loop runs
// each in its own).
func runRound(ctx context.Context, c *Component, e *kb.Engine) {
	lanes := c.LaneSet(&Rounds{})
	if !c.kbPrepare(ctx, e) {
		return
	}
	for _, l := range lanes.lanes {
		c.RunLane(ctx, e, l)
	}
}

// testLogf logs to t until the test ends: a goroutine logging later must not fail it.
func testLogf(t testing.TB) func(string, ...any) {
	var mu sync.Mutex
	done := false
	t.Cleanup(func() {
		mu.Lock()
		done = true
		mu.Unlock()
	})
	return func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		if !done {
			t.Logf(format, args...)
		}
	}
}

// kbStore is an in-memory store with the knowledge base's index, whose settings can stop being readable (the
// database down).
type kbStore struct {
	*platformtest.MemStore
	mu      sync.Mutex
	rows    map[string]string // "kind/id" → name
	down    bool
	reads   int // Setting calls
	deleted []string
}

func newKBStore() *kbStore {
	return &kbStore{MemStore: &platformtest.MemStore{}, rows: map[string]string{}}
}

func (k *kbStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	k.mu.Lock()
	down := k.down
	k.reads++
	k.mu.Unlock()
	if down {
		return false, errors.New("database down")
	}
	return k.MemStore.Setting(ctx, key, out)
}

func (k *kbStore) PutKBEntity(_ context.Context, kind, id, name, _ string, _ int, _ []string, _ string, _ time.Time) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.rows[kind+"/"+id] = name
	return nil
}

func (k *kbStore) DeleteKBEntities(_ context.Context, kind string, ids []string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, id := range ids {
		delete(k.rows, kind+"/"+id)
		k.deleted = append(k.deleted, kind+"/"+id)
	}
	return nil
}

// newComponent is the knowledge base on h, kept as o says, with st as its database (nil: a MemStore) and its routes
// registered: what the root's New does with it.
func newComponent(t *testing.T, h interface {
	Host
	fake() *fakeHub
}, st platform.Store, o Options) *Component {
	t.Helper()
	f := h.fake()
	if st == nil {
		st = &platformtest.MemStore{}
	}
	f.SetStore(st)
	f.mu.Lock()
	if f.hello.KB == nil {
		f.hello.KB = &assistantwire.KBSettings{}
	}
	if f.logf == nil {
		f.logf = testLogf(t)
	}
	f.mu.Unlock()
	c := New(h, o)
	reg := seam.NewRegistry(f, f, f, f)
	reg.Register(NewModule(c)) // the routes, as the assistant registers them (module.go)
	reg.Seal()
	t.Cleanup(c.End)
	return c
}

func (f *fakeHub) fake() *fakeHub { return f }

// rootDayHub is a hub whose DaySent is what the root's is (knowledge_wire.go's knowledgeHost.DaySent): kbsent.Day
// over the assistant's store, with the day starting as the root's dayStart has it (feedwindow.DayStart).
func rootDayHub() *fakeHub {
	f := newFakeHub()
	f.sentMarks = true
	return f
}

// newKBService is the knowledge base in a directory of its own, on as the hub says (its hello's kb section, the
// defaults unless the test set one).
func newKBService(t *testing.T, f *fakeHub) *Component {
	t.Helper()
	return newComponent(t, f, nil, Options{Dir: t.TempDir()})
}

// kbServiceOn is the knowledge base on f kept in dir, with st as its database; logf nil logs to t.
func kbServiceOn(t *testing.T, f *fakeHub, st platform.Store, dir string, logf func(string, ...any)) *Component {
	t.Helper()
	if logf != nil {
		f.logf = logf
	}
	return newComponent(t, f, st, Options{Dir: dir})
}

// kbEng is c's knowledge base, open now.
func kbEng(t *testing.T, c *Component) *kb.Engine {
	t.Helper()
	e, err := c.Get(context.Background())
	if err != nil {
		t.Fatalf("the knowledge base did not open: %v", err)
	}
	return e
}

// serveHTTP serves r through the routes c registered on its fake host.
func serveHTTP(c *Component, w http.ResponseWriter, r *http.Request) {
	c.host.(interface {
		ServeHTTP(http.ResponseWriter, *http.Request)
	}).ServeHTTP(w, r)
}
