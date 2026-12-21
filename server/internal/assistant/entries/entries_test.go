package entries

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/ports"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// listCall is one read of the ledger, as the store was asked.
type listCall struct {
	p        proto.AssistantEntriesParams
	personal bool
}

// ledgerStore is the manager database's ledger on a MemStore: the entries in order, newest first, and every call it
// took, whole.
type ledgerStore struct {
	*platformtest.MemStore
	mu       sync.Mutex
	entries  []proto.AssistantEntry
	getErr   error // what AssistantEntry answers instead of the entry
	lists    []listCall
	gets     []string
	appended []proto.AssistantEntry
}

// ListAssistantEntries pages the entries after p.After, p.Limit at a time, as the database does (its cursor), personal
// ones only when personal is set.
func (s *ledgerStore) ListAssistantEntries(_ context.Context, p proto.AssistantEntriesParams, personal bool) (proto.AssistantEntriesResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lists = append(s.lists, listCall{p, personal})
	out := proto.AssistantEntriesResult{Entries: []proto.AssistantEntry{}, After: p.After}
	started := p.After == ""
	for _, e := range s.entries {
		if !started {
			started = db.EncodeAssistantEntriesCursor(e) == p.After
			continue
		}
		if e.Scope.Personal && !personal {
			continue
		}
		if len(out.Entries) == p.Limit {
			out.HasMore = true
			break
		}
		out.Entries = append(out.Entries, e)
	}
	if len(out.Entries) > 0 {
		out.After = db.EncodeAssistantEntriesCursor(out.Entries[len(out.Entries)-1])
	}
	return out, nil
}

func (s *ledgerStore) AssistantEntry(_ context.Context, id string) (proto.AssistantEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets = append(s.gets, id)
	if s.getErr != nil {
		return proto.AssistantEntry{}, s.getErr
	}
	for _, e := range s.entries {
		if string(e.ID) == id {
			return e, nil
		}
	}
	return proto.AssistantEntry{}, db.ErrEntryNotFound
}

// AppendAssistantEntry keeps e, stamped, unless an entry of its id is there already (the database's idempotent
// append answers that one).
func (s *ledgerStore) AppendAssistantEntry(_ context.Context, e proto.AssistantEntry) (proto.AssistantEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appended = append(s.appended, e)
	for _, kept := range s.entries {
		if kept.ID == e.ID {
			return kept, nil
		}
	}
	e.At = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.entries = append(s.entries, e)
	return e, nil
}

// deliveryStore is a ledger store with the memory delivery journal.
type deliveryStore struct {
	*ledgerStore
	rows  []proto.AssistantMemoryDelivery
	asked []string // "<extension> <params as JSON>"
}

func (s *deliveryStore) InsertAssistantMemoryDelivery(context.Context, string, []string, proto.AssistantMemoryDelivery) error {
	return errors.New("not in these tests")
}

func (s *deliveryStore) ListAssistantMemoryDeliveries(_ context.Context, ext string, p proto.AssistantMemoryDeliveriesParams) ([]proto.AssistantMemoryDelivery, error) {
	raw, _ := json.Marshal(p)
	s.asked = append(s.asked, ext+" "+string(raw))
	return s.rows, nil
}

func (s *deliveryStore) DeleteAssistantMemoryDeliveriesBefore(context.Context, time.Time) error {
	return nil
}

// hubEvent is one change notice the hub took.
type hubEvent struct {
	name   string
	params any
}

// fakeHub is the hub's two ledger calls: the change notice and the live read grant of one extension.
type fakeHub struct {
	ports.Hub
	mu        sync.Mutex
	events    []hubEvent
	eventErr  error
	asked     []string
	reader    string
	allowed   bool
	personal  bool
	noGrantOf bool // the hub does not tell grants (an old hub): EntriesReadAccess is not called
}

func (h *fakeHub) EntriesEvent(name string, params any) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, hubEvent{name, params})
	return h.eventErr
}

func (h *fakeHub) EntriesReadAccess(id string) (bool, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, id)
	if id != h.reader {
		return false, false
	}
	return h.allowed, h.personal
}

// silentHub is a hub that tells neither changes nor grants.
type silentHub struct{ ports.Hub }

// readerKey is the context key the fake Host's WithExtensionReader sets.
type readerKey struct{}

// fakeHost is the ledger API's Host: a FakeBase for the store, the log and the routes, the owner's machine, the hub,
// and a filter that hides the entries hidden names, recording the readers it was handed and each filter's questions.
type fakeHost struct {
	*platformtest.FakeBase
	owner   string
	hub     ports.Hub
	hidden  map[proto.AssistantEntryID]bool
	readers []string   // each WithExtensionReader's ext
	filters [][]string // for each filter made: the reader its context named, then each entry it was asked about
}

func (h *fakeHost) OwnerMachine(context.Context) string { return h.owner }
func (h *fakeHost) Hub() ports.Hub                      { return h.hub }
func (h *fakeHost) WithExtensionReader(ctx context.Context, ext string) context.Context {
	h.readers = append(h.readers, ext)
	return context.WithValue(ctx, readerKey{}, ext)
}

func (h *fakeHost) ExtensionHidesEntry(ctx context.Context) func(proto.AssistantEntry) bool {
	reader, _ := ctx.Value(readerKey{}).(string)
	h.filters = append(h.filters, []string{reader})
	i := len(h.filters) - 1
	return func(e proto.AssistantEntry) bool {
		h.filters[i] = append(h.filters[i], string(e.ID))
		return h.hidden[e.ID]
	}
}

// dialer answers the node's ping with raw and err, and records each request and whether its context had a deadline
// within a second.
type dialer struct {
	raw      string
	err      error
	requests []any
	bounded  []bool
}

func (d *dialer) dial(ctx context.Context, req any) ([]byte, error) {
	d.requests = append(d.requests, req)
	deadline, ok := ctx.Deadline()
	d.bounded = append(d.bounded, ok && time.Until(deadline) <= time.Second)
	return []byte(d.raw), d.err
}

// rig is a component on a fake Host whose store is the ledger, and the mux its routes are served on.
type rig struct {
	c     *Component
	host  *fakeHost
	store *ledgerStore
	hub   *fakeHub
	node  *dialer
	mux   *http.ServeMux
}

func newRig(t *testing.T, entries ...proto.AssistantEntry) *rig {
	t.Helper()
	base := platformtest.NewBase(t)
	store := &ledgerStore{MemStore: base.MemStore(), entries: entries}
	base.SetStore(store)
	hub := &fakeHub{reader: "example-reader"}
	host := &fakeHost{FakeBase: base, owner: "computer-example", hub: hub, hidden: map[proto.AssistantEntryID]bool{}}
	r := &rig{c: New(host), host: host, store: store, hub: hub, node: &dialer{err: errors.New("no node in this test")}, mux: http.NewServeMux()}
	r.c.dial = r.node.dial
	r.c.Routes()
	for _, pattern := range base.Patterns() {
		r.mux.HandleFunc(pattern, base.Route(pattern))
	}
	return r
}

// serve answers one request on the routes; ext, when set, is the extension the hub says sends it.
func (r *rig) serve(method, target, role, ext string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	if ext != "" {
		req.Header.Set(assistantwire.ExtensionHeader, ext)
	}
	w := httptest.NewRecorder()
	r.mux.ServeHTTP(w, req)
	return w
}

// entryAt is a ledger entry with a time, so that it has a cursor.
func entryAt(id string, minute int, personal bool) proto.AssistantEntry {
	return proto.AssistantEntry{ID: proto.AssistantEntryID(id), Type: "rule", Text: "Example entry " + id,
		Scope: proto.AssistantEntryScope{Executor: "assistant", Personal: personal}, By: "agent", Trust: "agent",
		Status: "active", At: time.Date(2026, 1, 1, 0, minute, 0, 0, time.UTC)}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	return out
}

func idsOf(list []proto.AssistantEntry) []string {
	out := []string{}
	for _, e := range list {
		out = append(out, string(e.ID))
	}
	return out
}

func TestTheLedgerHasItsTwoRoutes(t *testing.T) {
	r := newRig(t)
	want := []string{"GET /api/v1/assistant/entries", "POST /api/v1/assistant/entries/{id}/wrong"}
	if got := r.host.Patterns(); !slices.Equal(got, want) {
		t.Fatalf("routes %v, want %v", got, want)
	}
}

func TestTheOwnerListsEveryParameterWithPersonalEntries(t *testing.T) {
	r := newRig(t, entryAt("e1", 1, true), entryAt("e2", 2, false))
	scope := url.QueryEscape(`{"executor":"system","personal":true}`)
	w := r.serve("GET", "/api/v1/assistant/entries?by=agent&trust=agent&status=active&tag=example&type=rule&limit=1&scope="+scope, "", "")
	if w.Code != 200 {
		t.Fatalf("owner list: %d %s", w.Code, w.Body.String())
	}
	personal := true
	want := []listCall{{proto.AssistantEntriesParams{Limit: 1, By: "agent", Trust: "agent", Status: "active", Tag: "example",
		Type: "rule", Scope: &proto.AssistantEntryScopeFilter{Executor: "system", Personal: &personal}}, true}}
	if !reflect.DeepEqual(r.store.lists, want) {
		t.Fatalf("ledger reads %+v, want %+v", r.store.lists, want)
	}
	got := decode[proto.AssistantEntriesResult](t, w)
	if !slices.Equal(idsOf(got.Entries), []string{"e1"}) || !got.HasMore || got.After != db.EncodeAssistantEntriesCursor(entryAt("e1", 1, true)) {
		t.Fatalf("owner page %+v", got)
	}
	// The owner's list is the ledger's page as it is: no extension filter, no reader, no node.
	if len(r.host.filters) != 0 || len(r.host.readers) != 0 || len(r.node.requests) != 0 || len(r.hub.asked) != 0 {
		t.Fatalf("filters %v, readers %v, node %v, grants asked %v", r.host.filters, r.host.readers, r.node.requests, r.hub.asked)
	}
	// The cursor the page gave reads the next page, which the full role header lists the same way.
	w = r.serve("GET", "/api/v1/assistant/entries?after="+got.After, "full", "")
	if next := decode[proto.AssistantEntriesResult](t, w); w.Code != 200 || !slices.Equal(idsOf(next.Entries), []string{"e2"}) || next.HasMore {
		t.Fatalf("next page: %d %+v", w.Code, next)
	}
	if last := r.store.lists[len(r.store.lists)-1]; !reflect.DeepEqual(last, listCall{proto.AssistantEntriesParams{After: got.After, Limit: 50}, true}) {
		t.Fatalf("next read %+v", last)
	}
	// The entries tool lists without personal entries for a conversation elsewhere (internal/assistant/entrysources).
	out, err := r.c.List(context.Background(), proto.AssistantEntriesParams{Type: "rule"}, false)
	if err != nil || !slices.Equal(idsOf(out.Entries), []string{"e2"}) {
		t.Fatalf("list without personal entries: %+v %v", out, err)
	}
	if last := r.store.lists[len(r.store.lists)-1]; !reflect.DeepEqual(last, listCall{proto.AssistantEntriesParams{Limit: 50, Type: "rule"}, false}) {
		t.Fatalf("read without personal entries %+v", last)
	}
}

func TestALedgerQueryIsRefusedBeforeTheLedgerIsRead(t *testing.T) {
	r := newRig(t, entryAt("e1", 1, false))
	for _, query := range []string{"cursor=x", "project=example", "after=not-a-cursor", "by=Robot", "trust=everyone",
		"status=gone", "type=note", "limit=no", "limit=201", "limit=-1", "scope=%7B%22unknown%22%3Atrue%7D",
		"scope=%7B%22executor%22%3A%22nobody%22%7D", "by=user&by=agent"} {
		w := r.serve("GET", "/api/v1/assistant/entries?"+query, "", "")
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", query, w.Code, w.Body.String())
		}
	}
	if len(r.store.lists) != 0 {
		t.Fatalf("a refused query read the ledger: %+v", r.store.lists)
	}
}

func TestTheBehaviorEventsShareTheLedgersPath(t *testing.T) {
	r := newRig(t, entryAt("e1", 1, false))
	// behavior_after is the behavior events' feed (internal/assistant/behaviorevents), which only the user's own full
	// device reads: without a role header it is refused there, and the ledger is not read.
	w := r.serve("GET", "/api/v1/assistant/entries?behavior_after=0", "", "")
	if w.Code != http.StatusForbidden || len(r.store.lists) != 0 {
		t.Fatalf("behavior events: %d %s, ledger reads %+v", w.Code, w.Body.String(), r.store.lists)
	}
}

func TestAnExtensionWithoutTheReadGrantIsRefused(t *testing.T) {
	r := newRig(t, entryAt("e1", 1, false))
	for _, ext := range []string{"", "unapproved-reader", "example-reader"} {
		w := r.serve("GET", "/api/v1/assistant/entries", "extension", ext)
		body := decode[map[string]any](t, w)
		if w.Code != http.StatusForbidden || body["scope"] != extwire.ScopeAssistantEntriesRead || body["code"] != "permission_denied" {
			t.Fatalf("%q: %d %s", ext, w.Code, w.Body.String())
		}
	}
	// No id is never asked about; the hub is asked about each id the header names, live.
	if !slices.Equal(r.hub.asked, []string{"unapproved-reader", "example-reader"}) {
		t.Fatalf("grants asked %v", r.hub.asked)
	}
	if len(r.store.lists) != 0 || len(r.node.requests) != 0 || len(r.host.filters) != 0 {
		t.Fatalf("a refused read went on: ledger %+v, node %v, filters %v", r.store.lists, r.node.requests, r.host.filters)
	}
	// A hub that does not tell grants grants nothing.
	r.host.hub = silentHub{}
	if w := r.serve("GET", "/api/v1/assistant/entries", "extension", "example-reader"); w.Code != http.StatusForbidden {
		t.Fatalf("silent hub: %d %s", w.Code, w.Body.String())
	}
}

func TestAnExtensionsListSkipsHiddenEntriesAcrossPagesWithoutLeakingThem(t *testing.T) {
	var all []proto.AssistantEntry
	for i := range 60 {
		all = append(all, entryAt(fmt.Sprintf("e%02d", i), i, true))
	}
	r := newRig(t, all...)
	r.hub.allowed, r.hub.personal = true, true
	// Visible: e00, e01, then e55 after 53 hidden ones; e56-e59 hidden at the tail.
	for i := 2; i < 60; i++ {
		if i != 55 {
			r.host.hidden[all[i].ID] = true
		}
	}
	get := func(after string) proto.AssistantEntriesResult {
		t.Helper()
		w := r.serve("GET", "/api/v1/assistant/entries?limit=2&after="+after, "extension", "example-reader")
		if w.Code != 200 {
			t.Fatalf("after %q: %d %s", after, w.Code, w.Body.String())
		}
		return decode[proto.AssistantEntriesResult](t, w)
	}
	p1 := get("")
	if !slices.Equal(idsOf(p1.Entries), []string{"e00", "e01"}) || !p1.HasMore || p1.After != db.EncodeAssistantEntriesCursor(all[1]) {
		t.Fatalf("page 1 %+v", p1)
	}
	p2 := get(p1.After)
	if !slices.Equal(idsOf(p2.Entries), []string{"e55"}) || p2.HasMore || p2.After != db.EncodeAssistantEntriesCursor(all[55]) {
		t.Fatalf("page 2 %+v", p2)
	}
	// A page past the last visible entry keeps the cursor it was given, never a hidden entry's.
	p3 := get(p2.After)
	if len(p3.Entries) != 0 || p3.HasMore || p3.After != p2.After {
		t.Fatalf("page 3 %+v", p3)
	}
	// Each page reads batches of at least 51 (limit+1, at most 200) until one more visible entry than it answers is
	// found or the ledger ends, with the extension's personal grant: page 1 reads past the hidden ones to e55, which
	// only says there is more.
	want := []listCall{
		{proto.AssistantEntriesParams{Limit: 51}, true},
		{proto.AssistantEntriesParams{Limit: 51, After: db.EncodeAssistantEntriesCursor(all[50])}, true},
		{proto.AssistantEntriesParams{Limit: 51, After: p1.After}, true},
		{proto.AssistantEntriesParams{Limit: 51, After: db.EncodeAssistantEntriesCursor(all[52])}, true},
		{proto.AssistantEntriesParams{Limit: 51, After: p2.After}, true},
	}
	if !reflect.DeepEqual(r.store.lists, want) {
		t.Fatalf("ledger reads %+v, want %+v", r.store.lists, want)
	}
	// One filter per page, in the reader's context, asked about every entry it read up to the page's end.
	asked := func(from, to int) []string {
		out := []string{"example-reader"}
		for i := from; i <= to; i++ {
			out = append(out, string(all[i].ID))
		}
		return out
	}
	wantFilters := [][]string{asked(0, 55), asked(2, 59), asked(56, 59)}
	if !reflect.DeepEqual(r.host.filters, wantFilters) {
		t.Fatalf("filters %v, want %v", r.host.filters, wantFilters)
	}
	if !slices.Equal(r.host.readers, []string{"example-reader", "example-reader", "example-reader"}) || len(r.node.requests) != 0 {
		t.Fatalf("readers %v, node %v", r.host.readers, r.node.requests)
	}
	// A larger page reads at most 200 at a time.
	r.store.lists = nil
	get200 := r.serve("GET", "/api/v1/assistant/entries?limit=199", "extension", "example-reader")
	if get200.Code != 200 || len(r.store.lists) != 1 || r.store.lists[0].p.Limit != 200 {
		t.Fatalf("limit 199: %d, reads %+v", get200.Code, r.store.lists)
	}
}

func TestAPersonalReadNeedsTheGrantOrTheOwnersOwnMachine(t *testing.T) {
	for _, tc := range []struct {
		name, owner, raw string
		err              error
		personalGrant    bool
		wantPersonal     bool
		wantPings        int
	}{
		{"personal grant", "computer-example", "", errors.New("unused"), true, true, 0},
		{"same machine", "computer-example", `{"ok":true,"machine_id":"computer-example"}`, nil, false, true, 1},
		{"other machine", "computer-example", `{"ok":true,"machine_id":"elsewhere"}`, nil, false, false, 1},
		{"not ok", "computer-example", `{"ok":false,"machine_id":"computer-example"}`, nil, false, false, 1},
		{"older node", "computer-example", `{"ok":true}`, nil, false, false, 1},
		{"garbled", "computer-example", `{"ok":`, nil, false, false, 1},
		{"offline", "computer-example", `{"ok":true,"machine_id":"computer-example"}`, errors.New("offline"), false, false, 1},
		{"no owner machine", "", `{"ok":true,"machine_id":""}`, nil, false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, entryAt("e1", 1, true), entryAt("e2", 2, false))
			r.host.owner = tc.owner
			r.hub.allowed, r.hub.personal = true, tc.personalGrant
			r.node.raw, r.node.err = tc.raw, tc.err
			w := r.serve("GET", "/api/v1/assistant/entries", "extension", "example-reader")
			want := []string{"e2"}
			if tc.wantPersonal {
				want = []string{"e1", "e2"}
			}
			if got := decode[proto.AssistantEntriesResult](t, w); w.Code != 200 || !slices.Equal(idsOf(got.Entries), want) {
				t.Fatalf("%d %+v, want %v", w.Code, got, want)
			}
			if !reflect.DeepEqual(r.store.lists, []listCall{{proto.AssistantEntriesParams{Limit: 51}, tc.wantPersonal}}) {
				t.Fatalf("ledger reads %+v", r.store.lists)
			}
			wantRequests := []any{}
			wantBounded := []bool{}
			for range tc.wantPings {
				wantRequests = append(wantRequests, nodeclient.Request{Kind: "ping"})
				wantBounded = append(wantBounded, true)
			}
			if !reflect.DeepEqual(append([]any{}, r.node.requests...), wantRequests) || !reflect.DeepEqual(append([]bool{}, r.node.bounded...), wantBounded) {
				t.Fatalf("pings %v (bounded %v), want %v", r.node.requests, r.node.bounded, wantRequests)
			}
		})
	}
}

func TestTheRPCListAnswersByTheReadersLiveGrant(t *testing.T) {
	r := newRig(t, entryAt("e1", 1, true), entryAt("e2", 2, false))
	r.host.hidden["e2"] = true
	ctx := assistantwire.WithEntriesReader(context.Background(), "example-reader")
	// Granted with personal consent: the reader's filter, its personal entries.
	r.hub.allowed, r.hub.personal = true, true
	out, err := r.c.ExtensionEntries(ctx, proto.AssistantEntriesParams{})
	if err != nil || !slices.Equal(idsOf(out.Entries), []string{"e1"}) {
		t.Fatalf("granted: %+v %v", out, err)
	}
	if !slices.Equal(r.host.readers, []string{"example-reader"}) || !reflect.DeepEqual(r.host.filters, [][]string{{"example-reader", "e1", "e2"}}) {
		t.Fatalf("readers %v, filters %v", r.host.readers, r.host.filters)
	}
	// Revoked beneath the same id: permission_denied, naming the scope, and nothing read.
	r.hub.allowed = false
	_, err = r.c.ExtensionEntries(ctx, proto.AssistantEntriesParams{})
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != "permission_denied" || re.Message != "assistant.entries.list requires assistant.entries.read" ||
		string(re.Data) != `{"scope":"assistant.entries.read"}` {
		t.Fatalf("revoked: %v", err)
	}
	// A read naming no extension is a third party's with no grant, personal only with the local proof, filtered all
	// the same, with no reader named.
	r.store.lists, r.host.filters, r.host.readers = nil, nil, nil
	r.node.raw, r.node.err = `{"ok":true,"machine_id":"computer-example"}`, nil
	out, err = r.c.ExtensionEntries(context.Background(), proto.AssistantEntriesParams{Limit: 5})
	if err != nil || !slices.Equal(idsOf(out.Entries), []string{"e1"}) || len(r.host.readers) != 0 {
		t.Fatalf("unnamed: %+v %v, readers %v", out, err, r.host.readers)
	}
	if !reflect.DeepEqual(r.store.lists, []listCall{{proto.AssistantEntriesParams{Limit: 51}, true}}) || !reflect.DeepEqual(r.host.filters, [][]string{{"", "e1", "e2"}}) {
		t.Fatalf("unnamed reads %+v, filters %v", r.store.lists, r.host.filters)
	}
	if !slices.Equal(r.hub.asked, []string{"example-reader", "example-reader"}) {
		t.Fatalf("grants asked %v", r.hub.asked)
	}
	// Off the owner's machine, the unnamed read and a grant without personal consent read no personal entries; on it,
	// the grant without consent reads them too.
	for _, tc := range []struct {
		name, machine string
		ctx           context.Context
		personal      bool
	}{
		{"unnamed elsewhere", "elsewhere", context.Background(), false},
		{"no consent elsewhere", "elsewhere", ctx, false},
		{"no consent on the owner's machine", "computer-example", ctx, true},
	} {
		r.store.lists, r.hub.allowed, r.hub.personal = nil, true, false
		r.node.raw = `{"ok":true,"machine_id":"` + tc.machine + `"}`
		if _, err = r.c.ExtensionEntries(tc.ctx, proto.AssistantEntriesParams{Limit: 5}); err != nil ||
			!reflect.DeepEqual(r.store.lists, []listCall{{proto.AssistantEntriesParams{Limit: 51}, tc.personal}}) {
			t.Fatalf("%s: %v, reads %+v", tc.name, err, r.store.lists)
		}
	}
	// An invalid filter is the call's invalid_params.
	_, err = r.c.ExtensionEntries(context.Background(), proto.AssistantEntriesParams{Limit: 500})
	if !errors.As(err, &re) || re.Code != bus.CodeInvalidParams || re.Message != "assistant.entries.list: limit must be between 0 and 200" {
		t.Fatalf("invalid: %v", err)
	}
}

func TestAWrongMarkIsAnAppendedCopyAndOneNotice(t *testing.T) {
	kept := entryAt("entry-example", 1, true)
	r := newRig(t, kept)
	w := r.serve("POST", "/api/v1/assistant/entries/entry-example/wrong", "", "")
	if w.Code != 200 {
		t.Fatalf("wrong: %d %s", w.Code, w.Body.String())
	}
	want := kept
	want.ID, want.Supersedes, want.Status, want.At = "entry_wrong_entry-example", "entry-example", "wrong", time.Time{}
	if !reflect.DeepEqual(r.store.appended, []proto.AssistantEntry{want}) || !slices.Equal(r.store.gets, []string{"entry-example"}) {
		t.Fatalf("appended %+v, read %v", r.store.appended, r.store.gets)
	}
	stamped := want
	stamped.At = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	wantAnswer, _ := json.Marshal(map[string]any{"entry": stamped})
	if got := decode[any](t, w); !reflect.DeepEqual(got, decode[any](t, &httptest.ResponseRecorder{Body: bytes.NewBuffer(wantAnswer)})) {
		t.Fatalf("answer %s, want %s", w.Body.String(), wantAnswer)
	}
	notice := hubEvent{assistantwire.EventAssistantEntriesChanged, assistantwire.AssistantEntriesChanged{ID: "entry-example",
		RecordID: "entry_wrong_entry-example", Status: "wrong", Personal: true}}
	if !reflect.DeepEqual(r.hub.events, []hubEvent{notice}) || len(r.host.Logs()) != 0 {
		t.Fatalf("events %+v, logs %v", r.hub.events, r.host.Logs())
	}
	// A retry appends the same id again, which the ledger answers with the copy it kept, and tells it again.
	if w := r.serve("POST", "/api/v1/assistant/entries/entry-example/wrong", "full", ""); w.Code != 200 || !reflect.DeepEqual(r.hub.events, []hubEvent{notice, notice}) {
		t.Fatalf("retry: %d %+v", w.Code, r.hub.events)
	}
	// A notice the hub could not take is logged; the mark stands.
	r.hub.eventErr = errors.New("not connected")
	if w := r.serve("POST", "/api/v1/assistant/entries/entry-example/wrong", "", ""); w.Code != 200 ||
		!slices.Equal(r.host.Logs(), []string{"entries: change notification could not be delivered"}) {
		t.Fatalf("undelivered notice: %d, logs %v", w.Code, r.host.Logs())
	}
	// A hub that takes no notices gets none, and nothing is logged.
	r.host.hub = silentHub{}
	if w := r.serve("POST", "/api/v1/assistant/entries/entry-example/wrong", "", ""); w.Code != 200 || len(r.host.Logs()) != 1 || len(r.hub.events) != 3 {
		t.Fatalf("silent hub: %d, logs %v, events %+v", w.Code, r.host.Logs(), r.hub.events)
	}
}

func TestAWrongMarkIsTheOwnersAndAnswersTheLedgersRefusals(t *testing.T) {
	r := newRig(t, entryAt("entry-example", 1, false))
	for _, role := range []string{"extension", "readonly", "answer"} {
		if w := r.serve("POST", "/api/v1/assistant/entries/entry-example/wrong", role, "example-reader"); w.Code != http.StatusForbidden {
			t.Fatalf("%s marked wrong: %d %s", role, w.Code, w.Body.String())
		}
	}
	if len(r.store.gets) != 0 || len(r.store.appended) != 0 {
		t.Fatalf("a refused mark reached the ledger: %v %+v", r.store.gets, r.store.appended)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{{db.ErrEntryNotFound, 404}, {db.ErrEntrySuperseded, 409}, {errors.New("database away"), 500}} {
		r.store.getErr = tc.err
		if w := r.serve("POST", "/api/v1/assistant/entries/entry-example/wrong", "", ""); w.Code != tc.code {
			t.Fatalf("%v: %d %s", tc.err, w.Code, w.Body.String())
		}
	}
	if len(r.store.appended) != 0 || len(r.hub.events) != 0 {
		t.Fatalf("a refused mark appended or told: %+v %+v", r.store.appended, r.hub.events)
	}
}

func TestWithoutTheManagerDatabaseTheLedgerIsUnavailable(t *testing.T) {
	r := newRig(t)
	r.host.SetStore(nil)
	r.hub.allowed = true
	if _, err := r.c.List(context.Background(), proto.AssistantEntriesParams{}, true); err == nil || err.Error() != "entries require the manager database" {
		t.Fatalf("list: %v", err)
	}
	if r.c.DB() != nil {
		t.Fatal("a ledger without the database")
	}
	for _, tc := range []struct{ method, target, role, ext string }{
		{"GET", "/api/v1/assistant/entries", "", ""},
		{"GET", "/api/v1/assistant/entries", "extension", "example-reader"},
		{"POST", "/api/v1/assistant/entries/entry-example/wrong", "", ""},
	} {
		w := r.serve(tc.method, tc.target, tc.role, tc.ext)
		if w.Code < 500 || decode[map[string]any](t, w)["error"] != "entries require the manager database" {
			t.Fatalf("%s %s %s: %d %s", tc.method, tc.target, tc.role, w.Code, w.Body.String())
		}
	}
	if _, err := r.c.ExtensionEntries(context.Background(), proto.AssistantEntriesParams{}); err == nil || err.Error() != "entries require the manager database" {
		t.Fatalf("rpc: %v", err)
	}
}

func TestReadAccessIsTheHubsLiveAnswer(t *testing.T) {
	r := newRig(t)
	r.hub.allowed, r.hub.personal = true, false
	if a, p := r.c.ReadAccess(""); a || p || len(r.hub.asked) != 0 {
		t.Fatalf("empty id: %v %v, asked %v", a, p, r.hub.asked)
	}
	if a, p := r.c.ReadAccess("example-reader"); !a || p {
		t.Fatalf("granted: %v %v", a, p)
	}
	r.hub.personal = true
	if a, p := r.c.ReadAccess("example-reader"); !a || !p {
		t.Fatalf("personal: %v %v", a, p)
	}
	if a, p := r.c.ReadAccess("other-reader"); a || p {
		t.Fatalf("other: %v %v", a, p)
	}
	if !slices.Equal(r.hub.asked, []string{"example-reader", "example-reader", "other-reader"}) {
		t.Fatalf("asked %v", r.hub.asked)
	}
	r.host.hub = silentHub{}
	if a, p := r.c.ReadAccess("example-reader"); a || p {
		t.Fatalf("silent hub: %v %v", a, p)
	}
}

func TestMemoryDeliveriesAreTheCallingExtensionsOwn(t *testing.T) {
	r := newRig(t)
	journal := &deliveryStore{ledgerStore: r.store, rows: []proto.AssistantMemoryDelivery{{Scene: "task"}}}
	r.host.SetStore(journal)
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	params, _ := json.Marshal(proto.AssistantMemoryDeliveriesParams{EntryIDs: []proto.AssistantMemoryEntryID{"entry-example"}, Since: since})
	ctx := assistantwire.WithEntriesReader(context.Background(), "example-reader")
	out, err := r.c.MemoryDeliveries(ctx, params)
	if err != nil || !reflect.DeepEqual(out, proto.AssistantMemoryDeliveriesResult{Deliveries: journal.rows, RetentionDays: 30}) {
		t.Fatalf("deliveries: %+v %v", out, err)
	}
	if !slices.Equal(journal.asked, []string{`example-reader {"entry_ids":["entry-example"],"since":"2026-01-01T00:00:00Z","limit":100}`}) {
		t.Fatalf("journal asked %v", journal.asked)
	}
	var re *rpc.Error
	// The calling extension is the transport's, never a field: a call that names none is refused with the scope.
	if _, err := r.c.MemoryDeliveries(context.Background(), params); !errors.As(err, &re) || re.Code != "permission_denied" ||
		re.Message != "assistant.memory_deliveries.list: requires assistant.entries.read" || string(re.Data) != `{"scope":"assistant.entries.read"}` {
		t.Fatalf("no reader: %v", err)
	}
	for raw, message := range map[string]string{
		`{"extension":"other"}`: `assistant.memory_deliveries.list: json: unknown field "extension"`,
		`{"entry_ids":[]}`:      "assistant.memory_deliveries.list: entry_ids must contain 1 to 100 ids",
	} {
		if _, err := r.c.MemoryDeliveries(ctx, json.RawMessage(raw)); !errors.As(err, &re) || re.Code != bus.CodeInvalidParams || re.Message != message {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	if len(journal.asked) != 1 {
		t.Fatalf("a refused call read the journal: %v", journal.asked)
	}
	// Without the journal (no manager database), the call says so.
	r.host.SetStore(r.store)
	if _, err := r.c.MemoryDeliveries(ctx, params); err == nil || err.Error() != "memory delivery journal requires the manager database" {
		t.Fatalf("no journal: %v", err)
	}
}
