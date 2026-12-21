package machinehandoff

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// fakeHost is a Host on platformtest's FakeBase (the store, the log, the computers, the routes and the session rows).
// The to-do book is todos, the main conversation main and the feed a map; every append, broadcast and handoff the
// component asks for is recorded whole.
type fakeHost struct {
	*platformtest.FakeBase
	mu         sync.Mutex
	todos      map[assistantwire.SessionRef]todoRow
	todosErr   error
	main       string
	mainErr    error
	same       map[string]string // a second id of one computer
	feed       map[string]assistantwire.FeedItem
	feedErr    error
	hideFeed   int // how many reads of the feed still miss an item (another request wrote it meanwhile)
	appendErr  error
	appends    []appended
	broadcasts []broadcast
	wake       chan struct{}
	execute    func(todoID string) (*assistantwire.TodoContextHandoff, string, error)
	executes   []executed
	byOp       map[string]*assistantwire.TodoContextHandoff
	byOpErr    error
	byOpAsked  []string
}

type todoRow struct{ id, title string }

type appended struct {
	id                      string
	once                    bool
	conversation, kind, ref string
	body                    any
	at                      time.Time
}

type broadcast struct {
	conversation string
	item         assistantwire.FeedItem
}

type executed struct {
	todoID, opID, target string
	source               assistantwire.SessionRef
	deadline             time.Time
	job                  assistantwire.MachineHandoffJob // the saved job when the handoff ran
}

// handoffStore is the store: platformtest's MemStore with the jobs' two reads and writes over the fake's feed.
type handoffStore struct {
	*platformtest.MemStore
	h          *fakeHost
	pending    func() []db.FeedRow
	pendingErr error
	pendings   int
	updateErr  error
}

func (st *handoffStore) PendingMachineHandoffs(context.Context) ([]db.FeedRow, error) {
	st.h.mu.Lock()
	defer st.h.mu.Unlock()
	st.pendings++
	if st.pending == nil {
		return nil, st.pendingErr
	}
	return st.pending(), st.pendingErr
}

func (st *handoffStore) UpdateMachineHandoff(_ context.Context, id string, before, after json.RawMessage, at time.Time) (bool, error) {
	st.h.mu.Lock()
	defer st.h.mu.Unlock()
	if st.updateErr != nil {
		return false, st.updateErr
	}
	it, ok := st.h.feed[id]
	if !ok || !bytes.Equal(it.Body, before) || at.Location() != time.UTC {
		return false, nil
	}
	it.Body = after
	st.h.feed[id] = it
	return true, nil
}

func newHost(t *testing.T) (*fakeHost, *handoffStore) {
	h := &fakeHost{
		FakeBase: platformtest.NewBase(t), todos: map[assistantwire.SessionRef]todoRow{}, main: "m1",
		same: map[string]string{}, feed: map[string]assistantwire.FeedItem{}, wake: make(chan struct{}, 1),
		byOp: map[string]*assistantwire.TodoContextHandoff{},
	}
	st := &handoffStore{MemStore: &platformtest.MemStore{}, h: h}
	h.SetStore(st)
	h.SetDevices(
		assistantwire.Device{ID: "box", Name: "Old computer", Online: true, Reachable: true},
		assistantwire.Device{ID: "server", Name: "New computer", Online: true, Reachable: true},
	)
	return h, st
}

func (h *fakeHost) SameMachine(a, b string) bool { return a == b || h.same[a] == b || h.same[b] == a }

func (h *fakeHost) EnsureTodosLoaded(context.Context) error { return h.todosErr }

func (h *fakeHost) HandoffTodo(machine, session string) (string, string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.todos[assistantwire.SessionRef{MachineID: machine, SessionID: session}]
	return t.id, t.title, ok
}

func (h *fakeHost) Main(context.Context) (string, error) { return h.main, h.mainErr }

func (h *fakeHost) AppendFeedItem(_ context.Context, id string, once bool, conversation, kind, ref string, body any, at time.Time) (assistantwire.FeedItem, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.appends = append(h.appends, appended{id, once, conversation, kind, ref, body, at})
	if h.appendErr != nil {
		return assistantwire.FeedItem{}, false, h.appendErr
	}
	if old, ok := h.feed[id]; ok && once {
		return old, false, nil
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return assistantwire.FeedItem{}, false, err
	}
	it := assistantwire.FeedItem{ID: id, Conversation: conversation, At: at, Kind: kind, Ref: ref, Body: raw}
	h.feed[id] = it
	return it, true, nil
}

func (h *fakeHost) FeedItem(_ context.Context, id string) (*assistantwire.FeedItem, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.feedErr != nil {
		return nil, h.feedErr
	}
	it, ok := h.feed[id]
	if !ok {
		return nil, nil
	}
	if h.hideFeed > 0 {
		h.hideFeed--
		return nil, nil
	}
	return &it, nil
}

func (h *fakeHost) BroadcastFeedItem(_ context.Context, conversation string, item assistantwire.FeedItem) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.broadcasts = append(h.broadcasts, broadcast{conversation, item})
}

func (h *fakeHost) Wake() chan struct{} { return h.wake }

func (h *fakeHost) HandoffByOp(_ context.Context, todoID, operationID string) (*assistantwire.TodoContextHandoff, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.byOpAsked = append(h.byOpAsked, todoID+" "+operationID)
	return h.byOp[todoID+" "+operationID], h.byOpErr
}

func (h *fakeHost) ExecuteHandoff(ctx context.Context, todoID, opID, target string, source assistantwire.SessionRef) (*assistantwire.TodoContextHandoff, string, error) {
	h.mu.Lock()
	deadline, _ := ctx.Deadline()
	e := executed{todoID: todoID, opID: opID, target: target, source: source, deadline: deadline}
	for _, it := range h.feed {
		if it.Kind == assistantwire.MachineHandoffFeedKind {
			e.job = decodeJob(nil, it.Body)
		}
	}
	h.executes = append(h.executes, e)
	h.mu.Unlock()
	return h.execute(todoID)
}

func decodeJob(t *testing.T, raw json.RawMessage) assistantwire.MachineHandoffJob {
	var job assistantwire.MachineHandoffJob
	if err := json.Unmarshal(raw, &job); err != nil && t != nil {
		t.Fatalf("job %s: %v", raw, err)
	}
	return job
}

// errKey is the key of the i18n message err is, "" when it is none.
func errKey(err error) string {
	var m *i18n.Message
	if errors.As(err, &m) {
		return m.Key
	}
	return ""
}

const requestID = "0123456789abcdef0123456789abcdef"

func request(sessions ...wireids.SessionID) assistantwire.MachineHandoffRequest {
	return assistantwire.MachineHandoffRequest{RequestID: requestID, SourceMachineID: "box", TargetMachineID: "server", SessionIds: sessions}
}

func TestValidMachineHandoffChecksTheRequest(t *testing.T) {
	many := func(n int) []wireids.SessionID {
		ids := make([]wireids.SessionID, n)
		for i := range ids {
			ids[i] = wireids.SessionID(fmt.Sprintf("a%d", i))
		}
		return ids
	}
	for _, tc := range []struct {
		name string
		edit func(*assistantwire.MachineHandoffRequest)
		want bool
	}{
		{"valid", func(*assistantwire.MachineHandoffRequest) {}, true},
		{"fifty agents", func(a *assistantwire.MachineHandoffRequest) { a.SessionIds = many(50) }, true},
		{"a 256-byte session id", func(a *assistantwire.MachineHandoffRequest) {
			a.SessionIds = []wireids.SessionID{wireids.SessionID(strings.Repeat("s", 256))}
		}, true},
		{"upper-case request id", func(a *assistantwire.MachineHandoffRequest) {
			a.RequestID = assistantwire.MachineHandoffRequestID(strings.ToUpper(requestID))
		}, false},
		{"short request id", func(a *assistantwire.MachineHandoffRequest) {
			a.RequestID = assistantwire.MachineHandoffRequestID(requestID[1:])
		}, false},
		{"no source", func(a *assistantwire.MachineHandoffRequest) { a.SourceMachineID = "" }, false},
		{"no target", func(a *assistantwire.MachineHandoffRequest) { a.TargetMachineID = "" }, false},
		{"one computer", func(a *assistantwire.MachineHandoffRequest) { a.TargetMachineID = "box" }, false},
		{"no agents", func(a *assistantwire.MachineHandoffRequest) { a.SessionIds = nil }, false},
		{"fifty-one agents", func(a *assistantwire.MachineHandoffRequest) { a.SessionIds = many(51) }, false},
		{"an empty session id", func(a *assistantwire.MachineHandoffRequest) { a.SessionIds = []wireids.SessionID{"a1", ""} }, false},
		{"a 257-byte session id", func(a *assistantwire.MachineHandoffRequest) {
			a.SessionIds = []wireids.SessionID{wireids.SessionID(strings.Repeat("s", 257))}
		}, false},
		{"a padded session id", func(a *assistantwire.MachineHandoffRequest) { a.SessionIds = []wireids.SessionID{"a1 "} }, false},
		{"an agent twice", func(a *assistantwire.MachineHandoffRequest) { a.SessionIds = []wireids.SessionID{"a1", "a2", "a1"} }, false},
	} {
		a := request("a1", "a2")
		tc.edit(&a)
		if got := validMachineHandoff(a); got != tc.want {
			t.Errorf("%s: valid = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRouteChecksTheCallerAndTheBody(t *testing.T) {
	h, _ := newHost(t)
	New(h).Routes()
	if got := h.Patterns(); !reflect.DeepEqual(got, []string{assistantwire.MachineHandoffRoute}) {
		t.Fatalf("routes %v", got)
	}
	route := h.Route(assistantwire.MachineHandoffRoute)
	valid := `{"request_id":"` + requestID + `","source_machine_id":"box","target_machine_id":"server","session_ids":["a1"]}`
	post := func(role, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/machine-handoffs", strings.NewReader(body))
		if role != "" {
			r.Header.Set(assistantwire.RoleHeader, role)
		}
		w := httptest.NewRecorder()
		route(w, r)
		return w
	}
	for _, tc := range []struct {
		name, role, body string
		want             int
	}{
		{"an extension", "extension", valid, http.StatusForbidden},
		{"not JSON", "", "{", http.StatusBadRequest},
		{"an unknown field", "", strings.Replace(valid, `"session_ids"`, `"extra":1,"session_ids"`, 1), http.StatusBadRequest},
		{"a second value", "", valid + "{}", http.StatusBadRequest},
		{"one computer", "", strings.Replace(valid, `"server"`, `"box"`, 1), http.StatusBadRequest},
	} {
		if w := post(tc.role, tc.body); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d (%s)", tc.name, w.Code, tc.want, w.Body)
		}
	}
	if len(h.appends) != 0 {
		t.Fatalf("a refused request was queued: %+v", h.appends)
	}
	w := post("full", valid)
	if w.Code != http.StatusAccepted || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d, content type %q: %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
	want, err := json.Marshal(h.feed[assistantwire.MachineHandoffFeedKind+"_"+requestID])
	if err != nil {
		t.Fatal(err)
	}
	if w.Body.String() != string(want)+"\n" {
		t.Fatalf("answered %s, want the queued item %s", w.Body, want)
	}
	if w := post("", strings.Replace(valid, `["a1"]`, `["a2"]`, 1)); w.Code != http.StatusConflict {
		t.Fatalf("the same request id with another selection: status %d", w.Code)
	}
}

func TestEnqueueWritesTheJobOnceAndWakesTheLoop(t *testing.T) {
	ctx := context.Background()
	h, _ := newHost(t)
	h.SetSessions("box", proto.Session{SessionID: "a1", Title: "Shown title"}, proto.Session{SessionID: "a3", Title: "Lone agent"})
	h.todos[assistantwire.SessionRef{MachineID: "box", SessionID: "a1"}] = todoRow{"t1", "First to-do"}
	h.todos[assistantwire.SessionRef{MachineID: "box", SessionID: "a2"}] = todoRow{"t2", "Second to-do"}
	c := New(h)
	before := time.Now()
	item, status, err := c.enqueueMachineHandoff(ctx, request("a1", "a2", "a3"))
	if err != nil || status != 0 {
		t.Fatalf("status %d, err %v", status, err)
	}
	want := assistantwire.MachineHandoffJob{
		SourceMachineID: "box", TargetMachineID: "server", SourceName: "Old computer", TargetName: "New computer",
		State: assistantwire.MachineHandoffStatePending, Total: 3, Failed: 1,
		Items: []assistantwire.MachineHandoffItem{
			{SessionID: "a1", TodoID: "t1", Title: "Shown title", State: assistantwire.MachineHandoffItemStateQueued},
			{SessionID: "a2", TodoID: "t2", Title: "Second to-do", State: assistantwire.MachineHandoffItemStateQueued},
			{SessionID: "a3", Title: "Lone agent", State: assistantwire.MachineHandoffItemStateFailed, Reason: assistantwire.MachineHandoffReasonAgentChanged},
		},
	}
	if len(h.appends) != 1 {
		t.Fatalf("appends %+v", h.appends)
	}
	a := h.appends[0]
	id := assistantwire.MachineHandoffFeedKind + "_" + requestID
	if a.id != id || !a.once || a.conversation != "m1" || a.kind != assistantwire.MachineHandoffFeedKind || a.ref != "" ||
		a.at.Before(before) || a.at.After(time.Now()) || !reflect.DeepEqual(a.body, want) {
		t.Fatalf("appended %+v, want job %+v", a, want)
	}
	if !reflect.DeepEqual(item, h.feed[id]) {
		t.Fatalf("returned %+v, saved %+v", item, h.feed[id])
	}
	if len(h.wake) != 1 {
		t.Fatal("the loop was not woken")
	}
	<-h.wake

	again, status, err := c.enqueueMachineHandoff(ctx, request("a1", "a2", "a3"))
	if err != nil || status != 0 || !reflect.DeepEqual(again, item) || len(h.appends) != 1 || len(h.wake) != 0 {
		t.Fatalf("a repeated request: item %+v status %d err %v, %d appends, %d wakes", again, status, err, len(h.appends), len(h.wake))
	}
	_, status, err = c.enqueueMachineHandoff(ctx, request("a1", "a2"))
	if status != http.StatusConflict || errKey(err) != "assistant-machine_handoff.request_changed" {
		t.Fatalf("the same request id with another selection: status %d err %v", status, err)
	}
	h.feed[id] = assistantwire.FeedItem{ID: id, Kind: "other", Body: item.Body}
	if _, status, err = c.enqueueMachineHandoff(ctx, request("a1", "a2", "a3")); status != http.StatusConflict ||
		errKey(err) != "assistant-machine_handoff.request_changed" {
		t.Fatalf("an item of another kind under the id: status %d err %v", status, err)
	}
}

func TestEnqueueWaitsForAnOfflineSource(t *testing.T) {
	h, _ := newHost(t)
	h.SetDevices(assistantwire.Device{ID: "box", Name: "Old computer"}, assistantwire.Device{ID: "server", Name: "New computer", Reachable: true})
	h.todos[assistantwire.SessionRef{MachineID: "box", SessionID: "a1"}] = todoRow{"t1", "First to-do"}
	item, _, err := New(h).enqueueMachineHandoff(context.Background(), request("a1", "a2"))
	if err != nil {
		t.Fatal(err)
	}
	want := []assistantwire.MachineHandoffItem{
		{SessionID: "a1", TodoID: "t1", Title: "First to-do", State: assistantwire.MachineHandoffItemStateWaitingForSource},
		{SessionID: "a2", State: assistantwire.MachineHandoffItemStateFailed, Reason: assistantwire.MachineHandoffReasonAgentChanged},
	}
	if job := decodeJob(t, item.Body); !reflect.DeepEqual(job.Items, want) {
		t.Fatalf("items %+v, want %+v", job.Items, want)
	}
}

func TestEnqueueTakesTheItemAnotherRequestWroteMeanwhile(t *testing.T) {
	h, _ := newHost(t)
	c := New(h)
	first, _, err := c.enqueueMachineHandoff(context.Background(), request("a1"))
	if err != nil {
		t.Fatal(err)
	}
	<-h.wake
	h.hideFeed = 1 // the replay before the append misses it; the append finds it, and the replay after reads it
	got, status, err := c.enqueueMachineHandoff(context.Background(), request("a1"))
	if err != nil || status != 0 || !reflect.DeepEqual(got, first) || len(h.appends) != 2 || len(h.wake) != 1 {
		t.Fatalf("item %+v status %d err %v, %d appends, %d wakes", got, status, err, len(h.appends), len(h.wake))
	}
	<-h.wake
	h.hideFeed = 1
	h.feed[first.ID] = assistantwire.FeedItem{ID: first.ID, Kind: "other"}
	if _, status, err := c.enqueueMachineHandoff(context.Background(), request("a1")); status != http.StatusConflict ||
		errKey(err) != "assistant-machine_handoff.request_changed" || len(h.wake) != 0 {
		t.Fatalf("an item of another kind written meanwhile: status %d err %v", status, err)
	}
}

func TestEnqueueRefuses(t *testing.T) {
	errTodos := errors.New("todos service unavailable")
	for _, tc := range []struct {
		name   string
		setup  func(*fakeHost)
		status int
		key    string
	}{
		{"no handoff store", func(h *fakeHost) { h.SetStore(&platformtest.MemStore{}) }, http.StatusServiceUnavailable, "assistant-machine_handoff.unavailable"},
		{"the feed unreadable", func(h *fakeHost) { h.feedErr = errors.New("down") }, http.StatusServiceUnavailable, "assistant-machine_handoff.unavailable"},
		{"an unknown source", func(h *fakeHost) {
			h.SetDevices(assistantwire.Device{ID: "server", Reachable: true})
		}, http.StatusConflict, "assistant-machine_handoff.computers"},
		{"an unknown target", func(h *fakeHost) {
			h.SetDevices(assistantwire.Device{ID: "box", Reachable: true})
		}, http.StatusConflict, "assistant-machine_handoff.computers"},
		{"two ids of one computer", func(h *fakeHost) { h.same["box"] = "server" }, http.StatusConflict, "assistant-machine_handoff.computers"},
		{"an unreachable target", func(h *fakeHost) {
			h.SetDevices(assistantwire.Device{ID: "box", Reachable: true}, assistantwire.Device{ID: "server", Online: true})
		}, http.StatusConflict, "assistant-machine_handoff.computers"},
		{"no to-do book", func(h *fakeHost) { h.todosErr = errTodos }, http.StatusServiceUnavailable, ""},
		{"no main conversation", func(h *fakeHost) { h.mainErr = errors.New("no main") }, http.StatusServiceUnavailable, "assistant-machine_handoff.main_unavailable"},
		{"the feed unwritable", func(h *fakeHost) { h.appendErr = errors.New("full") }, http.StatusServiceUnavailable, "assistant-machine_handoff.unavailable"},
	} {
		h, _ := newHost(t)
		tc.setup(h)
		item, status, err := New(h).enqueueMachineHandoff(context.Background(), request("a1"))
		if status != tc.status || err == nil || errKey(err) != tc.key || !reflect.DeepEqual(item, assistantwire.FeedItem{}) {
			t.Errorf("%s: item %+v status %d err %v, want %d %q", tc.name, item, status, err, tc.status, tc.key)
		}
		if tc.name == "no to-do book" && !errors.Is(err, errTodos) {
			t.Errorf("%s: err %v, want the Host's", tc.name, err)
		}
		if len(h.wake) != 0 || len(h.feed) != 0 {
			t.Errorf("%s: a refused request woke the loop or was saved", tc.name)
		}
	}
	h, _ := newHost(t)
	h.mainErr = errors.New("no main")
	_, _, _ = New(h).enqueueMachineHandoff(context.Background(), request("a1"))
	if logs := h.Logs(); len(logs) != 1 || logs[0] != "machine handoff: main conversation: no main" {
		t.Fatalf("logs %q", logs)
	}
}

// savedRow saves job as a feed row of the main conversation and returns it.
func savedRow(t *testing.T, h *fakeHost, at time.Time, job assistantwire.MachineHandoffJob) db.FeedRow {
	raw, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	row := db.FeedRow{ID: "machine_handoff_r1", Conversation: "m1", At: at, Kind: assistantwire.MachineHandoffFeedKind, Body: raw}
	h.feed[row.ID] = assistantwire.FeedItem{ID: row.ID, Conversation: row.Conversation, At: row.At, Kind: row.Kind, Body: raw}
	return row
}

func TestAdvanceMovesEachAgentAndTellsTheApps(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	h.execute = func(todoID string) (*assistantwire.TodoContextHandoff, string, error) {
		if todoID == "t1" {
			return &assistantwire.TodoContextHandoff{DeliveryStatus: assistantwire.TodoHandoffDeliveryAccepted, TargetSession: "new1"}, "", nil
		}
		return &assistantwire.TodoContextHandoff{DeliveryStatus: assistantwire.TodoHandoffDeliveryRejected}, "missing_workspace", errors.New("no workspace")
	}
	at := time.Now().Add(-time.Hour).UTC()
	row := savedRow(t, h, at, assistantwire.MachineHandoffJob{
		SourceMachineID: "box", TargetMachineID: "server", Total: 3,
		Items: []assistantwire.MachineHandoffItem{
			{SessionID: "a1", TodoID: "t1", State: assistantwire.MachineHandoffItemStateQueued},
			{SessionID: "a2", TodoID: "t2", State: assistantwire.MachineHandoffItemStateQueued},
			{SessionID: "a3", State: assistantwire.MachineHandoffItemStateFailed, Reason: assistantwire.MachineHandoffReasonAgentChanged},
		},
	})
	before := time.Now()
	New(h).advanceMachineHandoff(ctx, st, row)
	if len(h.executes) != 2 {
		t.Fatalf("handoffs %+v", h.executes)
	}
	for i, e := range h.executes {
		todo, session := fmt.Sprintf("t%d", i+1), fmt.Sprintf("a%d", i+1)
		if e.todoID != todo || e.opID != fmt.Sprintf("machine_handoff_r1-%d", i) || e.target != "server" ||
			e.source != (assistantwire.SessionRef{MachineID: "box", SessionID: session}) ||
			e.deadline.Before(before.Add(8*time.Minute)) || e.deadline.After(time.Now().Add(8*time.Minute)) {
			t.Errorf("handoff %d: %+v", i, e)
		}
		moving := e.job.Items[i]
		if moving.State != assistantwire.MachineHandoffItemStateMoving || moving.AttemptUntil.Before(before.Add(9*time.Minute)) ||
			moving.AttemptUntil.After(time.Now().Add(9*time.Minute)) || moving.AttemptUntil.Location() != time.UTC {
			t.Errorf("handoff %d ran on a job saved as %+v", i, moving)
		}
	}
	want := assistantwire.MachineHandoffJob{
		SourceMachineID: "box", TargetMachineID: "server", State: assistantwire.MachineHandoffStateFinished, Total: 3, Moved: 1, Failed: 2,
		Items: []assistantwire.MachineHandoffItem{
			{SessionID: "a1", TodoID: "t1", State: assistantwire.MachineHandoffItemStateMoved, TargetSessionID: "new1"},
			{SessionID: "a2", TodoID: "t2", State: assistantwire.MachineHandoffItemStateFailed, Reason: assistantwire.MachineHandoffReasonWorkspaceUnavailable},
			{SessionID: "a3", State: assistantwire.MachineHandoffItemStateFailed, Reason: assistantwire.MachineHandoffReasonAgentChanged},
		},
	}
	saved := h.feed[row.ID]
	if got := decodeJob(t, saved.Body); !reflect.DeepEqual(got, want) {
		t.Fatalf("saved %+v, want %+v", got, want)
	}
	// Each step is saved and told to the apps whole: the first agent moving, then moved, the second moving, then
	// failed. A handoff runs on the job saved just before it; an attempt's deadline is the one checked above.
	queued := assistantwire.MachineHandoffItem{SessionID: "a2", TodoID: "t2", State: assistantwire.MachineHandoffItemStateQueued}
	pending := func(moved int, first, second assistantwire.MachineHandoffItem) assistantwire.MachineHandoffJob {
		return assistantwire.MachineHandoffJob{
			SourceMachineID: "box", TargetMachineID: "server", State: assistantwire.MachineHandoffStatePending, Total: 3, Moved: moved, Failed: 1,
			Items: []assistantwire.MachineHandoffItem{first, second, want.Items[2]},
		}
	}
	steps := []assistantwire.MachineHandoffJob{
		pending(0, assistantwire.MachineHandoffItem{SessionID: "a1", TodoID: "t1", State: assistantwire.MachineHandoffItemStateMoving,
			AttemptUntil: h.executes[0].job.Items[0].AttemptUntil}, queued),
		pending(1, want.Items[0], queued),
		pending(1, want.Items[0], assistantwire.MachineHandoffItem{SessionID: "a2", TodoID: "t2", State: assistantwire.MachineHandoffItemStateMoving,
			AttemptUntil: h.executes[1].job.Items[1].AttemptUntil}),
		want,
	}
	if len(h.broadcasts) != len(steps) {
		t.Fatalf("broadcasts %+v", h.broadcasts)
	}
	for i, job := range steps {
		body, err := json.Marshal(job)
		if err != nil {
			t.Fatal(err)
		}
		told := broadcast{"m1", assistantwire.FeedItem{ID: row.ID, Conversation: "m1", At: at, Kind: assistantwire.MachineHandoffFeedKind, Body: body}}
		if !reflect.DeepEqual(h.broadcasts[i], told) {
			t.Errorf("broadcast %d: %+v (%s), want %+v (%s)", i, h.broadcasts[i], h.broadcasts[i].item.Body, told, body)
		}
		if i%2 == 0 && !reflect.DeepEqual(h.executes[i/2].job, job) {
			t.Errorf("handoff %d ran on the job %+v, want %+v", i/2, h.executes[i/2].job, job)
		}
	}
	if logs := h.Logs(); len(logs) != 1 || logs[0] != "machine handoff machine_handoff_r1 item 1: no workspace" {
		t.Fatalf("logs %q", logs)
	}
}

func TestAdvanceWaitsForTheSourceADay(t *testing.T) {
	ctx := context.Background()
	for _, devices := range [][]assistantwire.Device{
		{{ID: "box", Online: true}, {ID: "server", Reachable: true}},
		{{ID: "server", Reachable: true}},
	} {
		h, st := newHost(t)
		h.SetDevices(devices...)
		h.execute = func(string) (*assistantwire.TodoContextHandoff, string, error) {
			t.Fatal("a handoff started while the source was away")
			return nil, "", nil
		}
		job := assistantwire.MachineHandoffJob{
			SourceMachineID: "box", TargetMachineID: "server", Total: 2,
			Items: []assistantwire.MachineHandoffItem{
				{SessionID: "a1", TodoID: "t1", State: assistantwire.MachineHandoffItemStateQueued},
				{SessionID: "a2", TodoID: "t2", State: assistantwire.MachineHandoffItemStateWaitingForSource},
			},
		}
		row := savedRow(t, h, time.Now().Add(-23*time.Hour), job)
		New(h).advanceMachineHandoff(ctx, st, row)
		job.Items[0].State, job.State = assistantwire.MachineHandoffItemStateWaitingForSource, assistantwire.MachineHandoffStatePending
		if got := decodeJob(t, h.feed[row.ID].Body); !reflect.DeepEqual(got, job) || len(h.broadcasts) != 1 {
			t.Fatalf("saved %+v, want %+v; %d broadcasts", got, job, len(h.broadcasts))
		}

		row = savedRow(t, h, time.Now().Add(-machineHandoffWait), job)
		New(h).advanceMachineHandoff(ctx, st, row)
		for i := range job.Items {
			job.Items[i].State, job.Items[i].Reason = assistantwire.MachineHandoffItemStateFailed, assistantwire.MachineHandoffReasonSourceUnavailable
		}
		job.Failed, job.State = 2, assistantwire.MachineHandoffStateFinished
		if got := decodeJob(t, h.feed[row.ID].Body); !reflect.DeepEqual(got, job) || len(h.broadcasts) != 3 {
			t.Fatalf("after a day: saved %+v, want %+v; %d broadcasts", got, job, len(h.broadcasts))
		}
	}
}

func TestAdvanceLeavesALiveAttemptAndSettlesAnExpiredOne(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	h.execute = func(string) (*assistantwire.TodoContextHandoff, string, error) {
		t.Fatal("an attempt started again")
		return nil, "", nil
	}
	job := assistantwire.MachineHandoffJob{
		SourceMachineID: "box", TargetMachineID: "server", Total: 2,
		Items: []assistantwire.MachineHandoffItem{
			{SessionID: "a1", TodoID: "t1", State: assistantwire.MachineHandoffItemStateMoving, AttemptUntil: time.Now().Add(time.Minute).UTC()},
			{SessionID: "a2", TodoID: "t2", State: assistantwire.MachineHandoffItemStateMoving, AttemptUntil: time.Now().Add(-time.Minute).UTC()},
		},
	}
	row := savedRow(t, h, time.Now(), job)
	New(h).advanceMachineHandoff(ctx, st, row)
	if !bytes.Equal(h.feed[row.ID].Body, row.Body) || len(h.broadcasts) != 0 || len(h.byOpAsked) != 0 {
		t.Fatalf("a live attempt was touched: %s, %d broadcasts, asked %v", h.feed[row.ID].Body, len(h.broadcasts), h.byOpAsked)
	}

	job.Items[0].AttemptUntil = time.Now().Add(-time.Minute).UTC()
	row = savedRow(t, h, time.Now(), job)
	h.byOp["t1 machine_handoff_r1-0"] = &assistantwire.TodoContextHandoff{DeliveryStatus: assistantwire.TodoHandoffDeliveryAccepted, TargetSession: "new1"}
	New(h).advanceMachineHandoff(ctx, st, row)
	want := assistantwire.MachineHandoffJob{
		SourceMachineID: "box", TargetMachineID: "server", State: assistantwire.MachineHandoffStateFinished, Total: 2, Moved: 1, Unconfirmed: 1,
		Items: []assistantwire.MachineHandoffItem{
			{SessionID: "a1", TodoID: "t1", State: assistantwire.MachineHandoffItemStateMoved, TargetSessionID: "new1"},
			{SessionID: "a2", TodoID: "t2", State: assistantwire.MachineHandoffItemStateUnconfirmed},
		},
	}
	if got := decodeJob(t, h.feed[row.ID].Body); !reflect.DeepEqual(got, want) ||
		!reflect.DeepEqual(h.byOpAsked, []string{"t1 machine_handoff_r1-0", "t2 machine_handoff_r1-1"}) {
		t.Fatalf("saved %+v, want %+v; asked %v", got, want, h.byOpAsked)
	}

	h.byOpErr = errors.New("unreadable")
	row = savedRow(t, h, time.Now(), job)
	New(h).advanceMachineHandoff(ctx, st, row)
	if !bytes.Equal(h.feed[row.ID].Body, row.Body) {
		t.Fatalf("an unreadable handoff settled the attempt: %s", h.feed[row.ID].Body)
	}
}

func TestFinishItemReadsTheHandoffAndItsCode(t *testing.T) {
	accepted := &assistantwire.TodoContextHandoff{DeliveryStatus: assistantwire.TodoHandoffDeliveryAccepted, TargetSession: "new1"}
	rejected := &assistantwire.TodoContextHandoff{DeliveryStatus: assistantwire.TodoHandoffDeliveryRejected, TargetSession: "new1"}
	failed := func(reason assistantwire.MachineHandoffReason) assistantwire.MachineHandoffItem {
		return assistantwire.MachineHandoffItem{SessionID: "a1", State: assistantwire.MachineHandoffItemStateFailed, Reason: reason}
	}
	unconfirmed := assistantwire.MachineHandoffItem{SessionID: "a1", State: assistantwire.MachineHandoffItemStateUnconfirmed}
	type finish struct {
		h    *assistantwire.TodoContextHandoff
		code string
		want assistantwire.MachineHandoffItem
	}
	cases := []finish{
		{accepted, "machine_offline", assistantwire.MachineHandoffItem{SessionID: "a1", State: assistantwire.MachineHandoffItemStateMoved, TargetSessionID: "new1"}},
		{nil, "prior_unconfirmed", unconfirmed},
		{rejected, "prior_unconfirmed", unconfirmed},
		{nil, "interrupted", unconfirmed},
		{&assistantwire.TodoContextHandoff{DeliveryStatus: assistantwire.TodoHandoffDeliveryPending}, "", unconfirmed},
		{&assistantwire.TodoContextHandoff{DeliveryStatus: assistantwire.TodoHandoffDeliveryUnknown}, "", unconfirmed},
		{rejected, "interrupted", failed(assistantwire.MachineHandoffReasonStartFailed)},
		{nil, "", failed(assistantwire.MachineHandoffReasonStartFailed)},
		{nil, "something_new", failed(assistantwire.MachineHandoffReasonStartFailed)},
	}
	for reason, codes := range map[assistantwire.MachineHandoffReason][]string{
		assistantwire.MachineHandoffReasonAgentChanged:         {"source_changed", "todo_not_found"},
		assistantwire.MachineHandoffReasonAgentNeedsAttention:  {"unresolved_approval", "handoff_in_progress", "handoff_blocked"},
		assistantwire.MachineHandoffReasonSourceUnavailable:    {"workspace_not_quiescent"},
		assistantwire.MachineHandoffReasonWorkspaceUnavailable: {"missing_workspace", "invalid_workspace", "workspace_unavailable"},
		assistantwire.MachineHandoffReasonTargetUnavailable: {"machine_offline", "unknown_machine", "launcher_out_of_scope", "invalid_launcher",
			"launcher_unavailable", "readonly_unsupported", "unsupported_launch_modes", "launcher_unhealthy"},
	} {
		for _, code := range codes {
			cases = append(cases, finish{rejected, code, failed(reason)}, finish{nil, code, failed(reason)})
		}
	}
	for _, tc := range cases {
		item := assistantwire.MachineHandoffItem{SessionID: "a1", State: assistantwire.MachineHandoffItemStateMoving, AttemptUntil: time.Now()}
		finishMachineHandoffItem(&item, tc.h, tc.code)
		if !reflect.DeepEqual(item, tc.want) {
			t.Errorf("handoff %+v, code %q: %+v, want %+v", tc.h, tc.code, item, tc.want)
		}
	}
}

func TestSaveStepCountsAndKeepsAChangedRow(t *testing.T) {
	ctx := context.Background()
	h, st := newHost(t)
	job := assistantwire.MachineHandoffJob{Total: 2, Moved: 2, Items: []assistantwire.MachineHandoffItem{
		{SessionID: "a1", State: assistantwire.MachineHandoffItemStateMoved},
		{SessionID: "a2", State: assistantwire.MachineHandoffItemStateQueued},
	}}
	row := savedRow(t, h, time.Now(), job)
	c := New(h)
	if !c.saveMachineHandoffStep(ctx, st, &row, &job) || job.Moved != 1 || job.State != assistantwire.MachineHandoffStatePending ||
		!bytes.Equal(row.Body, h.feed[row.ID].Body) || len(h.broadcasts) != 1 {
		t.Fatalf("saved %v, job %+v, row %s, %d broadcasts", row.Body, job, h.feed[row.ID].Body, len(h.broadcasts))
	}
	told := broadcast{"m1", assistantwire.FeedItem{ID: "machine_handoff_r1", Conversation: "m1", At: row.At, Kind: assistantwire.MachineHandoffFeedKind, Body: h.feed[row.ID].Body}}
	if !reflect.DeepEqual(h.broadcasts[0], told) {
		t.Fatalf("broadcast %+v, want %+v", h.broadcasts[0], told)
	}
	stale := row
	stale.Body = json.RawMessage(`{}`)
	if c.saveMachineHandoffStep(ctx, st, &stale, &job) || string(stale.Body) != `{}` || len(h.broadcasts) != 1 {
		t.Fatalf("a row another manager changed was saved over: %s, %d broadcasts", stale.Body, len(h.broadcasts))
	}
	st.updateErr = errors.New("down")
	if c.saveMachineHandoffStep(ctx, st, &row, &job) || len(h.broadcasts) != 1 {
		t.Fatal("a failed update counted as saved")
	}
	if logs := h.Logs(); len(logs) != 1 || logs[0] != "machine handoff machine_handoff_r1: update: down" {
		t.Fatalf("logs %q", logs)
	}
}

// The loop runs in a synctest bubble: synctest.Wait returns once it is blocked on its wake channel, its ticker or its
// context, so each step is read without sleeping and the 15-second ticker never fires on its own.
func TestLoopRunsThePendingJobsWhenWoken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, st := newHost(t)
		locked := func(read func()) {
			h.mu.Lock()
			defer h.mu.Unlock()
			read()
		}
		h.SetStore(&platformtest.MemStore{})
		done := make(chan struct{})
		go func() { New(h).Loop(t.Context()); close(done) }()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("the loop did not return on a store without handoffs")
		}

		h.SetStore(st)
		h.SetDevices(assistantwire.Device{ID: "server", Reachable: true})
		row := savedRow(t, h, time.Now(), assistantwire.MachineHandoffJob{SourceMachineID: "box", TargetMachineID: "server", Total: 1,
			Items: []assistantwire.MachineHandoffItem{{SessionID: "a1", TodoID: "t1", State: assistantwire.MachineHandoffItemStateQueued}}})
		st.pending = func() []db.FeedRow {
			r := row
			r.Body = h.feed[row.ID].Body
			return []db.FeedRow{r}
		}
		st.pendingErr = errors.New("partly read")
		ctx, cancel := context.WithCancel(t.Context())
		done = make(chan struct{})
		go func() { New(h).Loop(ctx); close(done) }()
		synctest.Wait()
		locked(func() {
			if len(h.broadcasts) != 1 || st.pendings != 1 {
				t.Fatalf("the loop did not advance the pending job: %d broadcasts, %d reads", len(h.broadcasts), st.pendings)
			}
		})
		h.wake <- struct{}{}
		synctest.Wait()
		locked(func() {
			if st.pendings != 2 {
				t.Fatalf("the loop did not read the jobs again when woken: %d reads", st.pendings)
			}
		})
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("the loop did not stop with its context")
		}
		if got := decodeJob(t, h.feed[row.ID].Body).Items[0].State; got != assistantwire.MachineHandoffItemStateWaitingForSource || len(h.broadcasts) != 1 {
			t.Fatalf("item %s, %d broadcasts", got, len(h.broadcasts))
		}
		if logs := h.Logs(); len(logs) != 2 || logs[0] != "machine handoff: load pending: partly read" {
			t.Fatalf("logs %q", logs)
		}
	})
}
