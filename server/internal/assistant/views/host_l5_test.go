package views

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The Hosts and the copies of the root's test helpers that the views' inline-card, card-store, card-tool and Dashboard
// tests use (views_inline_host, views_store, views and pages, moved from the root package's files of those names for
// #7891). Each Host answers as the root's viewsHost does for the Service the root's test built; the rest of the Host
// is nil, so a method none of these tests needs panics instead of answering a guess. The root keeps its own copies for
// the tests that stay. The copies keep the root's names, so the moved tests read as they did; the hubs, Hosts and
// constructors new here carry the L5 suffix.

// nodeHubL5 is the root's fakeHub for these tests: the views' fakeHub (the assistant's machine "server"), whose
// machines' nodes answer as the root fake's DeviceCall does.
type nodeHubL5 struct {
	*fakeHub
	mu    sync.Mutex
	nodes map[string]nodeAnswer
	items []proto.Item
}

// nodeAnswer answers a node call on machine with params, as the root's nodeAnswer does.
type nodeAnswer func(machine string, params json.RawMessage) (any, error)

// newNodeHubL5 is the root's newFakeHub().withMachine().
func newNodeHubL5() *nodeHubL5 {
	f := &nodeHubL5{fakeHub: newFakeHub().withMachine()}
	f.base.HandleCalls(f.call)
	return f
}

// setSessions sets machine's sessions, as the root fake's setSessions does.
func (f *nodeHubL5) setSessions(machine string, list ...proto.Session) {
	f.base.SetSessions(machine, list...)
}

// setItems sets what session.items answers, as the root fake's setItems does.
func (f *nodeHubL5) setItems(items ...proto.Item) {
	f.mu.Lock()
	f.items = items
	f.mu.Unlock()
}

// answerNode has the machines' nodes answer method with answer, as the root fake's answerNode does.
func (f *nodeHubL5) answerNode(method string, answer nodeAnswer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.nodes == nil {
		f.nodes = map[string]nodeAnswer{}
	}
	f.nodes[method] = answer
}

// call is the root fake's DeviceCall for the calls the views make here: a machine it does not list is no device; a
// method answerNode set answers itself; session.get is the listed session; session.items is what setItems set (these
// tests page nothing and send nothing, so the root's pages and sent items are none); any other method answers {}.
func (f *nodeHubL5) call(ctx context.Context, machine, method string, params any) (any, error) {
	list, err := f.base.Sessions(ctx, machine)
	if err != nil {
		return nil, fmt.Errorf("%w %q", assistantwire.ErrNoDevice, machine)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	answer, items := f.nodes[method], f.items
	f.mu.Unlock()
	if answer != nil {
		return answer(machine, raw)
	}
	var a map[string]any
	_ = json.Unmarshal(raw, &a)
	switch method {
	case assistantwire.DeviceSessionGet:
		for _, s := range list {
			if s.SessionID == a["session_id"] {
				return map[string]any{"session": s, "ok": true}, nil
			}
		}
		return map[string]any{"ok": false}, nil
	case assistantwire.DeviceSessionItems:
		return map[string]any{"items": items}, nil
	}
	return map[string]any{}, nil
}

// nodeHostL5 is the root's newServiceOn Service for these tests: the views on f with store as their database.
type nodeHostL5 struct {
	*nodeHubL5
	store platform.Store
}

// newNodeComponentL5 is the root's newServiceOn(t, f, st): the views on f with st as their database (the root wraps a
// *db.DB in repositorystore.New, so a test that hands it one passes that).
func newNodeComponentL5(t testing.TB, f *nodeHubL5, st platform.Store) *Component {
	t.Helper()
	return New(&nodeHostL5{nodeHubL5: f, store: st})
}

func (h *nodeHostL5) Store() platform.Store { return h.store }

// ConversationAvailable is the root's conversationAvailable: nil, as no conversation here is deleted or a web bundle
// review's.
func (h *nodeHostL5) ConversationAvailable(context.Context, string, string) error { return nil }

// ConversationEvent is the root's conversationEvent: ev told to the apps as JSON (no conversation here is deleted).
func (h *nodeHostL5) ConversationEvent(ctx context.Context, _ string, ev any) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		h.base.Event(ctx, m)
	}
}

// BroadcastFeedItem is the root's broadcastFeedItem: item told to the apps as a feed change (no conversation here is
// deleted).
func (h *nodeHostL5) BroadcastFeedItem(ctx context.Context, conversation string, item assistantwire.FeedItem) {
	h.ConversationEvent(ctx, conversation, assistantwire.FeedEvent{
		Conversation: conversation,
		Item:         item,
		Type:         assistantwire.FeedItemChanged,
	})
}

// inlineFullHub is the root's inlineFullHub: the node answers session.item with full.
type inlineFullHub struct {
	*nodeHostL5
	full proto.Item
}

func (h inlineFullHub) Call(ctx context.Context, device, method string, params, out any) error {
	if method == "session.item" {
		raw, err := json.Marshal(h.full)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, out)
	}
	return h.nodeHostL5.Call(ctx, device, method, params, out)
}

// recordingInlineHub is the root's recordingInlineHub, as far as these tests read it: the assistant_view_block events
// the views told the apps.
type recordingInlineHub struct {
	*nodeHubL5
}

type inlineViewBroadcast struct {
	Conversation string `json:"conversation"`
	Key          string `json:"key"`
}

func (h *recordingInlineHub) viewBlocks() []inlineViewBroadcast {
	var out []inlineViewBroadcast
	for _, ev := range h.base.Events() {
		if ev["type"] != "assistant_view_block" {
			continue
		}
		raw, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		var b inlineViewBroadcast
		if json.Unmarshal(raw, &b) == nil {
			out = append(out, b)
		}
	}
	return out
}

// memViewError is the root's memViewError (testkit_cards_views_test.go).
type memViewError struct {
	errors    []string
	reported  bool
	createdAt time.Time
}

// memInlineViewStore is the root's memInlineViewStore (testkit_cards_views_test.go) on a MemStore, as the root's is on
// its memStore; the root's adds no store method the views look for.
type memInlineViewStore struct {
	*platformtest.MemStore
	vmu                  sync.Mutex
	blocks               map[string]map[string]db.AssistantViewBlockRow
	viewErrs             map[[3]string]*memViewError
	passMarks            map[[2]string]time.Time
	failRegisterKey      string
	registrationAttempts []string
	errorWrites          int
}

var _ InlineViewStore = (*memInlineViewStore)(nil)

func newMemInlineViewStore() *memInlineViewStore {
	return &memInlineViewStore{
		MemStore:  &platformtest.MemStore{},
		blocks:    map[string]map[string]db.AssistantViewBlockRow{},
		viewErrs:  map[[3]string]*memViewError{},
		passMarks: map[[2]string]time.Time{},
	}
}

func (m *memInlineViewStore) RegisterAssistantViewBlock(_ context.Context, row db.AssistantViewBlockRow) (bool, error) {
	m.vmu.Lock()
	defer m.vmu.Unlock()
	m.registrationAttempts = append(m.registrationAttempts, row.Key)
	if m.failRegisterKey != "" && row.Key == m.failRegisterKey {
		m.failRegisterKey = ""
		return false, errors.New("transient block store failure")
	}
	conv := m.blocks[row.Conversation]
	if conv == nil {
		conv = map[string]db.AssistantViewBlockRow{}
		m.blocks[row.Conversation] = conv
	}
	if _, exists := conv[row.Key]; exists {
		return false, nil
	}
	conv[row.Key] = row
	return true, nil
}

func (m *memInlineViewStore) AssistantViewBlockKeys(_ context.Context, conversation string) ([]string, error) {
	m.vmu.Lock()
	defer m.vmu.Unlock()
	conv := m.blocks[conversation]
	out := make([]string, 0, len(conv))
	for k := range conv {
		out = append(out, k)
	}
	slices.Sort(out)
	return out, nil
}

func (m *memInlineViewStore) RecordAssistantViewErrors(_ context.Context, conversation, machine, item string, problems []string, at time.Time) error {
	if conversation == "" || machine == "" || item == "" {
		return nil
	}
	m.vmu.Lock()
	defer m.vmu.Unlock()
	m.errorWrites++
	scope := [2]string{conversation, machine}
	if len(problems) == 0 {
		if at.IsZero() {
			if row := m.viewErrs[[3]string{conversation, machine, item}]; row != nil {
				row.reported = true
			}
			return nil
		}
		if cur := m.passMarks[scope]; at.After(cur) {
			m.passMarks[scope] = at
		}
		for k, row := range m.viewErrs {
			if k[0] == conversation && k[1] == machine && !row.reported && (k[2] == item || row.createdAt.Before(at)) {
				row.reported = true
			}
		}
		return nil
	}
	passed := m.passMarks[scope]
	if passed.IsZero() {
		passed = time.Unix(0, 0).UTC()
	}
	redone := !at.IsZero() && !at.After(passed)
	key := [3]string{conversation, machine, item}
	if existing := m.viewErrs[key]; existing != nil {
		if slices.Equal(existing.errors, problems) {
			return nil
		}
		existing.errors = slices.Clone(problems)
		existing.reported = redone
		return nil
	}
	m.viewErrs[key] = &memViewError{errors: slices.Clone(problems), reported: redone, createdAt: at}
	return nil
}

func (m *memInlineViewStore) pendingViewErrorItems(conversation, machine string) []string {
	m.vmu.Lock()
	defer m.vmu.Unlock()
	var out []string
	for k, row := range m.viewErrs {
		if k[0] == conversation && k[1] == machine && !row.reported {
			out = append(out, k[2])
		}
	}
	slices.Sort(out)
	return out
}

// runtimePageTurns is the root's runtimePageTurns (views_inline_test.go): runtime-sdk/lib/items.js page() and
// node/agypane.go, every user text or image item (including background task wakes, reminders and relays) a turn,
// capped at 10 turns.
func runtimePageTurns(items []proto.Item, turns int) []proto.Item {
	if turns <= 0 {
		return slices.Clone(items)
	}
	want := min(turns, 10)
	seen := 0
	start := 0
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Role == "user" && (it.Kind == proto.KindText || it.Kind == proto.KindImage) &&
			!(i > 0 && items[i-1].Role == "user" && items[i-1].Seq == it.Seq) {
			seen++
			if seen == want {
				start = i
				break
			}
		}
	}
	return slices.Clone(items[start:])
}

// antigravityInlineCard is the root's (views_inline_test.go).
const antigravityInlineCard = "```persona-view\n" +
	`{"fallback":"Choose","sections":[{"items":[{"type":"row","title":"Use option A","action":{"id":"choose-a","reply":"Use option A"}}]}]}` + "\n```"

// newViewService is the root's newViewService (views_test.go): the views on the in-memory card store, with
// conversations conversation-a and conversation-b and the ordinary session "ordinary" on server.
func newViewService(t *testing.T) (*Component, *nodeHubL5, *fakeViewsStore) {
	t.Helper()
	f := newNodeHubL5()
	f.setSessions("server", proto.Session{SessionID: "conversation-a", Assistant: true}, proto.Session{SessionID: "conversation-b", Assistant: true}, proto.Session{SessionID: "ordinary", Assistant: false})
	st := &fakeViewsStore{}
	s := newNodeComponentL5(t, f, st)
	return s, f, st
}

// viewMemoConversations counts the conversations whose cards the feed snapshot's memo holds (views.go), as the
// ViewMemoConversations hook the root's test read did.
func viewMemoConversations(c *Component) int {
	c.viewMemo.mu.Lock()
	defer c.viewMemo.mu.Unlock()
	return len(c.viewMemo.index)
}

// The Dashboard tests' Host: host_t5_test.go's pagesHost, which the Dashboard tests moved before these use, with what
// these two reach of the root's pagesTestService Service beyond it (each with the L5 suffix).

// pagesHostL5 is pagesHost with the main conversation, the time zone, a tap's send path and the extra logger.
type pagesHostL5 struct {
	*pagesHost
	also func(string, ...any)
}

// pagesTestServiceL5 is the root's pagesTestService(t, also...): pagesTestService's database and settings, the views
// on pagesHostL5, and also, when given, getting every line logged too.
func pagesTestServiceL5(t *testing.T, also ...func(string, ...any)) (*Component, *pagesHostL5, *db.DB) {
	t.Helper()
	_, base, database := pagesTestService(t)
	h := &pagesHostL5{pagesHost: base}
	if len(also) > 0 {
		h.also = also[0]
	}
	return New(h), h, database
}

// setSettingsL5 is setSettings for a component on pagesHostL5.
func setSettingsL5(t testing.TB, s *Component, fn func(*pagesSettings)) {
	t.Helper()
	h := s.host.(*pagesHostL5).pagesHost
	h.mu.Lock()
	defer h.mu.Unlock()
	fn(&h.set)
}

// Logf is the root's logger with pagesTestService's extra one: every line goes to both.
func (h *pagesHostL5) Logf(format string, args ...any) {
	h.pagesHost.Logf(format, args...)
	if h.also != nil {
		h.also(format, args...)
	}
}

// MainChat is the root's mainChat on the settings pagesTestService saves, which no test here changes: the main
// conversation main-1 on "server".
func (h *pagesHostL5) MainChat(context.Context) (string, string) { return "server", "main-1" }

// ZoneName is the root's zoneName on the settings pagesTestService saves: UTC.
func (h *pagesHostL5) ZoneName(context.Context) string { return "UTC" }

// CanonicalMachine keeps the supplied ID when there is no device layer.
func (h *pagesHostL5) CanonicalMachine(machine string) string { return machine }

// The rest of a tap's delivery (pages_actions.go's PageTapParams and sendPageTap) is the root's send path:
// sendModel, which adds the conversation's model fields to the parameters, UserSpoke and
// detachPendingApprovalsOnOwnerMessage, which note the owner's message, and sendOnce, the node's session.send_once,
// which the root's fake hub answers {} for a conversation on a machine it lists. A test here reads none of the
// parameters or notes, only that the tap was sent, so these answer what the root answers for main-1 on server: no
// error.

func (h *pagesHostL5) SendModel(context.Context, string, string, map[string]any, i18n.Lang) error {
	return nil
}

func (h *pagesHostL5) UserSpoke(context.Context, assistantwire.SessionRef) {}

func (h *pagesHostL5) DetachPendingApprovalsOnOwnerMessage(string, string) {}

func (h *pagesHostL5) SendOnce(_ context.Context, machine string, _ map[string]any) error {
	if _, err := h.base.Sessions(context.Background(), machine); err != nil {
		return fmt.Errorf("%w %q", assistantwire.ErrNoDevice, machine)
	}
	return nil
}

// sent are the events of type typ the apps were told, as the root's pagesHub.sent reads its broadcasts.
func (h *pagesHostL5) sent(typ string) []map[string]any {
	var out []map[string]any
	for _, m := range h.base.Events() {
		if m["type"] == typ {
			out = append(out, m)
		}
	}
	return out
}

func pageState2(p string, v int64) string { return PageState{P: p, V: v}.Encode() }

// waitTap waits until tap id is in a state ok accepts (the root's pages_test.go).
func waitTap(t *testing.T, database *db.DB, id string, ok func(*db.AssistantPageActionRow) bool) *db.AssistantPageActionRow {
	t.Helper()
	var a *db.AssistantPageActionRow
	waitFor(t, "tap "+id, func() bool {
		var err error
		if a, err = database.AssistantPageAction(context.Background(), id); err != nil {
			t.Fatal(err)
		}
		return a != nil && ok(a)
	})
	return a
}

func lastTap(t *testing.T, database *db.DB, page string) db.AssistantPageActionRow {
	t.Helper()
	taps, err := database.AssistantPageActions(context.Background(), page, 1)
	if err != nil || len(taps) == 0 {
		t.Fatalf("%v %v", taps, err)
	}
	return taps[0]
}

// waitFor is the root's waitFor (testkit_task_test.go).
func waitFor(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); time.Since(start) < 30*time.Second; time.Sleep(min(time.Since(start)+time.Millisecond, 10*time.Millisecond)) { // sleep-ok: poll interval of a deadline loop, doubling from 1 ms to 10 ms: most conditions hold within a few ms (#26136)
		if ok() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}
