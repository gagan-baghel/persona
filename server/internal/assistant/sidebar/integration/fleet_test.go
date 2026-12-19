package integration_test

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type inventory struct {
	*devices.Devices
	mu   sync.Mutex
	rows map[string][]proto.Session
}

func (d *inventory) Has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.rows[id]
	return ok
}
func (d *inventory) Canonical(id string) string { return id }
func (d *inventory) List() []devices.Summary {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]devices.Summary, 0, len(d.rows))
	for id := range d.rows {
		out = append(out, devices.Summary{ID: id, Home: "/home/me"})
	}
	slices.SortFunc(out, func(a, b devices.Summary) int { return cmp.Compare(a.ID, b.ID) })
	return out
}
func (d *inventory) Summary(id string) (devices.Summary, bool) {
	return devices.Summary{ID: id, Home: "/home/me"}, d.Has(id)
}
func (d *inventory) Sessions(id string) ([]proto.Session, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, ok := d.rows[id]
	return slices.Clone(rows), ok
}
func (d *inventory) AppendSessions(buf []proto.Session, id string) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return append(buf, rows...), ok
}
func (d *inventory) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return slices.DeleteFunc(rows, func(row proto.Session) bool { return !keep(&row) }), ok
}
func (d *inventory) Session(machine, id string) (proto.Session, bool) {
	rows, _ := d.Sessions(machine)
	for _, row := range rows {
		if row.SessionID == id {
			return row, true
		}
	}
	return proto.Session{}, false
}

func TestFleetListsPublishSidebarWithoutReadingNodes(t *testing.T) {
	st := &platformtest.MemStore{}
	if err := st.PutSetting(t.Context(), "assistant", map[string]any{"machine_id": "box"}); err != nil {
		t.Fatal(err)
	}
	row := func(machine, id string) proto.Session {
		return proto.Session{MachineID: machine, SessionID: id, Cwd: "/home/me/.persona/assistant", Assistant: true}
	}
	d := &inventory{Devices: devices.New(devices.Options{}), rows: map[string][]proto.Session{
		"box": {row("box", "shared")}, "remote": {row("remote", "shared"), row("remote", "only-remote")},
	}}
	h := &hub{changed: make(chan struct{}, 1), devices: []assistantwire.Device{{ID: "box", Home: "/home/me"}, {ID: "remote", Home: "/home/me"}}}
	svc := assistant.New(assistant.Options{ID: "assistant", Hub: h, Devices: d, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: t.Logf})
	publish := func(machine string) {
		t.Helper()
		raw, _ := json.Marshal(map[string]string{"machine_id": machine})
		if !svc.FleetEvent(context.Background(), assistantwire.EventFleetSessionsResync, raw) {
			t.Fatal("resync not handled")
		}
	}
	check := func(want int) {
		t.Helper()
		h.mu.Lock()
		if len(h.counts) == 0 || h.counts[len(h.counts)-1] != want {
			t.Errorf("published counts %v, want %d", h.counts, want)
		}
		if h.reads != 0 {
			t.Errorf("list publication read nodes: %d", h.reads)
		}
		h.mu.Unlock()
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/assistant", nil))
		h.mu.Lock()
		h.reads = 0
		h.mu.Unlock()
		var out struct{ Sidebar assistantwire.Sidebar }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != 200 || out.Sidebar.UnarchivedChatCount != want {
			t.Fatalf("view count %d: %d %s %v", want, rec.Code, rec.Body.String(), err)
		}
	}
	publish("box")
	publish("remote")
	check(2)
	for _, op := range []struct {
		name string
		want int
	}{{"archive", 1}, {"unarchive", 2}} {
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, httptest.NewRequest("POST", "/api/v1/assistant/conversations/shared/"+op.name, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", op.name, rec.Code, rec.Body.String())
		}
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for {
			h.mu.Lock()
			got := h.counts[len(h.counts)-1]
			h.mu.Unlock()
			if got == op.want {
				break
			}
			select {
			case <-h.changed:
			case <-deadline.C:
				t.Fatalf("%s count %d, want %d", op.name, got, op.want)
			}
		}
		h.mu.Lock()
		h.reads = 0 // The archive request may read placement; the list-only checks below must not.
		h.mu.Unlock()
		check(op.want)
	}
	d.mu.Lock()
	d.rows["remote"] = append(d.rows["remote"], row("remote", "new"))
	d.mu.Unlock()
	publish("remote")
	check(3)
	d.mu.Lock()
	d.rows["remote"] = d.rows["remote"][:1]
	d.mu.Unlock()
	publish("remote")
	check(1)
	d.mu.Lock()
	d.rows["box"] = nil
	d.mu.Unlock()
	publish("box")
	check(1)
	d.mu.Lock()
	d.rows["remote"] = nil
	d.mu.Unlock()
	publish("box")
	publish("remote")
	check(0)
}
