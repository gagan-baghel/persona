package views

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The root's test helpers the moved tests use (#23800). The root keeps its own copies for its integration tests.

// fakeHub is the views' Host in their tests: the platform's base is a platformtest.FakeBase, and the rest of the
// Host is nil, so a test that reaches past the base panics (it needs the root, and stays there).
type fakeHub struct {
	Host
	base *platformtest.FakeBase
}

func newFakeHub() *fakeHub { return &fakeHub{base: &platformtest.FakeBase{}} }

// withMachine adds the assistant's machine "server" (no sessions yet).
func (f *fakeHub) withMachine() *fakeHub {
	f.base.SetSessions("server")
	f.base.SetHello(assistantwire.Hello{Assistant: assistantwire.Placement{MachineID: "server"}})
	return f
}

func (f *fakeHub) Lang(ctx context.Context) i18n.Lang          { return f.base.Lang(ctx) }
func (f *fakeHub) Location(ctx context.Context) *time.Location { return f.base.Location(ctx) }
func (f *fakeHub) Hello(ctx context.Context) assistantwire.Hello {
	return f.base.Hello(ctx)
}
func (f *fakeHub) Call(ctx context.Context, device, method string, params, out any) error {
	return f.base.Call(ctx, device, method, params, out)
}
func (f *fakeHub) AppCall(ctx context.Context, app, method string, params, out any) error {
	return f.base.AppCall(ctx, app, method, params, out)
}
func (f *fakeHub) Session(ctx context.Context, machine, id string) (proto.Session, bool) {
	return f.base.Session(ctx, machine, id)
}
func (f *fakeHub) Sessions(ctx context.Context, machine string) ([]proto.Session, error) {
	return f.base.Sessions(ctx, machine)
}
func (f *fakeHub) Device(ctx context.Context, id string) (assistantwire.Device, bool) {
	return f.base.Device(ctx, id)
}
func (f *fakeHub) DeviceList(ctx context.Context) []assistantwire.Device {
	return f.base.DeviceList(ctx)
}
func (f *fakeHub) Publish(ctx context.Context)                  { f.base.Publish(ctx) }
func (f *fakeHub) Event(ctx context.Context, ev map[string]any) { f.base.Event(ctx, ev) }
func (f *fakeHub) Push(ctx context.Context, n assistantwire.Notification) {
	f.base.Push(ctx, n)
}
func (f *fakeHub) RunCtx() context.Context            { return f.base.RunCtx() }
func (f *fakeHub) Logf(format string, args ...any)    { f.base.Logf(format, args...) }
func (f *fakeHub) WebBase(ctx context.Context) string { return f.base.WebBase(ctx) }

// newComponent is the views on f, with st as the database (nil: a MemStore): what the root's newServiceOn builds them
// on. The store is the component's own, as it is each Service's, so several may share f.
func newComponent(t testing.TB, f *fakeHub, st platform.Store) *Component {
	t.Helper()
	if st == nil {
		st = &platformtest.MemStore{}
	}
	return New(onStore{fakeHub: f, store: st})
}

// onStore is f with its own database.
type onStore struct {
	*fakeHub
	store platform.Store
}

func (h onStore) Store() platform.Store { return h.store }

// fakeViewsStore keeps the cards in memory (the root's testkit_cards_views_test.go).
type fakeViewsStore struct {
	platformtest.MemStore
	lock  sync.Mutex
	views map[string]db.AssistantViewRow
}

func (f *fakeViewsStore) CreateAssistantView(_ context.Context, v db.AssistantViewRow, _ db.FeedRow) error {
	f.lock.Lock()
	defer f.lock.Unlock()
	if f.views == nil {
		f.views = map[string]db.AssistantViewRow{}
	}
	f.views[v.ID] = v
	return nil
}

func (f *fakeViewsStore) AssistantView(_ context.Context, c, id string) (*db.AssistantViewRow, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	v, ok := f.views[id]
	if !ok || v.Conversation != c {
		return nil, db.ErrAssistantViewNotFound
	}
	return &v, nil
}

func (f *fakeViewsStore) AssistantViews(_ context.Context, c string) ([]db.AssistantViewRow, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	out := []db.AssistantViewRow{}
	for _, v := range f.views {
		if v.Conversation == c {
			out = append(out, v)
		}
	}
	return out, nil
}

func (f *fakeViewsStore) UpdateAssistantView(_ context.Context, c, id string, expected int64, raw json.RawMessage, at time.Time) (*db.AssistantViewRow, error) {
	f.lock.Lock()
	defer f.lock.Unlock()
	v, ok := f.views[id]
	if !ok || v.Conversation != c {
		return nil, db.ErrAssistantViewNotFound
	}
	if v.Version != expected {
		return nil, db.ErrAssistantViewVersion
	}
	v.View = raw
	v.Version++
	v.UpdatedAt = at
	f.views[id] = v
	return &v, nil
}

var _ ViewStore = (*fakeViewsStore)(nil)

// stubTimelineChatModel answers the importance judge's calls with fn (the root's timeline_importance_test.go).
type stubTimelineChatModel struct {
	mu       sync.Mutex
	requests []ai.Request
	fn       func(call int, req ai.Request) (ai.Reply, error)
}

func (m *stubTimelineChatModel) Chat(_ context.Context, req ai.Request) (ai.Reply, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	call := len(m.requests)
	fn := m.fn
	m.mu.Unlock()
	return fn(call, req)
}

// The watch fixture spec/fixtures/dashboards/watch.json (the root's pages_watch_ui_test.go).

type watchFixture struct {
	Now   string             `json:"now"`
	TZ    string             `json:"tz"`
	Draws []watchDrawFixture `json:"draws"`
}

type watchDrawFixture struct {
	Name      string                `json:"name"`
	Watch     json.RawMessage       `json:"watch"`
	Readings  []watchReadingFixture `json:"readings"`
	Tripped   bool                  `json:"tripped"`
	Section   map[string]any        `json:"section"`
	GlanceRow map[string]any        `json:"glance_row"`
}

type watchReadingFixture struct {
	Value  *float64   `json:"value,omitempty"`
	Status string     `json:"status,omitempty"`
	Text   string     `json:"text,omitempty"`
	Rows   [][]string `json:"rows,omitempty"`
	At     string     `json:"at"`
}

func loadWatchFixture(t *testing.T) watchFixture {
	t.Helper()
	p := filepath.Join("..", "..", "..", "..", "spec", "fixtures", "dashboards", "watch.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read %s: %v", p, err)
	}
	var f watchFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("parse %s: %v", p, err)
	}
	return f
}
