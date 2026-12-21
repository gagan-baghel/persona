package extterminal_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/hub/extterminal"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// replies collects what Forward sends back to the connection.
type replies struct {
	mu  sync.Mutex
	got []extwire.ExtTerminalEvent
}

func (r *replies) send(v any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, v.(extwire.ExtTerminalEvent))
}

func (r *replies) codes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.got {
		out = append(out, e.Code)
	}
	return out
}

func frame(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond) // sleep-ok: polling helper
	}
}

func defaultManager(context.Context) string { return "assistant" }

func TestMessage(t *testing.T) {
	for _, typ := range []string{"ext_terminal_open", "ext_terminal_subscribe", "ext_terminal_input", "ext_terminal_resize", "ext_terminal_close"} {
		if !extterminal.Message(typ) {
			t.Errorf("%s is not an extension terminal message", typ)
		}
	}
	for _, typ := range []string{"", "terminal_input", "ext_terminal_frame", "ext_terminal_error"} {
		if extterminal.Message(typ) {
			t.Errorf("%q taken for a client extension terminal message", typ)
		}
	}
}

func TestForwardRefusesBeforeCalling(t *testing.T) {
	open := frame(t, extwire.ExtTerminalClientEnvelope{Type: extwire.ExtTerminalActionOpen, Extension: "demo", Target: "t1", Confirmed: true})
	called := false
	call := func(context.Context, string, extwire.ExtTerminalClientEnvelope) error { called = true; return nil }
	for _, tc := range []struct {
		name string
		conn *extterminal.Conn
		full bool
		raw  []byte
		want string
	}{
		{"a read-only or scoped device", extterminal.NewConn(), false, open, "forbidden"},
		{"a connection without terminal state", nil, true, open, "forbidden"},
		{"a frame over the limit", extterminal.NewConn(), true, append(open[:len(open)-1:len(open)-1], []byte(`,"data_b64":"`+strings.Repeat("A", extterminal.MaxClientFrame)+`"}`)...), "frame_too_large"},
		{"a frame that is not JSON", extterminal.NewConn(), true, []byte(`{`), "invalid_message"},
	} {
		var r replies
		tc.conn.Forward(t.Context(), tc.full, tc.raw, r.send, defaultManager, call)
		if got := r.codes(); len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: replies %v, want [%s]", tc.name, got, tc.want)
		}
		if tc.conn.Asked("assistant") {
			t.Errorf("%s: the connection counts as having asked the manager", tc.name)
		}
	}
	if called {
		t.Fatal("a refused frame reached a manager")
	}
	var r replies
	if r.got != nil || (*extterminal.Conn)(nil).Managers() != nil {
		t.Fatal("a nil connection has managers")
	}
}

func TestForwardCallsTheManagerOnce(t *testing.T) {
	c := extterminal.NewConn()
	var mu sync.Mutex
	var got []string
	var envs []extwire.ExtTerminalClientEnvelope
	call := func(_ context.Context, manager string, env extwire.ExtTerminalClientEnvelope) error {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, manager)
		envs = append(envs, env)
		return nil
	}
	var r replies
	c.Forward(t.Context(), true, frame(t, extwire.ExtTerminalClientEnvelope{Type: extwire.ExtTerminalActionOpen, Extension: "demo", Target: "t1", Cols: 80, Rows: 24, Confirmed: true}), r.send, defaultManager, call)
	c.Forward(t.Context(), true, frame(t, extwire.ExtTerminalClientEnvelope{Type: extwire.ExtTerminalActionInput, Manager: "other", SessionID: "s1", DataB64: "aGk="}), r.send, defaultManager, call)
	waitFor(t, "both calls", func() bool { mu.Lock(); defer mu.Unlock(); return len(got) == 2 })
	mu.Lock()
	defer mu.Unlock()
	if !(got[0] == "assistant" && got[1] == "other") && !(got[0] == "other" && got[1] == "assistant") {
		t.Fatalf("managers called = %v", got)
	}
	for _, env := range envs {
		if env.Type == extwire.ExtTerminalActionOpen && (!env.Confirmed || env.Cols != 80 || env.Target != "t1") {
			t.Fatalf("open envelope = %+v", env)
		}
	}
	if !c.Asked("assistant") || !c.Asked("other") || c.Asked("third") || len(c.Managers()) != 2 {
		t.Fatalf("asked managers = %v", c.Managers())
	}
	if len(r.codes()) != 0 {
		t.Fatalf("unexpected replies %v", r.codes())
	}
}

func TestForwardSaysWhenTheManagerIsAway(t *testing.T) {
	c := extterminal.NewConn()
	var r replies
	c.Forward(t.Context(), true, frame(t, extwire.ExtTerminalClientEnvelope{Type: extwire.ExtTerminalActionInput, SessionID: "s1", Extension: "demo"}), r.send, defaultManager,
		func(context.Context, string, extwire.ExtTerminalClientEnvelope) error {
			return errors.New("bus closed")
		})
	waitFor(t, "the error reply", func() bool { return len(r.codes()) == 1 })
	r.mu.Lock()
	defer r.mu.Unlock()
	if e := r.got[0]; e.Code != "manager_unavailable" || e.SessionID != "s1" || e.Manager != "assistant" || e.Type != extwire.ExtTerminalEventError {
		t.Fatalf("reply = %+v", e)
	}
}

func TestForwardBoundsManagersAndPendingCalls(t *testing.T) {
	c := extterminal.NewConn()
	release := make(chan struct{})
	var started sync.WaitGroup
	block := func(context.Context, string, extwire.ExtTerminalClientEnvelope) error {
		started.Done()
		<-release
		return nil
	}
	var r replies
	// 16 managers, each with one call held: the 17th manager is dropped without a word, the 17th call is busy.
	started.Add(16)
	for i := range 16 {
		c.Forward(t.Context(), true, frame(t, extwire.ExtTerminalClientEnvelope{Type: extwire.ExtTerminalActionInput, Manager: "m" + string(rune('a'+i))}), r.send, defaultManager, block)
	}
	started.Wait()
	c.Forward(t.Context(), true, frame(t, extwire.ExtTerminalClientEnvelope{Type: extwire.ExtTerminalActionInput, Manager: "late"}), r.send, defaultManager, block)
	if c.Asked("late") {
		t.Fatal("a 17th manager was taken")
	}
	c.Forward(t.Context(), true, frame(t, extwire.ExtTerminalClientEnvelope{Type: extwire.ExtTerminalActionInput, Manager: "ma", SessionID: "s9"}), r.send, defaultManager, block)
	if got := r.codes(); len(got) != 1 || got[0] != "busy" {
		t.Fatalf("replies %v, want [busy]", got)
	}
	close(release)
}

func TestEventGoesToItsConnectionStamped(t *testing.T) {
	who := extwire.UIPrincipal{Hub: "hub-1", Principal: "device:a", Connection: "conn-1"}
	ok := frame(t, extwire.ExtTerminalTarget{Who: who, Event: extwire.ExtTerminalEvent{Type: extwire.ExtTerminalEventFrame, SessionID: "s1", Seq: 3, DataB64: "aGk=", Manager: "forged"}})
	gotWho, raw, good := extterminal.Event(ok, "hub-1", "assistant")
	if !good || gotWho != who {
		t.Fatalf("event refused or misaddressed: %v %+v", good, gotWho)
	}
	var ev extwire.ExtTerminalEvent
	if err := json.Unmarshal(raw, &ev); err != nil || ev.Manager != "assistant" || ev.Seq != 3 || ev.SessionID != "s1" {
		t.Fatalf("frame = %s (%v)", raw, err)
	}
	if _, _, good := extterminal.Event(ok, "hub-2", "assistant"); good {
		t.Fatal("another hub's event was taken")
	}
	bad := frame(t, extwire.ExtTerminalTarget{Who: who, Event: extwire.ExtTerminalEvent{Type: "terminal_frame"}})
	if _, _, good := extterminal.Event(bad, "hub-1", "assistant"); good {
		t.Fatal("an event of an unknown type was taken")
	}
	huge := frame(t, extwire.ExtTerminalTarget{Who: who, Event: extwire.ExtTerminalEvent{Type: extwire.ExtTerminalEventFrame, DataB64: strings.Repeat("A", extterminal.MaxClientFrame)}})
	if _, _, good := extterminal.Event(huge, "hub-1", "assistant"); good {
		t.Fatal("an oversized event was taken")
	}
	if _, _, good := extterminal.Event(json.RawMessage(`{`), "hub-1", "assistant"); good {
		t.Fatal("an event that is not JSON was taken")
	}
}

// fleet is a hub's computers for MachinesExec.
type fleet struct {
	owners  map[string]string
	pending map[string]bool
	up      map[string]extterminal.Machine
}

func (f fleet) machines() extterminal.Machines {
	return extterminal.NewMachines(
		func(id string) (string, bool) { o, ok := f.owners[id]; return o, ok },
		func(id string) bool { return f.pending[id] },
		func(id string) (extterminal.Machine, bool) { m, ok := f.up[id]; return m, ok },
	)
}

func TestMachinesExec(t *testing.T) {
	var sent wire.MachinesExecParams
	var deadline time.Duration
	answer := func(ctx context.Context, method string, params, out any) error {
		if method != "machines.exec" {
			t.Errorf("node method = %q", method)
		}
		sent = params.(wire.MachinesExecParams)
		d, _ := ctx.Deadline()
		deadline = time.Until(d)
		*out.(*wire.MachinesExecResult) = wire.MachinesExecResult{ExitCode: 0, Output: "ok\n"}
		return nil
	}
	has := func(c string) bool { return c == nodeproto.MachinesExec }
	f := fleet{
		owners:  map[string]string{"mac": "assistant", "theirs": "other", "new": "assistant", "old": "assistant", "off": "assistant"},
		pending: map[string]bool{"new": true},
		up: map[string]extterminal.Machine{
			"mac":    extterminal.NewMachine("mac", true, has, answer),
			"theirs": extterminal.NewMachine("theirs", true, has, answer),
			"off":    extterminal.NewMachine("off", false, has, answer),
			"old":    extterminal.NewMachine("old", true, func(string) bool { return false }, answer),
		},
	}
	run := func(ext, raw string) (wire.MachinesExecResult, string) {
		res, err := extterminal.MachinesExec(t.Context(), ext, json.RawMessage(raw), "assistant", f.machines())
		var re *rpc.Error
		if errors.As(err, &re) {
			return res, re.Code
		}
		if err != nil {
			return res, err.Error()
		}
		return res, ""
	}
	for _, tc := range []struct{ name, ext, raw, want string }{
		{"no extension", "", `{"machine_id":"mac","command":"id"}`, "invalid_params"},
		{"no params", "demo", ``, "invalid_params"},
		{"unknown field", "demo", `{"machine_id":"mac","command":"id","shell":true}`, "invalid_params"},
		{"argv and command", "demo", `{"machine_id":"mac","command":"id","argv":["id"]}`, "invalid_params"},
		{"another manager's computer", "demo", `{"machine_id":"theirs","command":"id"}`, "other_manager"},
		{"a computer not confirmed", "demo", `{"machine_id":"new","command":"id"}`, "machine_pending"},
		{"a computer not here", "demo", `{"machine_id":"gone","command":"id"}`, "not_found"},
		{"an offline computer", "demo", `{"machine_id":"off","command":"id"}`, "machine_offline"},
		{"an older node", "demo", `{"machine_id":"old","command":"id"}`, "node_outdated"},
	} {
		if _, got := run(tc.ext, tc.raw); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	res, code := run("demo", `{"machine_id":" mac ","command":"uname -a","timeout_ms":1000}`)
	if code != "" || res.Output != "ok\n" || res.MachineID != "mac" {
		t.Fatalf("run = %+v %q", res, code)
	}
	if sent.MachineID != "mac" || sent.Command != "uname -a" || deadline > 6*time.Second || deadline < 5*time.Second {
		t.Fatalf("node got %+v with %v to go", sent, deadline)
	}
	f.up["mac"] = extterminal.NewMachine("mac", true, has, func(context.Context, string, any, any) error {
		return &rpc.Error{Code: "unknown", Message: "unknown method machines.exec"}
	})
	if _, code := run("demo", `{"machine_id":"mac","command":"id"}`); code != "node_outdated" {
		t.Fatalf("a node that does not know the method: %q", code)
	}
}
