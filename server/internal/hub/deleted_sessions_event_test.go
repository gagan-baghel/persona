package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/wireids"
)

type failingDeletedStore struct {
	settingsStore
	fail atomic.Bool
}

func (s *failingDeletedStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if key == deletedSessionsKey && s.fail.Load() {
		return false, errors.New("database hiccup")
	}
	return s.settingsStore.Setting(ctx, key, out)
}

type deletedManager struct {
	c       *bus.Client
	hello   *assistantwire.DeletedSessions
	deleted chan assistantwire.FleetDeletedSessions
}

func connectDeletedManager(t *testing.T, h *Hub, srv *httptest.Server, id string) *deletedManager {
	t.Helper()
	m := &deletedManager{deleted: make(chan assistantwire.FleetDeletedSessions, 16)}
	m.c = &bus.Client{
		Hub:         srv.URL,
		Token:       busToken(t, h, id, id),
		HelloMethod: busHello,
		HelloParams: func() any { return map[string]any{"id": id} },
		OnHello: func(res json.RawMessage) error {
			var reply busHelloReply
			if err := json.Unmarshal(res, &reply); err != nil {
				return err
			}
			m.hello = reply.DeletedSessions
			return nil
		},
		OnRequest: echoService,
		OnEvent: func(event string, params json.RawMessage) {
			if event != assistantwire.EventDeletedSessions {
				return
			}
			var p assistantwire.FleetDeletedSessions
			if json.Unmarshal(params, &p) == nil {
				m.deleted <- p
			}
		},
		Backoff:    20 * time.Millisecond,
		MaxBackoff: 300 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = m.c.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	wctx, wcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer wcancel()
	if err := m.c.Wait(wctx); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m *deletedManager) say(t *testing.T) {
	t.Helper()
	if err := m.c.Peer().Notify("test.event", map[string]any{}); err != nil {
		t.Fatal(err)
	}
}

func (m *deletedManager) wait(t *testing.T, match func([]assistantwire.DeletedSession) bool, what string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-m.deleted:
			if ev.Deleted != nil && match(ev.Deleted.Sessions) {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func newMemBusHub(t *testing.T, st Store) (*Hub, *httptest.Server) {
	t.Helper()
	h := newTestHub(t)
	h.store = st
	h.bus.idents = &memIdents{}
	mux := http.NewServeMux()
	h.busRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return h, srv
}

func TestDeletedSessionsNotSentWhenUnreadable(t *testing.T) {
	h := newTestHub(t)
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	st := &failingDeletedStore{settingsStore: settingsStore{vals: map[string][]byte{}}}
	st.fail.Store(true)
	h.store = st
	if err := st.PutSetting(context.Background(), deletedSessionsKey, map[string]time.Time{"m/s1": at}); err != nil {
		t.Fatal(err)
	}
	if _, ok := h.deletedSessionsEvent(); ok {
		t.Fatal("unreadable deleted sessions would be sent")
	}
	st.fail.Store(false)
	d, ok := h.deletedSessionsEvent()
	if !ok || d.Deleted == nil || len(d.Deleted.Sessions) != 1 || d.Deleted.Sessions[0].MachineID != "m" ||
		d.Deleted.Sessions[0].SessionID != "s1" || !d.Deleted.Sessions[0].DeletedAt.Equal(at) {
		t.Fatalf("deleted sessions once readable: %+v %v", d.Deleted, ok)
	}
	st.fail.Store(true) // kept in memory once read
	if d, ok := h.deletedSessionsEvent(); !ok || len(d.Deleted.Sessions) != 1 {
		t.Fatalf("deleted sessions read before: %+v %v", d.Deleted, ok)
	}
}

// Each manager's hello and fleet.deleted_sessions events carry only its own machines' deletion notes,
// updatedHello omits them, noteDeleted pushes immediately, first word settles once, and handing over
// a machine re-scopes both managers (#21216).
func TestDeletedSessionsScopedPerManagerAndPushed(t *testing.T) {
	st := &settingsStore{vals: map[string][]byte{}}
	h, srv := newMemBusHub(t, st)
	h.cfg.Machines = []MachineConfig{{ID: "ma", Name: "ma", Kind: "local"}, {ID: "mb", Name: "mb", Kind: "local"}}
	ma := newMachine(h, MachineConfig{ID: "ma", Name: "ma", Kind: "local"})
	mb := newMachine(h, MachineConfig{ID: "mb", Name: "mb", Kind: "local"})
	registerMachine(h, ma)
	registerMachine(h, mb)
	h.devices.mu.Lock()
	h.devices.assign = map[string]string{"mb": "m-0b0b0b"}
	h.devices.mu.Unlock()
	mb.mu.Lock()
	mb.owner = "m-0b0b0b"
	mb.mu.Unlock()

	t1 := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 3, 9, 5, 0, 0, time.UTC)
	if err := h.noteDeleted(context.Background(), "ma", "sa-1", t1); err != nil {
		t.Fatal(err)
	}
	if err := h.noteDeleted(context.Background(), "mb", "sb-1", t2); err != nil {
		t.Fatal(err)
	}

	a := connectDeletedManager(t, h, srv, assistantwire.AssistantID)
	b := connectDeletedManager(t, h, srv, "m-0b0b0b")

	// Verify Hello scoping for each manager.
	if a.hello == nil || len(a.hello.Sessions) != 1 || a.hello.Sessions[0].MachineID != "ma" || a.hello.Sessions[0].SessionID != "sa-1" {
		t.Fatalf("assistant hello deleted sessions: %+v", a.hello)
	}
	if b.hello == nil || len(b.hello.Sessions) != 1 || b.hello.Sessions[0].MachineID != "mb" || b.hello.Sessions[0].SessionID != "sb-1" {
		t.Fatalf("m-0b0b0b hello deleted sessions: %+v", b.hello)
	}
	if u := updatedHello(h.assistantHelloFor(context.Background(), assistantwire.AssistantID)); u.DeletedSessions != nil {
		t.Fatalf("updatedHello should omit DeletedSessions: %+v", u.DeletedSessions)
	}

	// First word settles once.
	a.say(t)
	a.wait(t, func(s []assistantwire.DeletedSession) bool {
		return len(s) == 1 && s[0].MachineID == "ma" && s[0].SessionID == "sa-1"
	}, "assistant settle event")
	b.say(t)
	b.wait(t, func(s []assistantwire.DeletedSession) bool {
		return len(s) == 1 && s[0].MachineID == "mb" && s[0].SessionID == "sb-1"
	}, "m-0b0b0b settle event")

	// New deletion on ma pushes to assistant and not m-0b0b0b's list.
	if err := h.noteDeleted(context.Background(), "ma", "sa-2", t2.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	a.wait(t, func(s []assistantwire.DeletedSession) bool {
		return len(s) == 2 && s[0].SessionID == "sa-1" && s[1].SessionID == "sa-2"
	}, "assistant receiving ma/sa-2")
	b.wait(t, func(s []assistantwire.DeletedSession) bool {
		return len(s) == 1 && s[0].MachineID == "mb" && s[0].SessionID == "sb-1"
	}, "m-0b0b0b staying scoped to mb")

	// Moving machine mb to assistant re-scopes deletion notes for both managers.
	h.devices.mu.Lock()
	delete(h.devices.assign, "mb")
	h.devices.mu.Unlock()
	h.machineHandedOver("mb", assistantwire.AssistantID)
	a.wait(t, func(s []assistantwire.DeletedSession) bool {
		return len(s) == 3 && s[0].MachineID == "ma" && s[1].MachineID == "ma" && s[2].MachineID == "mb" && s[2].SessionID == "sb-1"
	}, "assistant receiving ma and mb after handover")
	b.wait(t, func(s []assistantwire.DeletedSession) bool {
		return len(s) == 0
	}, "m-0b0b0b receiving empty list after losing mb")
}

func TestDeletedSessionsRetriedWhenUnreadableAtTheHandshake(t *testing.T) {
	st := &failingDeletedStore{settingsStore: settingsStore{vals: map[string][]byte{}}}
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	if err := st.PutSetting(context.Background(), deletedSessionsKey, map[string]time.Time{"ma/sa-1": at}); err != nil {
		t.Fatal(err)
	}
	st.fail.Store(true)
	every, tries := mutesRetryEvery, mutesRetries
	mutesRetryEvery, mutesRetries = 50*time.Millisecond, 1200
	t.Cleanup(func() { mutesRetryEvery, mutesRetries = every, tries })

	h, srv := newMemBusHub(t, st)
	m := connectDeletedManager(t, h, srv, assistantwire.AssistantID)
	if m.hello != nil {
		t.Fatalf("unreadable deleted sessions in hello: %+v", m.hello)
	}
	st.fail.Store(false)
	m.wait(t, func(s []assistantwire.DeletedSession) bool {
		return len(s) == 1 && s[0].MachineID == wireids.MachineID("ma") && s[0].SessionID == wireids.SessionID("sa-1")
	}, "deleted sessions once readable")
}

func TestDeletedSessionsEventHandlesMachineIDWithSlash(t *testing.T) {
	h := newTestHub(t)
	h.store = &settingsStore{vals: map[string][]byte{}}
	registerMachine(h, newMachine(h, MachineConfig{ID: "org/desk"}))
	at := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	if err := h.noteDeleted(context.Background(), "org/desk", "sess-42", at); err != nil {
		t.Fatal(err)
	}
	d, ok := h.deletedSessionsEvent()
	if !ok || d.Deleted == nil || len(d.Deleted.Sessions) != 1 {
		t.Fatalf("deletedSessionsEvent: %+v %v", d.Deleted, ok)
	}
	got := d.Deleted.Sessions[0]
	if got.MachineID != "org/desk" || got.SessionID != "sess-42" || !got.DeletedAt.Equal(at) {
		t.Fatalf("got %+v, want org/desk / sess-42 @ %v", got, at)
	}
}
