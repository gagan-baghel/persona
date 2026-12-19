//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

type todoTokenTestHub struct {
	Hub Hub
	bus BusHub
}

func (h *todoTokenTestHub) deviceCall(ctx context.Context, call DeviceCall) (json.RawMessage, error) {
	if out, local, err := h.bus.localDeviceCall(ctx, call); local {
		return out, err
	}
	return h.Hub.DeviceCall(ctx, call)
}

const todoTokenMachine = "worker"

func todoTokenReconnectService(t *testing.T) (*Service, *fleetDevs, []proto.Session) {
	t.Helper()
	d := newFleetDevs()
	d.add(todoTokenMachine, "Worker").connected = time.Now()
	h := &todoTokenTestHub{Hub: newFakeHub(), bus: BusHub{opts: BusOptions{Devices: d}}}
	s := withKnowledge(&Service{devs: d, hub: &hubOver{Hub: h.Hub, deviceCall: h.deviceCall}, logf: testLogf(t)})
	s.todos.loaded = true
	s.todos.todos = map[string]*Todo{"todo": {ID: "todo", Title: "Before reconnect"}}
	s.todos.activeBySession = map[[2]string]string{{todoTokenMachine, "session"}: "todo"}
	return s, d, []proto.Session{{SessionID: "session", PaneID: "w1:p1", Status: proto.StatusIdle}}
}

func todoTokenReconnect(t *testing.T, s *Service, d *fleetDevs, list []proto.Session) {
	t.Helper()
	d.mu.Lock()
	n := d.machines[todoTokenMachine]
	n.connected = n.connected.Add(time.Second)
	at := n.connected
	d.mu.Unlock()
	if list != nil {
		s.todosSessionsChanged(t.Context(), DeviceSessions{MachineID: todoTokenMachine, Sessions: list, Connected: at})
	}
	s.NodeConnected(t.Context(), todoTokenMachine)
	seen := make(chan struct{})
	s.inOrder(func() { close(seen) })
	<-seen
}

func assertTodoTokenWrites(t *testing.T, d *fleetDevs, want ...map[string]map[string]string) {
	t.Helper()
	calls := d.callsTo(todoTokenMachine, deviceTodoTokens)
	if len(calls) != len(want) {
		t.Fatalf("token writes = %s, want %d writes", calls, len(want))
	}
	for i, raw := range calls {
		var got struct{ Tokens map[string]map[string]string }
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Tokens == nil || !sameTokens(got.Tokens, want[i]) {
			t.Fatalf("token write %d = %s, want %v", i+1, raw, want[i])
		}
	}
}

func todoTokenSnapshot(title string) map[string]map[string]string {
	return map[string]map[string]string{"session": {"persona_todo": title, "persona_todo_ref": "todo@worker/session"}}
}

func TestTodoTokensCatchUpOnReconnectWithoutSessionEvent(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want map[string]map[string]string
	}{
		{name: "offline", err: apierr.ErrOffline, want: todoTokenSnapshot("After reconnect")},
		{name: "reply dropped and link removed", err: rpc.ErrDropped, want: map[string]map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d, list := todoTokenReconnectService(t)
			var writes atomic.Int32
			d.machines[todoTokenMachine].call = func(method string, _ json.RawMessage) (any, error) {
				switch method {
				case deviceTodoTokens:
					if writes.Add(1) == 1 {
						return nil, tc.err
					}
				case DeviceSessionsList:
					return map[string]any{"sessions": list}, nil
				}
				return struct{}{}, nil
			}
			initial := todoTokenSnapshot("Before reconnect")
			s.todosSessionsChanged(t.Context(), DeviceSessions{MachineID: todoTokenMachine, Sessions: list, Connected: d.ConnectedAt(todoTokenMachine)})
			tokenSendDone(t, s, todoTokenMachine)
			assertTodoTokenWrites(t, d, initial)

			s.todos.mu.Lock()
			if len(tc.want) == 0 {
				delete(s.todos.activeBySession, [2]string{todoTokenMachine, "session"})
			} else {
				s.todos.todos["todo"].Title = "After reconnect"
			}
			s.todos.mu.Unlock()
			todoTokenReconnect(t, s, d, nil)
			tokenSendDone(t, s, todoTokenMachine)
			assertTodoTokenWrites(t, d, initial, tc.want)
			if got := len(d.callsTo(todoTokenMachine, DeviceSessionsList)); got != 1 {
				t.Fatalf("live session list requests = %d, want one", got)
			}
		})
	}
}

func TestTodoTokensLateReplyCannotAcknowledgeNewConnection(t *testing.T) {
	s, d, list := todoTokenReconnectService(t)
	entered, release := make(chan struct{}), make(chan struct{})
	allowReply := sync.OnceFunc(func() { close(release) })
	t.Cleanup(func() { allowReply(); tokenSendDone(t, s, todoTokenMachine) })
	var writes atomic.Int32
	d.machines[todoTokenMachine].call = func(method string, _ json.RawMessage) (any, error) {
		if method == deviceTodoTokens && writes.Add(1) == 1 {
			close(entered)
			<-release
		}
		return struct{}{}, nil
	}
	s.todosSessionsChanged(t.Context(), DeviceSessions{MachineID: todoTokenMachine, Sessions: list, Connected: d.ConnectedAt(todoTokenMachine)})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("first token write did not start")
	}
	todoTokenReconnect(t, s, d, list)
	allowReply()
	tokenSendDone(t, s, todoTokenMachine)
	want := todoTokenSnapshot("Before reconnect")
	assertTodoTokenWrites(t, d, want, want)
}

func TestTodoTokensReconnectWaitsForAValidSessionList(t *testing.T) {
	s, d, list := todoTokenReconnectService(t)
	d.machines[todoTokenMachine].call = func(method string, _ json.RawMessage) (any, error) {
		if method == DeviceSessionsList {
			return nil, rpc.ErrDropped
		}
		return struct{}{}, nil
	}
	s.todosSessionsChanged(t.Context(), DeviceSessions{MachineID: todoTokenMachine, Sessions: list, Connected: d.ConnectedAt(todoTokenMachine)})
	tokenSendDone(t, s, todoTokenMachine)
	want := todoTokenSnapshot("Before reconnect")
	todoTokenReconnect(t, s, d, nil)
	tokenSendDone(t, s, todoTokenMachine)
	assertTodoTokenWrites(t, d, want)
	if got := len(d.callsTo(todoTokenMachine, DeviceSessionsList)); got != 1 {
		t.Fatalf("live session list requests = %d, want one failed attempt", got)
	}

	// An empty event is a complete list. The failed read above cannot stand in for it.
	s.todosSessionsChanged(t.Context(), DeviceSessions{MachineID: todoTokenMachine, Connected: d.ConnectedAt(todoTokenMachine)})
	tokenSendDone(t, s, todoTokenMachine)
	assertTodoTokenWrites(t, d, want, map[string]map[string]string{})
}
