package spaceclose

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The archive-and-close outcomes the root hands New (agent_archive_close.go's), and its list timeout.
const (
	testClosed     = "closed"
	testNotRunning = "not_running"
	testFailed     = "failed"
	// testListTimeout is the list read's bound the tests hand New.
	testListTimeout = time.Second
)

// refusal is the fake's archive refusal, read by ArchiveRefusal as the root reads its agentArchiveError.
type refusal struct {
	status int
	code   string
}

func (r *refusal) Error() string { return fmt.Sprintf("refused %d %s", r.status, r.code) }

// closeAnswer is what the fake's ArchiveAndClose answers for one session.
type closeAnswer struct {
	outcome, reasonKey, detail string
	err                        error
}

// nodeCall is one Call the component made: the machine, the method and its params, whole.
type nodeCall struct {
	machine, method string
	params          map[string]any
}

// archiveOp is one ArchiveAndClose or SetAgentArchive the component made, with the archive source its ctx carried.
type archiveOp struct {
	op, machine, id string
	archived        bool
	source          proto.ArchiveSource
}

type sourceKey struct{}

// fakeHost answers the space close's Host from fixed rows and answers, and records every call it gets, whole.
type fakeHost struct {
	mu  sync.Mutex
	mux *http.ServeMux

	machines   map[string]string // the id a request names -> the machine's own id
	lists      [][]proto.Session // ArchivedInventory's answers, in turn; the last one repeats
	listErr    error
	archiveBsy map[string]bool // AgentArchiveBusy, by session id
	closeBsy   map[string]bool // AgentCloseBusy, by session id
	closes     map[string]closeAnswer
	sets       map[string]error
	node       map[string]func(params map[string]any) (any, error)
	onClose    func() // runs, under the fake's lock, at each ArchiveAndClose
	// arrived, when set, hears of each ArchiveAndClose as it starts, and release then holds it until the test closes
	// release, which the test does on every path; most is the most that were in flight at once.
	arrived        chan<- struct{}
	release        <-chan struct{}
	inFlight, most int

	kept
}

// kept is everything the fake records, for a test to compare whole: every call that reads the list, calls the node,
// changes the archive, publishes, logs, answers an error or reads a request's archive source.
type kept struct {
	reads     []string // the machine of each ArchivedInventory, marked when the list timeout did not bound it
	calls     []nodeCall
	ops       []archiveOp
	published []string
	logs      []string
	written   []error // WriteAgentArchiveError's errors
	requested []proto.ArchiveSource
}

// take is what the fake recorded since the last take; it starts again from nothing.
func (h *fakeHost) take() kept {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := h.kept
	h.kept = kept{}
	return k
}

// byID is k with its archive operations in the order of their session ids, for the confirmation's, which run at once.
func (k kept) byID() kept {
	k.ops = slices.Clone(k.ops)
	slices.SortStableFunc(k.ops, func(a, b archiveOp) int { return strings.Compare(a.id, b.id) })
	return k
}

func sameKept(t *testing.T, got, want kept) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the fake kept %+v\nwant %+v", got, want)
	}
}

func newFakeHost() *fakeHost {
	return &fakeHost{mux: http.NewServeMux(), machines: map[string]string{"mac": "mac"}, archiveBsy: map[string]bool{},
		closeBsy: map[string]bool{}, closes: map[string]closeAnswer{}, sets: map[string]error{},
		node: map[string]func(map[string]any) (any, error){}}
}

func (h *fakeHost) Handle(pattern string, fn http.HandlerFunc) { h.mux.HandleFunc(pattern, fn) }

func (h *fakeHost) Call(_ context.Context, device, method string, params, out any) error {
	p, _ := params.(map[string]any)
	h.mu.Lock()
	h.calls = append(h.calls, nodeCall{machine: device, method: method, params: p})
	answer := h.node[method]
	h.mu.Unlock()
	if answer == nil {
		return errors.New("no such method")
	}
	v, err := answer(p)
	if err != nil {
		return err
	}
	raw, _ := json.Marshal(v)
	return json.Unmarshal(raw, out)
}

func (h *fakeHost) Logf(format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.logs = append(h.logs, fmt.Sprintf(format, args...))
}

func (h *fakeHost) MachineID(id string) (string, bool) {
	m, ok := h.machines[id]
	return m, ok
}

func (h *fakeHost) ArchivedInventory(ctx context.Context, machine string) ([]proto.Session, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// A read the list's timeout does not bound is recorded as such.
	if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > testListTimeout {
		machine += " (unbounded)"
	}
	h.reads = append(h.reads, machine)
	if h.listErr != nil {
		return nil, false, h.listErr
	}
	rows := h.lists[0]
	if len(h.lists) > 1 {
		h.lists = h.lists[1:]
	}
	return rows, true, nil
}

func (h *fakeHost) AgentArchiveBusy(row proto.Session) bool { return h.archiveBsy[row.SessionID] }
func (h *fakeHost) AgentCloseBusy(row proto.Session) bool   { return h.closeBsy[row.SessionID] }

func sourceOf(ctx context.Context) proto.ArchiveSource {
	src, _ := ctx.Value(sourceKey{}).(proto.ArchiveSource)
	return src
}

func (h *fakeHost) ArchiveAndClose(ctx context.Context, machine, id string) (string, string, string, error) {
	h.mu.Lock()
	h.inFlight++
	h.most = max(h.most, h.inFlight)
	arrived, release := h.arrived, h.release
	h.mu.Unlock()
	if arrived != nil {
		arrived <- struct{}{}
		<-release
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.inFlight--
	h.ops = append(h.ops, archiveOp{op: "archive_close", machine: machine, id: id, archived: true, source: sourceOf(ctx)})
	if h.onClose != nil {
		h.onClose()
	}
	a := h.closes[id]
	return a.outcome, a.reasonKey, a.detail, a.err
}

func (h *fakeHost) ArchiveRefusal(err error) (int, string, bool) {
	var r *refusal
	if !errors.As(err, &r) {
		return 0, "", false
	}
	return r.status, r.code, true
}

func (h *fakeHost) SetAgentArchive(ctx context.Context, machine, id string, archived bool) (proto.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.ops = append(h.ops, archiveOp{op: "set", machine: machine, id: id, archived: archived, source: sourceOf(ctx)})
	return proto.Session{MachineID: machine, SessionID: id}, h.sets[id]
}

func (h *fakeHost) WriteAgentArchiveError(w http.ResponseWriter, err error) {
	h.mu.Lock()
	h.written = append(h.written, err)
	h.mu.Unlock()
	http.Error(w, "archive error", http.StatusTeapot)
}

func (h *fakeHost) PublishList(machine string) []proto.Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.published = append(h.published, machine)
	return nil
}

func (h *fakeHost) RequestArchiveSource(r *http.Request, kind proto.ArchiveSourceKind, action proto.ArchiveSourceAction) context.Context {
	src := proto.ArchiveSource{Kind: kind, Action: action, Device: r.Header.Get(assistantwire.DeviceNameHeader)}
	h.mu.Lock()
	h.requested = append(h.requested, src)
	h.mu.Unlock()
	return context.WithValue(r.Context(), sourceKey{}, src)
}

func (h *fakeHost) EnsureArchiveSource(ctx context.Context, kind proto.ArchiveSourceKind, action proto.ArchiveSourceAction) context.Context {
	if _, ok := ctx.Value(sourceKey{}).(proto.ArchiveSource); ok {
		return ctx
	}
	return context.WithValue(ctx, sourceKey{}, proto.ArchiveSource{Kind: kind, Action: action})
}

func newTestClose(h *fakeHost) (*Component, *Book) {
	b := &Book{}
	return New(h, b, testListTimeout, testClosed, testNotRunning, testFailed), b
}

// row is a listed Agent of herdr workspace w1 on mac: running unless offline says otherwise.
func row(id string, edit func(*proto.Session)) proto.Session {
	r := proto.Session{MachineID: "mac", SessionID: id, Title: "t-" + id, Cwd: "/code/app", SpaceKind: spaceCloseHerdr,
		SpaceID: "w1", WorkspaceID: "w1", Status: proto.StatusIdle, State: proto.StateIdle}
	if edit != nil {
		edit(&r)
	}
	return r
}

func offline(r *proto.Session) {
	r.Status, r.WorkspaceID, r.SpaceID, r.SpaceKind = proto.StatusOffline, "", "", ""
}

var en i18n.Lang

func TestSpaceCloseTokensExpire(t *testing.T) {
	var b Book
	now := time.Now().UTC()
	token, expires := b.plan(spaceClosePlan{machine: "mac", sessions: []string{"a1"}, expires: now.Add(spaceCloseTTL)}, now)
	if !expires.Equal(now.Add(spaceCloseTTL)) {
		t.Fatalf("expires %v", expires)
	}
	if _, err := b.take(token, "pc", now); err == nil {
		t.Fatal("a token spent on another machine")
	}
	if _, err := b.take(token, "mac", now.Add(spaceCloseTTL)); err == nil {
		t.Fatal("an expired token spent")
	}
	undo, _ := b.undo(spaceCloseUndo{machine: "mac", sessions: []string{"a1"}, expires: now.Add(spaceCloseTTL)}, now)
	if _, err := b.takeUndo(undo, "mac", now.Add(spaceCloseTTL-time.Second)); err != nil {
		t.Fatalf("undo inside its ten minutes: %v", err)
	}
}

// An undo token past its ten minutes is dropped at the book's next use, and so is a preview's.
func TestExpiredTokensAreSwept(t *testing.T) {
	var b Book
	now := time.Now().UTC()
	b.plan(spaceClosePlan{machine: "mac", expires: now.Add(time.Minute)}, now)
	b.undo(spaceCloseUndo{machine: "mac", expires: now.Add(time.Minute)}, now)
	kept, _ := b.undo(spaceCloseUndo{machine: "mac", expires: now.Add(2 * time.Minute)}, now)
	b.sweepLocked(now.Add(time.Minute))
	if len(b.plans) != 0 || len(b.undos) != 1 || b.undos[kept].machine != "mac" {
		t.Fatalf("plans %v undos %v", b.plans, b.undos)
	}
}

func TestPreviewSaysWhatHappensToEachAgent(t *testing.T) {
	h := newFakeHost()
	h.lists = [][]proto.Session{{row("a1", nil), row("a2", offline), row("old", func(r *proto.Session) { r.Archived = true }),
		row("conv", func(r *proto.Session) { r.Assistant = true })}}
	c, b := newTestClose(h)
	now := time.Now().UTC()
	// The ids are trimmed and each is kept once; one the list lacks, one archived already and one of Persona's own
	// conversations are gone.
	out, err := c.previewSpaceClose(context.Background(), en, "mac",
		spaceCloseRequest{Sessions: []string{" a1", "a1", "a2", "", "old", "conv", "missing"}}, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []spaceCloseAgent{{SessionID: "a1", Title: "t-a1", Outcome: WillClose}, {SessionID: "a2", Title: "t-a2", Outcome: WillArchive},
		{SessionID: "old", Title: "t-old", Outcome: spaceCloseGone}, {SessionID: "conv", Title: "t-conv", Outcome: spaceCloseGone},
		{SessionID: "missing", Outcome: spaceCloseGone}}
	if !out.Ready || out.Token == "" || !out.ExpiresAt.Equal(now.Add(spaceCloseTTL)) || out.Workspace != nil || !reflect.DeepEqual(out.Agents, want) {
		t.Fatalf("preview %+v", out)
	}
	if p := b.plans[out.Token]; !reflect.DeepEqual(p, spaceClosePlan{machine: "mac", sessions: []string{"a1", "a2"}, expires: now.Add(spaceCloseTTL)}) {
		t.Fatalf("plan %+v", p)
	}
	// A preview only reads the list.
	sameKept(t, h.take(), kept{reads: []string{"mac"}})
}

func TestPreviewSaysWhyABusyAgentBlocksIt(t *testing.T) {
	h := newFakeHost()
	h.lists = [][]proto.Session{{row("waits", func(r *proto.Session) { r.Status = proto.StatusBlocked }),
		row("asks", func(r *proto.Session) { r.State = proto.StateNeedsYou }), row("pending", func(r *proto.Session) { r.PendingInteractions = 1 }),
		row("loop", nil), row("works", nil)}}
	for _, id := range []string{"waits", "asks", "pending", "loop", "works"} {
		h.closeBsy[id] = true
	}
	h.archiveBsy["works"] = true
	c, b := newTestClose(h)
	out, err := c.previewSpaceClose(context.Background(), en, "mac", spaceCloseRequest{Sessions: []string{"waits", "asks", "pending", "loop", "works"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	waiting, keeps, working := i18n.T(en, "hub-space_close.agent_waiting"), i18n.T(en, "hub-space_close.agent_keeps"), i18n.T(en, "hub-space_close.agent_working")
	want := []spaceCloseAgent{{SessionID: "waits", Title: "t-waits", Outcome: Blocked, Reason: waiting},
		{SessionID: "asks", Title: "t-asks", Outcome: Blocked, Reason: waiting}, {SessionID: "pending", Title: "t-pending", Outcome: Blocked, Reason: waiting},
		{SessionID: "loop", Title: "t-loop", Outcome: Blocked, Reason: keeps}, {SessionID: "works", Title: "t-works", Outcome: Blocked, Reason: working}}
	if out.Ready || out.Token != "" || !out.ExpiresAt.IsZero() || !reflect.DeepEqual(out.Agents, want) || len(b.plans) != 0 {
		t.Fatalf("busy preview %+v, plans %v", out, b.plans)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac"}})
	// Nothing to act on is not ready either.
	h.lists = [][]proto.Session{{row("old", func(r *proto.Session) { r.Archived = true })}}
	out, err = c.previewSpaceClose(context.Background(), en, "mac", spaceCloseRequest{Sessions: []string{"old"}}, time.Now())
	if err != nil || out.Ready || out.Token != "" || len(b.plans) != 0 {
		t.Fatalf("nothing to close: %+v %v", out, err)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac"}})
}

func TestPreviewReadsTheWorkspace(t *testing.T) {
	h := newFakeHost()
	h.lists = [][]proto.Session{{row("a1", nil), row("a2", func(r *proto.Session) { r.Cwd, r.WorkspaceCwd = "/code/app/sub", "/code/app" })}}
	h.node["worktree.status"] = func(map[string]any) (any, error) {
		return proto.WorktreeStatus{Worktree: true, Branch: "feat", Dirty: 3}, nil
	}
	c, b := newTestClose(h)
	out, err := c.previewSpaceClose(context.Background(), en, "mac", spaceCloseRequest{Sessions: []string{"a1", "a2"}, WorkspaceID: " w1 "}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// The kind comes from the rows when the request names none.
	ws := &spaceCloseWorkspace{WorkspaceID: "w1", Kind: spaceCloseHerdr, Action: WorkspaceClose, Path: "/code/app", Worktree: true, Branch: "feat", Dirty: 3}
	if !out.Ready || !reflect.DeepEqual(out.Workspace, ws) || b.plans[out.Token].workspace != "w1" {
		t.Fatalf("workspace %+v %+v", out, out.Workspace)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac"}, calls: []nodeCall{{"mac", "worktree.status", map[string]any{"cwd": "/code/app"}}}})
	// Another engine's workspace stays open, and its folder is not asked about.
	out, err = c.previewSpaceClose(context.Background(), en, "mac", spaceCloseRequest{Sessions: []string{"a1", "a2"}, WorkspaceID: "w1", Kind: "orca"}, time.Now())
	ws = &spaceCloseWorkspace{WorkspaceID: "w1", Kind: "orca", Action: WorkspaceKeep, Path: "/code/app",
		Reason: i18n.T(en, "hub-space_close.workspace_engine")}
	if err != nil || !out.Ready || !reflect.DeepEqual(out.Workspace, ws) || b.plans[out.Token].workspace != "" {
		t.Fatalf("orca workspace %+v %v", out.Workspace, err)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac"}})
	// A relative path is not the node's to read.
	h.lists = [][]proto.Session{{row("a1", func(r *proto.Session) { r.Cwd = "code/app" })}}
	out, err = c.previewSpaceClose(context.Background(), en, "mac", spaceCloseRequest{Sessions: []string{"a1"}, WorkspaceID: "w1", Kind: "herdr"}, time.Now())
	if err != nil || out.Workspace.Path != "code/app" || out.Workspace.Action != WorkspaceClose {
		t.Fatalf("relative path %+v %v", out.Workspace, err)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac"}})
	// Another workspace's Agent gives the workspace neither its path nor its kind.
	other := row("x", func(r *proto.Session) {
		r.Cwd, r.WorkspaceID, r.SpaceID, r.SpaceKind = "/elsewhere", "w2", "w2", "orca"
	})
	h.lists = [][]proto.Session{{other, row("a1", func(r *proto.Session) { r.Cwd, r.SpaceKind = "", "" })}}
	out, err = c.previewSpaceClose(context.Background(), en, "mac", spaceCloseRequest{Sessions: []string{"a1"}, WorkspaceID: "w1"}, time.Now())
	ws = &spaceCloseWorkspace{WorkspaceID: "w1", Action: WorkspaceKeep, Reason: i18n.T(en, "hub-space_close.workspace_engine")}
	if err != nil || !reflect.DeepEqual(out.Workspace, ws) {
		t.Fatalf("another workspace's row %+v %v", out.Workspace, err)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac"}})
}

func post(t *testing.T, h *fakeHost, mid, role string, body string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/machines/"+mid+"/spaces/close", bytes.NewReader([]byte(body)))
	if role != "" {
		r.Header.Set(assistantwire.RoleHeader, role)
	}
	r.Header.Set(assistantwire.DeviceNameHeader, "Laptop")
	h.mux.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestTheRouteRefusesWhatItCannotDo(t *testing.T) {
	h := newFakeHost()
	h.lists = [][]proto.Session{{row("a1", nil), row("a2", nil)}}
	c, _ := newTestClose(h)
	c.Routes()
	for _, tc := range []struct {
		name, mid, role, body string
		status                int
		code, key             string
	}{
		{"answer-only device", "mac", "answer", `{"preview":true,"sessions":["a1"]}`, http.StatusForbidden, "forbidden", "hub-space_close.forbidden"},
		{"not JSON", "mac", "", `{`, http.StatusBadRequest, "bad_request", "hub-space_close.bad_request"},
		{"unknown machine", "pc", "", `{"preview":true,"sessions":["a1"]}`, http.StatusNotFound, "not_found", "devices-api.unknown_machine"},
		{"preview and token", "mac", "", `{"preview":true,"token":"x","sessions":["a1"]}`, http.StatusBadRequest, "bad_request", "hub-space_close.bad_request"},
		{"token and undo", "mac", "", `{"token":"x","undo_token":"y"}`, http.StatusBadRequest, "bad_request", "hub-space_close.bad_request"},
		{"no Agents", "mac", "full", `{"preview":true}`, http.StatusBadRequest, "bad_request", "hub-space_close.bad_request"},
		{"stale list", "mac", "", `{"preview":true,"sessions":["a1"],"workspace_id":"w1"}`, http.StatusConflict, "space_changed", "hub-space_close.changed"},
		{"unknown token", "mac", "", `{"token":"x"}`, http.StatusGone, "preview_expired", "hub-space_close.expired"},
		{"unknown undo", "mac", "", `{"undo_token":"x"}`, http.StatusGone, "undo_expired", "hub-space_close.undo_expired"},
	} {
		status, body := post(t, h, tc.mid, tc.role, tc.body)
		code, _ := body["code"].(string)
		if msg, _ := body["error"].(string); status != tc.status || code != tc.code || msg != i18n.T(en, tc.key) {
			t.Errorf("%s: %d %+v", tc.name, status, body)
		}
	}
	ids := make([]string, spaceCloseMaxAgents+1)
	for i := range ids {
		ids[i] = fmt.Sprint("s", i)
	}
	raw, _ := json.Marshal(map[string]any{"preview": true, "sessions": ids})
	if status, _ := post(t, h, "mac", "", string(raw)); status != http.StatusBadRequest {
		t.Errorf("too many Agents: %d", status)
	}
	// Only the stale list was read; the unknown token and undo read their request's source first.
	sameKept(t, h.take(), kept{reads: []string{"mac"}, requested: []proto.ArchiveSource{
		{Kind: proto.ArchiveSourceSpaceClose, Action: proto.ArchiveActionSpaceClose, Device: "Laptop"},
		{Kind: proto.ArchiveSourceSpaceClose, Action: proto.ArchiveActionSpaceCloseUndo, Device: "Laptop"}}})
	// A failed read of the list is the archive's error to answer.
	h.listErr = errors.New("no list")
	if status, _ := post(t, h, "mac", "", `{"preview":true,"sessions":["a1"]}`); status != http.StatusTeapot {
		t.Fatalf("list failure: %d", status)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac"}, written: []error{h.listErr}})
}

func TestConfirmAnswersEachAgentsOutcome(t *testing.T) {
	h := newFakeHost()
	ids := []string{"closed", "open", "gone", "busy", "broken", "idle"}
	var rows []proto.Session
	for _, id := range ids {
		rows = append(rows, row(id, nil))
	}
	h.lists = [][]proto.Session{rows, rows}
	h.closes = map[string]closeAnswer{
		"closed": {outcome: testClosed, detail: "bye"},
		"open":   {outcome: "refused", reasonKey: "hub-space_close.agent_keeps", detail: "another tool"},
		"gone":   {err: &refusal{status: http.StatusNotFound}},
		"busy":   {err: &refusal{status: http.StatusConflict, code: "agent_busy"}},
		"broken": {err: errors.New("disk full")},
		"idle":   {outcome: testNotRunning},
	}
	c, b := newTestClose(h)
	now := time.Now().UTC()
	token, _ := b.plan(spaceClosePlan{machine: "mac", sessions: ids, workspace: "w1", expires: now.Add(spaceCloseTTL)}, now)
	out, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []spaceCloseAgent{{SessionID: "closed", Title: "t-closed", Outcome: testClosed, Archived: true, Detail: "bye"},
		{SessionID: "open", Title: "t-open", Outcome: "refused", Archived: true, Reason: i18n.T(en, "hub-space_close.agent_keeps"), Detail: "another tool"},
		{SessionID: "gone", Title: "t-gone", Outcome: spaceCloseGone},
		{SessionID: "busy", Title: "t-busy", Outcome: Blocked, Reason: i18n.T(en, "hub-space_close.agent_keeps")},
		{SessionID: "broken", Title: "t-broken", Outcome: testFailed, Reason: i18n.T(en, "hub-agent_archives.storage")},
		{SessionID: "idle", Title: "t-idle", Outcome: testNotRunning, Archived: true}}
	if !reflect.DeepEqual(out.Agents, want) {
		t.Fatalf("agents %+v", out.Agents)
	}
	// An Agent still open keeps the workspace open, and the node is not asked to close it.
	ws := &spaceCloseWorkspace{WorkspaceID: "w1", Kind: spaceCloseHerdr, Action: WorkspaceKeep, Reason: i18n.T(en, "hub-space_close.workspace_agents_open")}
	if !reflect.DeepEqual(out.Workspace, ws) || h.calls != nil {
		t.Fatalf("workspace %+v, calls %v", out.Workspace, h.calls)
	}
	// Undo restores only what was archived.
	if u := b.undos[out.UndoToken]; out.UndoToken == "" || !out.UndoExpiresAt.Equal(now.Add(spaceCloseTTL)) ||
		!reflect.DeepEqual(u, spaceCloseUndo{machine: "mac", sessions: []string{"closed", "open", "idle"}, expires: now.Add(spaceCloseTTL)}) {
		t.Fatalf("undo %q %+v", out.UndoToken, u)
	}
	// The list was read once; each Agent went through the archive once, under the space close's source; the storage
	// failure was logged; the list was published once; the node was not called.
	sameKept(t, h.take().byID(), kept{reads: []string{"mac"}, ops: closeOps(slices.Sorted(slices.Values(ids))...),
		published: []string{"mac"}, logs: []string{"space close mac/broken: disk full"}})
	if _, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now); err == nil {
		t.Fatal("a token spent twice")
	}
	sameKept(t, h.take(), kept{})
}

// closeOps are the confirmation's archive-and-close of ids on mac, under the space close's own source.
func closeOps(ids ...string) []archiveOp {
	src := proto.ArchiveSource{Kind: proto.ArchiveSourceSpaceClose, Action: proto.ArchiveActionSpaceClose}
	var ops []archiveOp
	for _, id := range ids {
		ops = append(ops, archiveOp{op: "archive_close", machine: "mac", id: id, archived: true, source: src})
	}
	return ops
}

func TestConfirmRefusesWhatChangedSinceThePreview(t *testing.T) {
	h := newFakeHost()
	h.lists = [][]proto.Session{{row("a1", nil), row("a2", nil)}}
	h.closeBsy["a2"] = true
	c, b := newTestClose(h)
	now := time.Now().UTC()
	plan := spaceClosePlan{machine: "mac", sessions: []string{"a1", "a2"}, workspace: "w1", expires: now.Add(spaceCloseTTL)}
	token, _ := b.plan(plan, now)
	if _, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now); !isRefusal(err, http.StatusConflict, "agent_busy") ||
		err.Error() != i18n.Err("hub-space_close.busy").Error() {
		t.Fatalf("busy since the preview: %v", err)
	}
	delete(h.closeBsy, "a2")
	h.lists = [][]proto.Session{{row("a1", nil), row("a2", nil), row("a3", nil)}}
	token, _ = b.plan(plan, now)
	if _, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now); !isRefusal(err, http.StatusConflict, "space_changed") {
		t.Fatalf("joined since the preview: %v", err)
	}
	token, _ = b.plan(plan, now)
	if _, err := c.confirmSpaceClose(context.Background(), en, "pc", token, now); !isRefusal(err, http.StatusGone, "preview_expired") {
		t.Fatalf("another machine's token: %v", err)
	}
	// A list that cannot be read is the archive's error.
	h.listErr = errors.New("no list")
	token, _ = b.plan(plan, now)
	if _, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now); err != h.listErr {
		t.Fatalf("list failure: %v", err)
	}
	// Each confirmation but the other machine's read the list, and none changed anything.
	if len(b.undos) != 0 {
		t.Fatalf("a refused confirmation left an undo: %v", b.undos)
	}
	sameKept(t, h.take(), kept{reads: []string{"mac", "mac", "mac"}})
}

func isRefusal(err error, status int, code string) bool {
	var r *spaceCloseError
	return errors.As(err, &r) && r.status == status && r.code == code
}

// closeAll confirms a plan for a1, a2 and a3 in workspace w1, with the list then as after. None stays open: a1 closes,
// a2 was not running and a3 is gone.
func closeAll(t *testing.T, h *fakeHost, after []proto.Session) *spaceCloseWorkspace {
	t.Helper()
	h.lists = [][]proto.Session{{row("a1", nil), row("a2", nil)}, after}
	h.closes = map[string]closeAnswer{"a1": {outcome: testClosed}, "a2": {outcome: testNotRunning},
		"a3": {err: &refusal{status: http.StatusNotFound}}}
	c, b := newTestClose(h)
	now := time.Now().UTC()
	token, _ := b.plan(spaceClosePlan{machine: "mac", sessions: []string{"a1", "a2", "a3"}, workspace: "w1", expires: now.Add(spaceCloseTTL)}, now)
	out, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now)
	if err != nil {
		t.Fatal(err)
	}
	return out.Workspace
}

// The confirmation closes four Agents at once and no more: each close waits for its node, and a fifth waits for one of
// the four to end.
func TestConfirmClosesFourAgentsAtOnce(t *testing.T) {
	h := newFakeHost()
	ids := []string{"a1", "a2", "a3", "a4", "a5", "a6"}
	var rows []proto.Session
	for _, id := range ids {
		rows = append(rows, row(id, nil))
		h.closes[id] = closeAnswer{outcome: testClosed}
	}
	h.lists = [][]proto.Session{rows}
	arrived, release := make(chan struct{}, len(ids)), make(chan struct{})
	h.arrived, h.release = arrived, release
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	defer free()
	c, b := newTestClose(h)
	now := time.Now().UTC()
	token, _ := b.plan(spaceClosePlan{machine: "mac", sessions: ids, expires: now.Add(spaceCloseTTL)}, now)
	type result struct {
		out spaceCloseDone
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now)
		done <- result{out, err}
	}()
	// Four closes start, and the fake holds each of them...
	for n := range 4 {
		select {
		case <-arrived:
		case <-time.After(10 * time.Second):
			t.Fatalf("%d closes started, want 4", n)
		}
	}
	// ...so a fifth that started now would run beside them.
	select {
	case <-arrived:
		t.Fatal("a fifth close started while four ran")
	case <-time.After(200 * time.Millisecond):
	}
	free()
	var res result
	select {
	case res = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the confirmation did not end once its closes could")
	}
	if res.err != nil {
		t.Fatal(res.err)
	}
	var want []spaceCloseAgent
	for _, id := range ids {
		want = append(want, spaceCloseAgent{SessionID: id, Title: "t-" + id, Outcome: testClosed, Archived: true})
	}
	if !reflect.DeepEqual(res.out.Agents, want) || res.out.Workspace != nil ||
		!reflect.DeepEqual(b.undos[res.out.UndoToken], spaceCloseUndo{machine: "mac", sessions: ids, expires: now.Add(spaceCloseTTL)}) {
		t.Fatalf("confirm %+v", res.out)
	}
	if h.most != 4 {
		t.Fatalf("%d closes at once, want 4", h.most)
	}
	sameKept(t, h.take().byID(), kept{reads: []string{"mac"}, ops: closeOps(ids...), published: []string{"mac"}})
}

func TestConfirmClosesTheWorkspaceLast(t *testing.T) {
	h := newFakeHost()
	h.node["worktree.delete"] = func(p map[string]any) (any, error) {
		if p["preview"] == true {
			return proto.WorktreeDeletePreview{WorkspaceID: "w1", PreviewToken: "node-token"}, nil
		}
		return proto.WorktreeDeleteResult{WorkspaceID: "w1", Removed: true, State: "removed"}, nil
	}
	// The closed Agents left the list's live rows; an archived one and one of another workspace do not hold it open.
	after := []proto.Session{row("a1", func(r *proto.Session) { r.Archived = true }), row("x", func(r *proto.Session) { r.WorkspaceID, r.SpaceID = "w2", "w2" })}
	ws := closeAll(t, h, after)
	if want := (&spaceCloseWorkspace{WorkspaceID: "w1", Kind: spaceCloseHerdr, Action: WorkspaceDone}); !reflect.DeepEqual(ws, want) {
		t.Fatalf("workspace %+v", ws)
	}
	want := []nodeCall{
		{"mac", "worktree.delete", map[string]any{"workspace_id": "w1", "kind": spaceCloseHerdr, "close_only": true, "preview": true}},
		{"mac", "worktree.delete", map[string]any{"workspace_id": "w1", "kind": spaceCloseHerdr, "close_only": true, "preview_token": "node-token"}},
	}
	// The list is read again before the workspace closes; a3, gone, is not logged; the workspace's close is.
	sameKept(t, h.take().byID(), kept{reads: []string{"mac", "mac"}, calls: want, ops: closeOps("a1", "a2", "a3"),
		published: []string{"mac"}, logs: []string{"space close mac: closed workspace w1"}})
}

func TestConfirmKeepsTheWorkspaceWhenItCannotCloseIt(t *testing.T) {
	failed := i18n.T(en, "hub-space_close.workspace_failed")
	keep := func(reason, detail string) *spaceCloseWorkspace {
		return &spaceCloseWorkspace{WorkspaceID: "w1", Kind: spaceCloseHerdr, Action: WorkspaceKeep, Reason: reason, Detail: detail}
	}
	// The node's close is asked for a preview, then confirmed with the node's token.
	preview := nodeCall{"mac", "worktree.delete", map[string]any{"workspace_id": "w1", "kind": spaceCloseHerdr, "close_only": true,
		"preview": true}}
	confirm := nodeCall{"mac", "worktree.delete", map[string]any{"workspace_id": "w1", "kind": spaceCloseHerdr, "close_only": true,
		"preview_token": "node-token"}}
	for _, tc := range []struct {
		name   string
		after  []proto.Session
		listOK bool
		answer func(map[string]any) (any, error)
		want   *spaceCloseWorkspace
		calls  []nodeCall
	}{
		{"an Agent started since", []proto.Session{row("new", nil)}, true, nil, keep(i18n.T(en, "hub-space_close.workspace_busy"), ""), nil},
		{"a live Agent of the space", []proto.Session{row("new", func(r *proto.Session) { r.WorkspaceID = "" })}, true, nil,
			keep(i18n.T(en, "hub-space_close.workspace_busy"), ""), nil},
		{"the list cannot be read", nil, false, nil, keep(failed, ""), nil},
		{"the node's words", nil, true, func(map[string]any) (any, error) {
			return nil, &rpc.Error{Code: "busy", Message: "  the pane is in use  "}
		}, keep(failed, "  the pane is in use  "), []nodeCall{preview}},
		{"an error without words", nil, true, func(map[string]any) (any, error) {
			return nil, &rpc.Error{Code: "busy", Message: " "}
		}, keep(failed, (&rpc.Error{Code: "busy", Message: " "}).Error()), []nodeCall{preview}},
		{"a plain failure", nil, true, func(map[string]any) (any, error) { return nil, errors.New("timeout") }, keep(failed, "timeout"),
			[]nodeCall{preview}},
		{"the close fails", nil, true, func(p map[string]any) (any, error) {
			if p["preview"] == true {
				return proto.WorktreeDeletePreview{PreviewToken: "node-token"}, nil
			}
			return nil, errors.New("pane busy")
		}, keep(failed, "pane busy"), []nodeCall{preview, confirm}},
		{"not removed", nil, true, func(p map[string]any) (any, error) {
			if p["preview"] == true {
				return proto.WorktreeDeletePreview{PreviewToken: "node-token"}, nil
			}
			return proto.WorktreeDeleteResult{Removed: false, State: "kept"}, nil
		}, keep(failed, "kept"), []nodeCall{preview, confirm}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newFakeHost()
			h.node["worktree.delete"] = tc.answer
			if !tc.listOK {
				h.lists = [][]proto.Session{{row("a1", nil), row("a2", nil)}}
				h.closes = map[string]closeAnswer{"a1": {outcome: testClosed}, "a2": {outcome: testClosed}}
				c, b := newTestClose(h)
				now := time.Now().UTC()
				token, _ := b.plan(spaceClosePlan{machine: "mac", sessions: []string{"a1", "a2"}, workspace: "w1", expires: now.Add(spaceCloseTTL)}, now)
				// The list is read before the Agents close, then fails when it is read again for the workspace.
				h.onClose = func() { h.listErr = errors.New("no list") }
				out, err := c.confirmSpaceClose(context.Background(), en, "mac", token, now)
				if err != nil || !reflect.DeepEqual(out.Workspace, tc.want) {
					t.Fatalf("workspace %+v err %v", out.Workspace, err)
				}
				sameKept(t, h.take().byID(), kept{reads: []string{"mac", "mac"}, calls: tc.calls, ops: closeOps("a1", "a2"),
					published: []string{"mac"}})
				return
			}
			ws := closeAll(t, h, tc.after)
			if !reflect.DeepEqual(ws, tc.want) {
				t.Fatalf("workspace %+v", ws)
			}
			// Nothing is logged when the workspace stays open.
			sameKept(t, h.take().byID(), kept{reads: []string{"mac", "mac"}, calls: tc.calls, ops: closeOps("a1", "a2", "a3"),
				published: []string{"mac"}})
		})
	}
}

func TestUndoRestoresWhatTheCloseArchived(t *testing.T) {
	h := newFakeHost()
	h.sets = map[string]error{"gone": &refusal{status: http.StatusNotFound}, "stuck": errors.New("disk full"), "busy": &refusal{status: http.StatusConflict, code: "agent_busy"}}
	c, b := newTestClose(h)
	now := time.Now().UTC()
	token, _ := b.undo(spaceCloseUndo{machine: "mac", sessions: []string{"back", "gone", "stuck", "busy"}, expires: now.Add(spaceCloseTTL)}, now)
	out, err := c.undoSpaceClose(context.Background(), en, "mac", token, now)
	if err != nil {
		t.Fatal(err)
	}
	undoFailed := i18n.T(en, "hub-space_close.undo_failed")
	want := spaceCloseUndone{Restored: []string{"back"}, Failed: []spaceCloseAgent{{SessionID: "gone", Outcome: spaceCloseGone},
		{SessionID: "stuck", Outcome: testFailed, Reason: undoFailed}, {SessionID: "busy", Outcome: testFailed, Reason: undoFailed}}}
	if !reflect.DeepEqual(out, want) {
		t.Fatalf("undo %+v", out)
	}
	src := proto.ArchiveSource{Kind: proto.ArchiveSourceSpaceClose, Action: proto.ArchiveActionSpaceCloseUndo}
	var wantOps []archiveOp
	for _, id := range []string{"back", "gone", "stuck", "busy"} {
		wantOps = append(wantOps, archiveOp{op: "set", machine: "mac", id: id, source: src})
	}
	// The undo restores in the close's order, reads no list, publishes nothing and logs nothing.
	sameKept(t, h.take(), kept{ops: wantOps})
	// Nothing restored still answers an empty list, and the token is spent.
	h.sets = map[string]error{"gone": &refusal{status: http.StatusNotFound}}
	token, _ = b.undo(spaceCloseUndo{machine: "mac", sessions: []string{"gone"}, expires: now.Add(spaceCloseTTL)}, now)
	out, err = c.undoSpaceClose(context.Background(), en, "mac", token, now)
	if err != nil || out.Restored == nil || len(out.Restored) != 0 {
		t.Fatalf("nothing restored: %+v %v", out, err)
	}
	if _, err := c.undoSpaceClose(context.Background(), en, "mac", token, now); !isRefusal(err, http.StatusGone, "undo_expired") {
		t.Fatalf("undo twice: %v", err)
	}
	sameKept(t, h.take(), kept{ops: []archiveOp{{op: "set", machine: "mac", id: "gone", source: src}}})
}

// The route carries each request's archive source, and acts on the machine's own id when a request names the machine
// by another id the fleet resolves to it (one it absorbed).
func TestTheRouteCarriesTheRequestsSource(t *testing.T) {
	h := newFakeHost()
	h.machines["absorbed"] = "mac"
	h.lists = [][]proto.Session{{row("a1", nil)}}
	h.closes = map[string]closeAnswer{"a1": {outcome: testClosed}}
	c, _ := newTestClose(h)
	c.Routes()
	status, preview := post(t, h, "absorbed", "full", `{"preview":true,"sessions":["a1"]}`)
	if status != http.StatusOK || preview["ready"] != true {
		t.Fatalf("preview %d %+v", status, preview)
	}
	// The preview's token is the machine's own, so a confirmation that names it by its own id spends it.
	raw, _ := json.Marshal(map[string]any{"token": preview["token"]})
	status, done := post(t, h, "mac", "", string(raw))
	if status != http.StatusOK || done["undo_token"] == nil {
		t.Fatalf("confirm %d %+v", status, done)
	}
	raw, _ = json.Marshal(map[string]any{"undo_token": done["undo_token"]})
	if status, undone := post(t, h, "absorbed", "", string(raw)); status != http.StatusOK || !reflect.DeepEqual(undone, map[string]any{"restored": []any{"a1"}}) {
		t.Fatalf("undo %d %+v", status, undone)
	}
	closeSrc := proto.ArchiveSource{Kind: proto.ArchiveSourceSpaceClose, Action: proto.ArchiveActionSpaceClose, Device: "Laptop"}
	undoSrc := proto.ArchiveSource{Kind: proto.ArchiveSourceSpaceClose, Action: proto.ArchiveActionSpaceCloseUndo, Device: "Laptop"}
	ops := []archiveOp{{op: "archive_close", machine: "mac", id: "a1", archived: true, source: closeSrc},
		{op: "set", machine: "mac", id: "a1", source: undoSrc}}
	sameKept(t, h.take(), kept{reads: []string{"mac", "mac"}, ops: ops, published: []string{"mac"},
		requested: []proto.ArchiveSource{closeSrc, undoSrc}})
}
