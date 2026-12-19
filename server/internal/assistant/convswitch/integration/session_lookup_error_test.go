package integration_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type failingLogicalStore struct {
	*handoffTestStore
	failErr atomic.Pointer[error]
	readCh  chan struct{}
	stateCh chan struct{}
}

func (s *failingLogicalStore) LogicalConversations(ctx context.Context) ([]db.LogicalConversation, error) {
	if s.readCh != nil {
		select {
		case s.readCh <- struct{}{}:
		default:
		}
	}
	if p := s.failErr.Load(); p != nil && *p != nil {
		return nil, *p
	}
	return s.handoffTestStore.LogicalConversations(ctx)
}

func (s *failingLogicalStore) PutSetting(ctx context.Context, key string, value any) error {
	err := s.handoffTestStore.PutSetting(ctx, key, value)
	if err == nil && key == "channels.state" && s.stateCh != nil {
		select {
		case s.stateCh <- struct{}{}:
		default:
		}
	}
	return err
}

type lookupTestDevices struct {
	*devices.Devices
	mu   sync.Mutex
	rows map[string][]proto.Session
}

func (d *lookupTestDevices) Has(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.rows[id]
	return ok
}

func (d *lookupTestDevices) Canonical(id string) string { return id }

func (d *lookupTestDevices) List() []devices.Summary {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]devices.Summary, 0, len(d.rows))
	for id := range d.rows {
		out = append(out, devices.Summary{ID: id, Home: "/home/user", Online: true, Reachable: true})
	}
	slices.SortFunc(out, func(a, b devices.Summary) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

func (d *lookupTestDevices) Summary(id string) (devices.Summary, bool) {
	return devices.Summary{ID: id, Home: "/home/user", Online: true, Reachable: true}, d.Has(id)
}

func (d *lookupTestDevices) Sessions(id string) ([]proto.Session, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rows, ok := d.rows[id]
	return slices.Clone(rows), ok
}

func (d *lookupTestDevices) AppendSessions(buf []proto.Session, id string) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return append(buf, rows...), ok
}

func (d *lookupTestDevices) SessionsWhere(id string, keep func(*proto.Session) bool) ([]proto.Session, bool) {
	rows, ok := d.Sessions(id)
	return slices.DeleteFunc(rows, func(row proto.Session) bool { return !keep(&row) }), ok
}

func (d *lookupTestDevices) Session(machine, id string) (proto.Session, bool) {
	rows, _ := d.Sessions(machine)
	for _, row := range rows {
		if row.SessionID == id {
			return row, true
		}
	}
	return proto.Session{}, false
}

type lookupTestHub struct {
	mu      sync.Mutex
	appSent []assistant.AppCall
}

var _ assistant.Hub = (*lookupTestHub)(nil)

func (*lookupTestHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{}, nil
}

func (h *lookupTestHub) AppCall(_ context.Context, call assistant.AppCall) (json.RawMessage, error) {
	if call.AppID == assistant.AppChannels && call.Method == assistant.ChannelsList {
		return json.Marshal(map[string]any{
			"channels": []channel.View{{
				ID:           "chat-plugin",
				Name:         "Chat",
				Source:       channel.SourcePlugin,
				Kind:         channel.KindIM,
				Installed:    true,
				Enabled:      true,
				State:        channel.StateConnected,
				Capabilities: channel.Capabilities{MaxText: 2000},
			}},
		})
	}
	h.mu.Lock()
	h.appSent = append(h.appSent, call)
	h.mu.Unlock()
	return json.RawMessage(`{}`), nil
}

func (h *lookupTestHub) sentCalls() []assistant.AppCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.appSent)
}

func (*lookupTestHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (*lookupTestHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{OK: true}, nil
}
func (*lookupTestHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (*lookupTestHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (*lookupTestHub) Tell(string, any) error                                   { return nil }
func (*lookupTestHub) Broadcast(context.Context, assistant.Broadcast)           {}
func (*lookupTestHub) DeviceCall(_ context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistant.DeviceDevicesList {
		return json.RawMessage(`{"devices":[{"id":"box","online":true}]}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func waitSignal(t *testing.T, ch <-chan struct{}, desc string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", desc)
	}
}

func TestDeviceSessionGetReturnsErrorOnLogicalIndexFailure(t *testing.T) {
	st := &failingLogicalStore{handoffTestStore: newHandoffTestStore()}
	dbErr := errors.New("database lock timeout")
	st.failErr.Store(&dbErr)

	devs := &lookupTestDevices{
		Devices: devices.New(devices.Options{}),
		rows: map[string][]proto.Session{
			"box": {{MachineID: "box", SessionID: "s1", Status: proto.StatusWorking, Assistant: true}},
		},
	}
	svc := assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     &lookupTestHub{},
		Devices: devs,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})

	var res struct {
		Session proto.Session `json:"session"`
		OK      bool          `json:"ok"`
	}
	err := svc.Call(t.Context(), "box", assistant.DeviceSessionGet, map[string]any{"session_id": "s1"}, &res)
	if !errors.Is(err, dbErr) {
		t.Fatalf("DeviceSessionGet during logical index failure = (%+v, %v), want error %v", res, err, dbErr)
	}

	var nilErr error
	st.failErr.Store(&nilErr)
	if err := svc.Call(t.Context(), "box", assistant.DeviceSessionGet, map[string]any{"session_id": "s1"}, &res); err != nil {
		t.Fatalf("DeviceSessionGet after recovery returned error: %v", err)
	}
	if !res.OK || res.Session.SessionID != "s1" {
		t.Fatalf("DeviceSessionGet after recovery = (%+v, ok=%v), want s1", res.Session, res.OK)
	}
}

func TestCheckChannelRunDoesNotMarkEndGoneOnLogicalIndexFailure(t *testing.T) {
	type persistedChannels struct {
		Runs []*channel.Run `json:"runs,omitempty"`
	}
	st := &failingLogicalStore{
		handoffTestStore: newHandoffTestStore(),
		readCh:           make(chan struct{}, 8),
		stateCh:          make(chan struct{}, 8),
	}
	dbErr := errors.New("database lock timeout")
	st.failErr.Store(&dbErr)

	run := &channel.Run{
		ID:        "run-1",
		Channel:   "chat-plugin",
		MachineID: "box",
		SessionID: "s1",
		Started:   time.Now().Add(-5 * time.Minute),
		Seen:      true,
	}
	if err := st.handoffTestStore.PutSetting(t.Context(), "channels.state", persistedChannels{Runs: []*channel.Run{run}}); err != nil {
		t.Fatal(err)
	}

	devs := &lookupTestDevices{
		Devices: devices.New(devices.Options{}),
		rows: map[string][]proto.Session{
			"box": {{MachineID: "box", SessionID: "s1", Status: proto.StatusWorking, Assistant: true}},
		},
	}
	hub := &lookupTestHub{}
	svc := assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     hub,
		Devices: devs,
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})

	// Start the service loop so sweepChannelRuns attaches the live watcher for the persisted run.
	runCtx, cancelRun := context.WithCancel(t.Context())
	doneRun := make(chan struct{})
	go func() {
		defer close(doneRun)
		svc.Run(runCtx)
	}()
	t.Cleanup(func() {
		cancelRun()
		svc.Close()
		<-doneRun
	})

	// Wait for the watcher's checkChannelRun ticks while logical index reads fail.
	waitSignal(t, st.readCh, "first failed logical index read in checkChannelRun")
	waitSignal(t, st.readCh, "second failed logical index read in checkChannelRun")

	if sent := hub.sentCalls(); len(sent) != 0 {
		t.Fatalf("channel run must not emit EndGone on index error, sent %+v", sent)
	}
	var saved persistedChannels
	if ok, err := st.Setting(t.Context(), "channels.state", &saved); err != nil || !ok || len(saved.Runs) != 1 || saved.Runs[0].ID != "run-1" {
		t.Fatalf("channel run was dropped during index error: ok=%v err=%v runs=%+v", ok, err, saved.Runs)
	}

	// Contrast: once the index recovers and the session is genuinely absent on an online machine, EndGone fires.
	var nilErr error
	st.failErr.Store(&nilErr)
	devs.mu.Lock()
	devs.rows["box"] = nil
	devs.mu.Unlock()

	svc.TurnEnded(t.Context(), assistant.SessionRef{MachineID: "box", SessionID: "s1"})
	waitSignal(t, st.stateCh, "EndGone channel state persistence")
	var after persistedChannels
	if ok, err := st.Setting(t.Context(), "channels.state", &after); err != nil || !ok || len(after.Runs) != 0 {
		t.Fatalf("genuinely absent session on online machine did not finish as EndGone: ok=%v err=%v runs=%+v", ok, err, after.Runs)
	}
}
