package devices

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// patchedMachine is a machine whose events to the hub are recorded, and whose notes to the node are written to note.
func patchedMachine(t *testing.T) (m *Machine, sent *[]forwarded, notes *noteRec) {
	t.Helper()
	d := New(Options{Hub: &fakeHost{}, Store: newMemStore(), Logf: func(string, ...any) {}})
	sent = &[]forwarded{}
	d.opts.Event = func(_, event string, params json.RawMessage) bool {
		*sent = append(*sent, forwarded{event, bytes.Clone(params)})
		return false
	}
	m = newMachine(d, MachineConfig{ID: "mac", Name: "mac"})
	notes = &noteRec{}
	m.mu.Lock()
	m.peer = rpc.New("m", notes)
	m.mu.Unlock()
	return m, sent, notes
}

type forwarded struct {
	event  string
	params []byte
}

// noteRec is the node's end of the connection: the events the manager writes to it.
type noteRec struct {
	mu    sync.Mutex
	lines []string
}

func (w *noteRec) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lines = append(w.lines, string(b))
	return len(b), nil
}

// resyncs is how many sessions.resync the node was written, once the manager's note writer has had time to write.
func (w *noteRec) resyncs(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		w.mu.Lock()
		got := 0
		for _, l := range w.lines {
			if strings.Contains(l, `"event":"`+nodeproto.EventSessionsResync+`"`) {
				got++
			}
		}
		w.mu.Unlock()
		if got == want || time.Now().After(deadline) {
			if got != want {
				t.Fatalf("%d sessions.resync written, want %d", got, want)
			}
			return
		}
		time.Sleep(5 * time.Millisecond) // sleep-ok: bounded 5ms poll interval while waiting for the note writer; the loop enforces an explicit 5s deadline
	}
}

// nodeLists writes a node's lists as a node with patches does: the first whole, then the rows that changed since the
// last one written and the order when it changed, or now and then the whole list.
type nodeLists struct {
	ids     []string
	rows    map[string][]byte
	patches int
}

// next is the event that turns the manager's copy into list (rows: each session's bytes, in order); full is the list's
// sessions.changed params.
func (n *nodeLists) next(ids []string, rows [][]byte, whole bool) (event string, params, full []byte) {
	full = []byte(`{"sessions":[`)
	for i, r := range rows {
		if i > 0 {
			full = append(full, ',')
		}
		full = append(full, r...)
	}
	full = append(full, "]}"...)
	defer func() {
		n.ids, n.rows = slices.Clone(ids), map[string][]byte{}
		for i, id := range ids {
			n.rows[id] = rows[i]
		}
	}()
	if whole || n.rows == nil {
		n.patches = 0
		return "sessions.changed", full, full
	}
	changed := map[string]json.RawMessage{}
	for i, id := range ids {
		if old, ok := n.rows[id]; !ok || !bytes.Equal(old, rows[i]) {
			changed[id] = rows[i]
		}
	}
	p := map[string]any{"base": n.patches, "rows": changed}
	if !slices.Equal(ids, n.ids) {
		p["order"] = ids
	}
	params, _ = json.Marshal(p)
	n.patches++
	return nodeproto.EventSessionsPatch, params, full
}

// A machine takes a node's patches as the whole lists they make, whatever came before: sessions changed, added,
// removed or moved, whole lists between patches, sessions.revs between lists. The hub gets each as the
// sessions.changed the whole list would have been, byte for byte, and the machine keeps what json.Unmarshal gives for
// it (#18637).
func TestSessionsPatchRebuildsTheList(t *testing.T) {
	m, sent, notes := patchedMachine(t)
	rnd := rand.New(rand.NewPCG(3, 5))
	row := func(id string) []byte {
		b, _ := json.Marshal(proto.Session{SessionID: id, Title: fmt.Sprint("title ", rnd.IntN(3)), Rev: int64(rnd.IntN(3)),
			LastText: strings.Repeat("x", rnd.IntN(40)), Queued: []string{"q"}})
		return b
	}
	var ids []string
	var rows [][]byte
	var nl nodeLists
	var want []proto.Session
	for step := range 400 {
		switch op := rnd.IntN(10); {
		case op < 4 && len(ids) > 0:
			i := rnd.IntN(len(ids))
			rows[i] = row(ids[i])
		case op < 6:
			id := fmt.Sprintf("s%d", rnd.IntN(16))
			if !slices.Contains(ids, id) {
				ids, rows = append(ids, id), append(rows, row(id))
			}
		case op < 7 && len(ids) > 0:
			i := rnd.IntN(len(ids))
			ids, rows = slices.Delete(ids, i, i+1), slices.Delete(rows, i, i+1)
		case op < 8 && len(ids) > 1:
			rnd.Shuffle(len(ids), func(i, j int) { ids[i], ids[j], rows[i], rows[j] = ids[j], ids[i], rows[j], rows[i] })
		case op < 9:
			revs := map[string]int64{fmt.Sprintf("s%d", rnd.IntN(16)): int64(rnd.IntN(9))}
			params, _ := json.Marshal(map[string]any{"revs": revs})
			m.onEvent("sessions.revs", params)
		}
		event, params, full := nl.next(ids, rows, rnd.IntN(8) == 0)
		before := len(*sent)
		m.onEvent(event, params)
		if len(*sent) != before+1 || (*sent)[before].event != "sessions.changed" {
			t.Fatalf("step %d (%s): the hub got %d events, want one sessions.changed", step, event, len(*sent)-before)
		}
		if got := (*sent)[before].params; !bytes.Equal(got, full) {
			t.Fatalf("step %d (%s): the hub got\n%s\nwant\n%s", step, event, got, full)
		}
		var p struct {
			Sessions []proto.Session `json:"sessions"`
		}
		if err := json.Unmarshal(full, &p); err != nil {
			t.Fatal(err)
		}
		for i := range p.Sessions {
			p.Sessions[i].MachineID = "mac"
		}
		want = p.Sessions
		if got := m.sessionList(); !reflect.DeepEqual(got, want) {
			t.Fatalf("step %d (%s): kept %+v, json.Unmarshal %+v", step, event, got, want)
		}
	}
	notes.resyncs(t, 0)
}

// A patch that does not apply to the manager's copy (none yet, a base it did not count, a row it does not have, an id
// twice, a row for an id it does not list, params that do not decode) goes nowhere: the hub keeps the last list, and
// the node is asked once for its whole list (sessions.resync), not again until a whole list came.
func TestSessionsPatchThatDoesNotApplyAsksForTheList(t *testing.T) {
	m, sent, notes := patchedMachine(t)
	whole := func(ids ...string) {
		var b []string
		for _, id := range ids {
			b = append(b, fmt.Sprintf(`{"session_id":%q,"title":"t"}`, id))
		}
		m.onEvent("sessions.changed", []byte(`{"sessions":[`+strings.Join(b, ",")+`]}`))
	}
	patch := func(params string) {
		t.Helper()
		before := len(*sent)
		m.onEvent(nodeproto.EventSessionsPatch, []byte(params))
		if len(*sent) != before {
			t.Fatalf("patch %s reached the hub", params)
		}
	}
	patch(`{"base":0,"rows":{}}`) // no list yet
	notes.resyncs(t, 1)
	patch(`{"base":0,"rows":{}}`)
	notes.resyncs(t, 1) // asked already
	asks := 1
	for _, bad := range []string{
		`{"base":1,"rows":{}}`,
		`{"rows":{}}`,
		`{"base":0,"rows":{"c":{"session_id":"c"}}}`,
		`{"base":0,"rows":{},"order":["a","c"]}`,
		`{"base":0,"rows":{},"order":["a","a"]}`,
		`{"base":0,"rows":{"c":{"session_id":"c"}},"order":["a","b"]}`,
		`{"base":0,"rows":[]}`,
		`not json`,
	} {
		whole("a", "b")
		patch(bad)
		asks++
		notes.resyncs(t, asks)
	}
	whole("a", "b")
	before := len(*sent)
	m.onEvent(nodeproto.EventSessionsPatch, []byte(`{"base":0,"rows":{"c":{"session_id":"c","title":"new"}},"order":["c","a","b"]}`))
	if len(*sent) != before+1 {
		t.Fatal("a patch that applies did not reach the hub")
	}
	want := `{"sessions":[{"session_id":"c","title":"new"},{"session_id":"a","title":"t"},{"session_id":"b","title":"t"}]}`
	if got := string((*sent)[before].params); got != want {
		t.Fatalf("the hub got %s, want %s", got, want)
	}
	notes.resyncs(t, asks)
}

// A full event queue that evicts a node's list must not leave the patch after it to be read against the list before
// it, which would build a list the node never had: the manager forgets its copy, the patch goes nowhere, and the node
// is asked for its whole list. Whether the patch was queued behind the evicted list or arrives after it.
func TestSessionsPatchAfterAnEvictedListAsksForTheList(t *testing.T) {
	row := func(id, title string) string { return fmt.Sprintf(`{"session_id":%q,"title":%q}`, id, title) }
	list := func(rows ...string) json.RawMessage {
		return json.RawMessage(`{"sessions":[` + strings.Join(rows, ",") + `]}`)
	}
	lists := func(sent []forwarded) (n int) {
		for _, f := range sent {
			if f.event == "sessions.changed" {
				n++
			}
		}
		return n
	}
	for _, queued := range []bool{true, false} {
		t.Run(fmt.Sprintf("queued=%v", queued), func(t *testing.T) {
			m, sent, notes := patchedMachine(t)
			m.onEvent("sessions.changed", list(row("a", "1"), row("b", "1")))
			q := newMachineEventQueue(m, m.handleQueuedPeerEvent)
			patch := json.RawMessage(`{"base":0,"rows":{"a":` + row("a", "3") + `}}`) // the list after the evicted one
			q.maxDepth = 2
			q.enqueue(nil, "sessions.changed", list(row("a", "2"), row("b", "2")))
			if queued {
				q.maxDepth = 3
				q.enqueue(nil, nodeproto.EventSessionsPatch, patch)
			}
			q.enqueue(nil, "test.filler", json.RawMessage(`{}`))
			if queued {
				q.enqueue(nil, "test.filler", json.RawMessage(`{}`)) // evicts the list, the oldest event
			} else {
				q.enqueue(nil, nodeproto.EventSessionsPatch, patch) // evicts the list and arrives after it
			}
			if n := q.dropped.Load(); n != 1 {
				t.Fatalf("%d events evicted, want 1", n)
			}
			for {
				q.mu.Lock()
				ev, ok := q.popLocked()
				q.mu.Unlock()
				if !ok {
					break
				}
				q.dispatch(ev)
			}
			if n := lists(*sent); n != 1 {
				t.Fatalf("%d lists reached the hub, want only the first: the patch was read against it", n)
			}
			notes.resyncs(t, 1)
			m.onEvent("sessions.changed", list(row("a", "3"), row("b", "2"))) // the node's answer: its whole list
			if n := lists(*sent); n != 2 {
				t.Fatalf("%d lists reached the hub, want 2", n)
			}
		})
	}
}

// The devices manager says it takes patches in its node.info.
func TestManagerAnnouncesSessionListPatch(t *testing.T) {
	d := newTestDevices(t)
	node := &testNode{info: &proto.NodeInfo{Protocol: nodeproto.Version, Capabilities: nodeproto.Announced}}
	connectedMachine(t, d, "mac", node)
	calls := node.seen("node.info ")
	if len(calls) == 0 {
		t.Fatal("no node.info")
	}
	var query nodeproto.NodeInfoQuery
	if err := json.Unmarshal([]byte(strings.TrimPrefix(calls[0], "node.info ")), &query); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(query.ManagerFeatures, nodeproto.SessionListPatch) {
		t.Fatalf("the manager did not announce %s: %v", nodeproto.SessionListPatch, query.ManagerFeatures)
	}
}

// The node's events in the golden file its test writes (node/sessions_patch_test.go TestSessionsPatchGolden) reach the
// hub as the whole lists the node listed, byte for byte: the two ends hold to one wire.
func TestSessionsPatchGoldenFromTheNode(t *testing.T) {
	b, err := os.ReadFile("../nodeproto/testdata/session_list_patch.json")
	if err != nil {
		t.Fatal(err)
	}
	var steps []struct {
		Event  string `json:"event"`
		Params string `json:"params"`
		Full   string `json:"full"`
	}
	if err := json.Unmarshal(b, &steps); err != nil {
		t.Fatal(err)
	}
	m, sent, notes := patchedMachine(t)
	for i, s := range steps {
		before := len(*sent)
		m.onEvent(s.Event, []byte(s.Params))
		if len(*sent) != before+1 || (*sent)[before].event != "sessions.changed" {
			t.Fatalf("step %d (%s): the hub got %d events", i, s.Event, len(*sent)-before)
		}
		if got := string((*sent)[before].params); got != s.Full {
			t.Fatalf("step %d (%s): the hub got\n%s\nthe node listed\n%s", i, s.Event, got, s.Full)
		}
	}
	notes.resyncs(t, 0)
}
