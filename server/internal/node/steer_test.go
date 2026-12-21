package node

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestSteerCodexTurn(t *testing.T) {
	for _, tc := range []struct {
		name, rejection                   string
		pending, approval, ended, wantErr bool
		start, steer, queue               int
	}{
		{name: "active", steer: 1},
		{name: "ended before dispatch", ended: true, start: 1},
		{name: "ended during dispatch", rejection: "no active turn to steer", steer: 1, start: 1},
		{name: "other rejection", rejection: "wrong turn", wantErr: true, steer: 1},
		{name: "pending", pending: true, queue: 1},
		{name: "approval", approval: true, queue: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := remoteTestNode(t)
			home := t.TempDir()
			f, c := connectRemoteFixture(t, n, home, "one", remoteRaw)
			id := n.registerCodex(home, remoteRaw, "")
			if err := n.send(t.Context(), id, "first", nil, sendOpts{}); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			thread := c.threads[remoteRaw]
			if tc.ended {
				thread.status, thread.ended, thread.turn = proto.StatusIdle, thread.turn, ""
				c.threads[remoteRaw] = thread
			}
			if tc.approval {
				c.asks["approval"] = &remoteAsk{thread: remoteRaw, cancel: func() {}}
			}
			c.mu.Unlock()
			if tc.pending {
				n.setPendingInteractionSessions([]string{id})
			}
			f.mu.Lock()
			if tc.rejection != "" {
				f.reject, f.rejectMessage = "turn/steer", tc.rejection
			}
			f.response = func(method string, _ map[string]any) (any, bool) {
				return map[string]any{"queuedSubmission": map[string]string{"id": "held"}}, method == "thread/queue/add"
			}
			f.mu.Unlock()
			ctx, queued := withSendQueued(t.Context())
			err := n.send(ctx, id, "next", nil, sendOpts{Steer: true})
			if (err != nil) != tc.wantErr || f.count("turn/start") != 1+tc.start || f.count("turn/steer") != tc.steer || f.count("thread/queue/add") != tc.queue || *queued != (tc.queue == 1) || f.count("turn/interrupt") != 0 {
				t.Fatalf("err %v, starts %v, steers %v, queued %v", err, f.sent("turn/start"), f.sent("turn/steer"), *queued)
			}
			if tc.steer == 1 {
				p := f.sent("turn/steer")[0]
				if p["expectedTurnId"] != thread.turn || inputText(p) != "next" {
					t.Fatalf("steer = %v", p)
				}
			}
			if tc.start == 1 {
				p := f.sent("turn/start")[1]
				if p["expectedTurnId"] != nil || inputText(p) != "next" {
					t.Fatalf("start = %v", p)
				}
			}
		})
	}
}

func TestSteerRuntime(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		row                                            proto.Session
		agy, native, pending, queue, unsupported, busy bool
		wantNative, wantInterrupt                      bool
		wantCode                                       string
	}{
		{name: "agy", agy: true, wantNative: true},
		{name: "advertised", native: true, wantNative: true},
		{name: "queue", queue: true},
		{name: "idle", agy: true, row: proto.Session{Status: proto.StatusIdle}},
		{name: "needs you", row: proto.Session{State: proto.StateNeedsYou}},
		{name: "blocked", row: proto.Session{Status: proto.StatusBlocked}},
		{name: "approval", native: true, row: proto.Session{PendingInteractions: 1}},
		{name: "pending card", pending: true},
		{name: "agy pending", agy: true, pending: true},
		{name: "switch", row: proto.Session{SessionPending: &proto.SessionPending{PendingSwitch: &proto.PendingSwitch{Launcher: "other"}}}},
		{name: "compaction", row: proto.Session{Compaction: &proto.Compaction{State: proto.CompactionRunning}}},
		{name: "interrupted", wantInterrupt: true},
		{name: "unsupported", unsupported: true, wantCode: "steer_interrupt_failed"},
		{name: "timeout", busy: true, wantInterrupt: true, wantCode: "steer_timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, _ := runtimeNode(t)
			hello, id := dshHello(), "session-1"
			if tc.agy {
				hello, id = agyCompanionHello(), "agy-11111111-2222-4333-8444-555555555555"
			}
			caps := hello["caps"].(map[string]any)
			caps["interrupt"], caps["steer"] = !tc.unsupported, tc.native
			rt := dialRuntime(t, n, hello)
			row := tc.row
			row.SessionID = id
			if row.Status == "" {
				row.Status = proto.StatusWorking
			}
			if err := rt.peer.Notify("runtime.sessions", map[string]any{"sessions": []proto.Session{row}}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "session listed", func() bool { return n.runtimes.ownerOf(id) != nil })
			conn := n.runtimes.ownerOf(id)
			if tc.pending {
				n.setPendingInteractionSessions([]string{id})
			}
			rt.mu.Lock()
			rt.answer = func(method string, _ json.RawMessage) (any, error) {
				if method == "session.interrupt" && !tc.busy {
					n.runtimes.setSessions(conn, []proto.Session{{SessionID: id, Status: proto.StatusIdle}})
				}
				return map[string]bool{"ok": true, "queued": !tc.wantNative && !tc.wantInterrupt}, nil
			}
			rt.mu.Unlock()
			p := map[string]any{"session_id": id, "text": "next", "client_msg_id": "steer-once", "steer": !tc.queue}
			out, err := nodeCall(t, n, "session.send", p)
			if rpcCode(err) != tc.wantCode || (err != nil) != (tc.wantCode != "") {
				t.Fatalf("err = %v, want %q", err, tc.wantCode)
			}
			if err != nil {
				if _, data := refusalOf(t, err); data["delivered"] != "none" || len(rt.got("session.send")) != 0 {
					t.Fatalf("unsafe refusal: %v", data)
				}
			} else {
				if _, err := nodeCall(t, n, "session.send", p); err != nil {
					t.Fatal(err)
				}
				calls := rt.got("session.send")
				if len(calls) != 1 {
					t.Fatalf("%d sends", len(calls))
				}
				var sent map[string]any
				if json.Unmarshal(calls[0], &sent) != nil || (sent["steer"] == true) != tc.wantNative || sent["context"] != nil || sent["text"] != "next" {
					t.Fatalf("runtime input = %s", calls[0])
				}
				if !tc.wantNative && !tc.wantInterrupt && !runtimeAnswerFlag(out, "queued") {
					t.Fatalf("queue receipt = %s", out)
				}
			}
			if got := len(rt.got("session.interrupt")); got > 1 || (got == 1) != tc.wantInterrupt || n.stopCause(id) != "" {
				t.Fatalf("interrupts %d, stop cause %q", got, n.stopCause(id))
			}
		})
	}
}

func TestSteerAssistantRuntime(t *testing.T) {
	for _, key := range []string{"steer", "interject_background"} {
		t.Run(key, func(t *testing.T) {
			n, hub := runtimeNode(t)
			assistantHub(hub)
			rt := dialRuntime(t, n, assistantRuntimeHello())
			id := startedAssistant(t, n, rt)
			before := len(rt.got("session.send"))
			conn := n.runtimes.ownerOf(id)
			n.runtimes.setSessions(conn, []proto.Session{{SessionID: id, Status: proto.StatusWorking}})
			rt.mu.Lock()
			rt.answer = func(method string, _ json.RawMessage) (any, error) {
				return map[string]bool{"ok": true, "settled": method == "session.interrupt"}, nil
			}
			rt.mu.Unlock()
			if _, err := nodeCall(t, n, "session.send", map[string]any{"session_id": id, "text": "next", key: true}); err != nil {
				t.Fatal(err)
			}
			if len(rt.got("session.interrupt")) != 1 || len(rt.got("session.send")) != before+1 || n.stopCause(id) != "" {
				t.Fatalf("interrupts %d, sends %d, stop %q", len(rt.got("session.interrupt")), len(rt.got("session.send")), n.stopCause(id))
			}
		})
	}
}

type steerHost struct {
	bareHost
	actions []string
}

func (h *steerHost) Read(context.Context, host.PaneRef, host.ReadOpts) (string, error) {
	return "────────────\n❯ \n────────────\n  ? for shortcuts", nil
}
func (h *steerHost) Agent(context.Context, host.PaneRef) (*host.Agent, error) {
	h.actions = append(h.actions, "settled")
	return &host.Agent{Agent: "claude", AgentStatus: proto.StatusIdle}, nil
}
func (h *steerHost) SendKeys(_ context.Context, _ host.PaneRef, keys ...string) error {
	h.actions = append(h.actions, keys...)
	return nil
}
func (h *steerHost) Prompt(_ context.Context, _ host.PaneRef, text string) error {
	h.actions = append(h.actions, text)
	return nil
}

func TestSteerClaudeAgent(t *testing.T) {
	for _, tc := range []struct {
		name           string
		steer, pending bool
		want           []string
	}{
		{"steer", true, false, []string{"esc", "settled", "next"}},
		{"default", false, false, []string{"next"}},
		{"pending", true, true, []string{"next"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &steerHost{bareHost: bareHost{kind: host.Herdr}}
			n := remoteTestNode(t)
			n.hosts = host.NewRegistry(h)
			n.agents = map[string]host.Agent{"s1": {Agent: "claude", AgentStatus: proto.StatusWorking, PaneID: "w1:p1"}}
			if tc.pending {
				n.setPendingInteractionSessions([]string{"s1"})
			}
			if err := n.send(t.Context(), "s1", "next", nil, sendOpts{Steer: tc.steer}); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(h.actions, tc.want) || n.stopCause("s1") != "" {
				t.Fatalf("actions %v, stop %q", h.actions, n.stopCause("s1"))
			}
		})
	}
}

func TestSteerAssistantCodex(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		choice                    any
		approval, queue, rejected bool
	}{
		{name: "legacy"},
		{name: "active", choice: true},
		{name: "explicit queue", choice: false, queue: true},
		{name: "approval", choice: true, approval: true, queue: true},
		{name: "wrong turn", choice: true, rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := codexTestNode(t)
			p, c, f := newFakeCodex(t, n, t.TempDir())
			p.id, c.threadID, c.turnID = testThread, testThread, "active"
			if tc.approval {
				c.asks["approval"] = func() {}
			}
			f.mu.Lock()
			f.results["thread/queue/add"] = map[string]any{"queuedSubmission": map[string]string{"id": "held"}}
			if tc.rejected {
				f.errors = map[string]string{"turn/steer": "wrong turn"}
			}
			f.mu.Unlock()
			ctx, queued := withSendQueued(t.Context())
			if choice, ok := tc.choice.(bool); ok {
				ctx = withRuntimeInterject(ctx, choice)
			}
			err := c.deliver(ctx, "", "next", nil)
			if (err != nil) != tc.rejected || (tc.rejected && !maybeDelivered(err)) {
				t.Fatalf("delivery error = %v", err)
			}
			adds, steers := len(f.sent("thread/queue/add")), len(f.sent("turn/steer"))
			if *queued != tc.queue || adds+steers != 1 || (adds == 1) != tc.queue || len(f.sent("turn/start")) != 0 {
				t.Fatalf("queued = %v, queue requests = %d, steers = %d", *queued, adds, steers)
			}
		})
	}
}
