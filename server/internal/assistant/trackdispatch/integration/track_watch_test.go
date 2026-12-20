package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Observe the real registration reads on just the long poll. An immediate
// fresh list, a global catalog change or a heartbeat would not revalidate it.
type trackWatchRequest struct{}

type trackWatchStore struct {
	*db.DB
	reads atomic.Int32
}

func (st *trackWatchStore) ConversationRegistrations(ctx context.Context, id string) ([]db.SpaceConversation, error) {
	rows, err := st.DB.ConversationRegistrations(ctx, id)
	if ctx.Value(trackWatchRequest{}) == true && err == nil {
		st.reads.Add(1)
	}
	return rows, err
}

type trackWatchDevices struct {
	assistant.Devices
	hub   *dispatchSpyHub
	store *trackWatchStore
	ready chan struct{}
	once  sync.Once
}

// In NodeMCPTools, A2A checks the device after the scoped subscription
// and space tools have both been captured. A PUT can now race the select
// without racing the initial read of the track's archived flag.
func (d *trackWatchDevices) Has(id string) bool {
	if id == "server" && d.store.reads.Load() == 1 {
		d.once.Do(func() { close(d.ready) })
	}
	return id == "server"
}

func (d *trackWatchDevices) Canonical(id string) string             { return id }
func (d *trackWatchDevices) ConnectedNodeIDs() []string             { return []string{"server"} }
func (d *trackWatchDevices) Watched(string, string) bool            { return false }
func (d *trackWatchDevices) ConnectedAt(string) time.Time           { return time.Time{} }
func (d *trackWatchDevices) Handler(next http.Handler) http.Handler { return next }
func (d *trackWatchDevices) List() []devices.Summary {
	return []devices.Summary{{ID: "server", Home: "/home/me", Online: true, Reachable: true}}
}
func (d *trackWatchDevices) Summary(id string) (devices.Summary, bool) {
	return d.List()[0], id == "server"
}
func (d *trackWatchDevices) Shown(id string) (devices.Shown, bool) {
	return devices.Shown{Listed: true}, id == "server"
}
func (d *trackWatchDevices) Sessions(id string) ([]proto.Session, bool) {
	return d.AppendSessions(nil, id)
}
func (d *trackWatchDevices) AppendSessions(dst []proto.Session, id string) ([]proto.Session, bool) {
	if id != "server" {
		return dst, false
	}
	d.hub.mu.Lock()
	defer d.hub.mu.Unlock()
	return append(dst, d.hub.sessions...), true
}
func (d *trackWatchDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return slices.DeleteFunc(rows, func(r proto.Session) bool { return !keep(&r) }), ok
}
func (d *trackWatchDevices) Session(id, sid string) (proto.Session, bool) {
	rows, _ := d.Sessions(id)
	for _, row := range rows {
		if row.SessionID == sid {
			return row, true
		}
	}
	return proto.Session{}, false
}
func (d *trackWatchDevices) HeldMessages(string, i18n.Lang) map[string][]proto.UndeliveredMessage {
	return nil
}
func (d *trackWatchDevices) CallNode(ctx context.Context, id, method string, params json.RawMessage) (json.RawMessage, error) {
	return d.hub.DeviceCall(ctx, assistant.DeviceCall{Device: id, Method: method, Params: params})
}

func TestTrackDiscoveryOnCommittedArchive(t *testing.T) {
	ctx := t.Context()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip("database fixture unavailable")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	url, release, err := dbtest.Own(ctx, base)
	check(err)
	t.Cleanup(release)
	if url == base {
		t.Skip("track discovery requires a disposable database")
	}
	database, err := db.Open(ctx, url, db.ManagerSet)
	check(err)
	t.Cleanup(database.Close)
	st := &trackWatchStore{DB: database}
	const machine, id, slug = "server", "qa-conversation-a", "qa-plain"
	check(st.PutSetting(ctx, "assistant", assistant.Settings{MachineID: machine, Main: "main-0000-0000"}))
	check(st.PutSetting(ctx, "assistant.origins", map[string]any{id: map[string]any{
		"machine_id": machine, "origin": assistant.OriginUser, "by": "start", "at": time.Now().UTC(),
	}}))
	for _, name := range []string{slug, "qa-other"} {
		check(st.InsertTrack(ctx, db.Track{Slug: name, Title: name, Kind: "space", Template: "space"}))
	}
	check(st.AdoptConversation(ctx, machine, id, "qa-first", "claude", "qa-history"))
	check(st.NoteConversationSpaces(ctx, []db.ConversationSpace{{MachineID: machine, SessionID: id, Space: slug}}))
	hub := newDispatchSpyHub()
	hub.sessions = append(hub.sessions, proto.Session{MachineID: machine, SessionID: id, Assistant: true, Space: slug, Cwd: "/home/me/.persona/tracks/" + slug})
	devs := &trackWatchDevices{hub: hub, store: st, ready: make(chan struct{})}
	s := trackTestService(t, assistant.Options{Hub: hub, Devices: devs}, st)
	s.SetExtensions(apiTrackKinds{})

	type result struct {
		assistantwire.MCPToolsReply
		err error
	}
	request := func(ctx context.Context, revision string) result {
		query, err := json.Marshal(map[string]any{
			"session_id": id, "assistant": true, "revision": revision,
			"caller_cwd": "/home/me/.persona/tracks/qa-other", "track": "qa-other",
		})
		if err != nil {
			return result{err: err}
		}
		data, handled, err := s.NodeRequest(ctx, machine, assistantwire.NodeMCPTools, query)
		if !handled || err != nil {
			return result{err: fmt.Errorf("discovery handled=%t, error=%v", handled, err)}
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return result{err: err}
		}
		var r result
		r.err = json.Unmarshal(raw, &r.MCPToolsReply)
		return r
	}
	assertList := func(r result, want bool) {
		t.Helper()
		check(r.err)
		has := slices.ContainsFunc(r.Tools, func(tool proto.Tool) bool { return tool.Name == "space_state_update" })
		if r.Error != "" || r.Unchanged || len(r.Tools) == 0 || r.CatalogDigest == "" || !strings.Contains(r.Revision, ":space="+slug+":") || has != want {
			t.Fatalf("discovery error=%q revision=%q unchanged=%t space_state_update=%t, want %t", r.Error, r.Revision, r.Unchanged, has, want)
		}
	}
	initial := request(ctx, "")
	assertList(initial, true)
	watch, cancel := context.WithTimeout(context.WithValue(ctx, trackWatchRequest{}, true), 10*time.Second)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	reply := make(chan result, 1)
	go func() {
		defer close(done)
		reply <- request(watch, initial.Revision)
	}()
	select {
	case <-devs.ready:
	case early := <-reply:
		t.Fatalf("discovery returned before commit: %v %s %s", early.err, early.Error, early.Revision)
	case <-watch.Done():
		t.Fatalf("discovery never captured the track tools: %v, registration reads=%d", watch.Err(), st.reads.Load())
	}
	put := func(name, body string) {
		t.Helper()
		w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/"+name, body)
		if w.Code != http.StatusOK {
			t.Fatalf("PUT %s returned %d %s", name, w.Code, w.Body)
		}
	}
	put("qa-other", `{"revision":1,"title":"Updated sibling"}`)
	select {
	case <-reply:
		t.Fatal("an unrelated track woke discovery")
	default:
	}
	put(slug, `{"revision":1,"archived":true}`)
	select {
	case updated := <-reply:
		assertList(updated, false)
		before, _, _ := strings.Cut(initial.Revision, ":space=")
		after, _, _ := strings.Cut(updated.Revision, ":space=")
		if st.reads.Load() != 2 || before != after || initial.CatalogDigest == updated.CatalogDigest {
			t.Fatalf("expected a scoped recheck with a new catalog, got %d registration reads and %q -> %q", st.reads.Load(), initial.Revision, updated.Revision)
		}
		fresh := request(ctx, initial.Revision)
		assertList(fresh, false)
		if updated.Revision != fresh.Revision || updated.CatalogDigest != fresh.CatalogDigest {
			t.Fatal("a client missing the wake did not recover the committed catalog")
		}
	case <-watch.Done():
		t.Fatal("the committed archive did not wake discovery")
	}
}
