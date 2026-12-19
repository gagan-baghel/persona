package mcpwaitreport

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/mcpwait"
	"github.com/nwverse/persona/server/internal/proto"
)

// sent is a fake devices' Notify: the wait kinds it was handed, in order, each checked for its envelope.
type sent struct {
	t     *testing.T
	mu    sync.Mutex
	kinds []proto.MCPWaitKind
}

func (s *sent) notify(event devicewire.NodeEvent) {
	s.t.Helper()
	if event.MachineID != "mac" || event.Event != proto.EventMCPWait {
		s.t.Errorf("event envelope = %+v", event)
	}
	var exact map[string]json.RawMessage
	if err := json.Unmarshal(event.Params, &exact); err != nil || len(exact) != 2 || exact["call_id"] == nil || exact["kind"] == nil {
		s.t.Errorf("wait params must contain exactly call_id and kind: %s (%v)", event.Params, err)
	}
	var update proto.MCPWaitEvent
	if err := json.Unmarshal(event.Params, &update); err != nil {
		s.t.Errorf("wait params %s: %v", event.Params, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds = append(s.kinds, update.Kind)
}

// take returns the kinds sent since the last take.
func (s *sent) take() []proto.MCPWaitKind {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.kinds
	s.kinds = nil
	return out
}

func wantKinds(t *testing.T, s *sent, what string, want ...proto.MCPWaitKind) {
	t.Helper()
	got := s.take()
	if len(got) != len(want) {
		t.Fatalf("%s: sent %v, want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s: sent %v, want %v", what, got, want)
		}
	}
}

const (
	callA = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	callB = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
)

// Open sends the call's base state at once; each card the call raises sends its kind, and its restore the base again.
func TestOpenSendsTheBaseThenEachCardsKind(t *testing.T) {
	var c Calls
	s := &sent{t: t}
	ctx := c.Open(context.Background(), s.notify, "mac", callA, true)
	defer c.End(ctx)
	wantKinds(t, s, "open", proto.MCPWaitComputer)
	if got := mcpwait.CallFrom(ctx); got != callA {
		t.Fatalf("the call's context carries call id %q, want %q", got, callA)
	}
	for _, tc := range []struct {
		kind string
		want proto.MCPWaitKind
	}{
		{proto.IxPermission, proto.MCPWaitApproval},
		{proto.IxPlan, proto.MCPWaitApproval},
		{proto.IxQuestion, proto.MCPWaitAnswer},
		{proto.IxElicitation, proto.MCPWaitAnswer},
	} {
		restore := PushInteraction(ctx, proto.Interaction{ID: "ix", Kind: tc.kind})
		wantKinds(t, s, tc.kind, tc.want)
		restore()
		restore()
		wantKinds(t, s, tc.kind+" restored (twice)", proto.MCPWaitComputer)
	}
	restore := PushInteraction(mcpwait.WithInteractionKind(ctx, "ix_native", proto.MCPWaitApproval),
		proto.Interaction{ID: "ix_native", Kind: proto.IxQuestion})
	wantKinds(t, s, "the creator's kind", proto.MCPWaitApproval)
	restore()
	wantKinds(t, s, "the creator's kind restored", proto.MCPWaitComputer)
	PushInteraction(ctx, proto.Interaction{ID: "ix_other", Kind: "other"})()
	wantKinds(t, s, "a card of another kind")
}

// A restore removes only its own entry, in any order: the newest entry still open wins, with the base underneath.
func TestRestoreRemovesOnlyItsOwnEntry(t *testing.T) {
	var c Calls
	s := &sent{t: t}
	ctx := c.Open(context.Background(), s.notify, "mac", callA, true)
	defer c.End(ctx)
	wantKinds(t, s, "open", proto.MCPWaitComputer)
	approval := pushMCPWait(ctx, proto.MCPWaitApproval)
	answer := pushMCPWait(ctx, proto.MCPWaitAnswer)
	wantKinds(t, s, "two cards", proto.MCPWaitApproval, proto.MCPWaitAnswer)
	approval()
	wantKinds(t, s, "the older card closed first", proto.MCPWaitAnswer)
	answer()
	wantKinds(t, s, "the newer card closed", proto.MCPWaitComputer)

	first := pushMCPWait(ctx, proto.MCPWaitApproval)
	second := pushMCPWait(ctx, proto.MCPWaitAnswer)
	wantKinds(t, s, "two more cards", proto.MCPWaitApproval, proto.MCPWaitAnswer)
	second()
	wantKinds(t, s, "the newer card closed first", proto.MCPWaitApproval)
	first()
	wantKinds(t, s, "the older card closed", proto.MCPWaitComputer)
}

// After the call ends, a reporter a computer.elicit still holds sends nothing, and the call is no longer live.
func TestEndSilencesAJoinedReporter(t *testing.T) {
	var c Calls
	s := &sent{t: t}
	outer := c.Open(context.Background(), s.notify, "mac", callA, true)
	wantKinds(t, s, "open", proto.MCPWaitComputer)
	held := c.Join(context.Background(), callA)
	if mcpWaitFrom(held) != mcpWaitFrom(outer) {
		t.Fatal("the elicitation did not join the call's own reporter")
	}
	wantKinds(t, s, "join sends nothing")
	open := pushMCPWait(held, proto.MCPWaitAnswer)
	wantKinds(t, s, "the joined card", proto.MCPWaitAnswer)
	c.End(outer)
	open()
	pushMCPWait(held, proto.MCPWaitApproval)()
	wantKinds(t, s, "after the call ended")
	if c.HasCall(callA) {
		t.Fatal("the ended call stayed registered")
	}
	if ctx := c.Join(context.Background(), callA); mcpWaitFrom(ctx) != nil {
		t.Fatal("a later elicitation joined an ended call")
	}
}

// A second request with a live call's id gets no reporter and changes nothing of the live one; ending it leaves the
// live call registered.
func TestOpenRefusesALiveDuplicate(t *testing.T) {
	var c Calls
	s := &sent{t: t}
	live := c.Open(context.Background(), s.notify, "mac", callA, true)
	wantKinds(t, s, "open", proto.MCPWaitComputer)
	other := &sent{t: t}
	dup := c.Open(context.Background(), other.notify, "other", callA, true)
	if mcpWaitFrom(dup) != nil || mcpwait.CallFrom(dup) != "" {
		t.Fatal("a duplicate live id got a reporter")
	}
	c.End(dup)
	if !c.HasCall(callA) {
		t.Fatal("ending the duplicate removed the live call")
	}
	wantKinds(t, other, "the duplicate's notify")
	pushMCPWait(live, proto.MCPWaitApproval)()
	wantKinds(t, s, "the live call still reports", proto.MCPWaitApproval, proto.MCPWaitComputer)

	// A new call with the id, after the first ended, is live on its own: the first's end does not remove it.
	c.End(live)
	again := c.Open(context.Background(), s.notify, "mac", callA, true)
	defer c.End(again)
	wantKinds(t, s, "the id opened again", proto.MCPWaitComputer)
	c.End(live)
	if !c.HasCall(callA) {
		t.Fatal("the first call's end removed the call opened after it")
	}
}

// Only an enabled call with a valid id and a notify is opted in; joining needs a valid, live id.
func TestOpenOptsInOnlyAnEnabledValidCallWithANotify(t *testing.T) {
	var c Calls
	s := &sent{t: t}
	for name, open := range map[string]func() context.Context{
		"disabled":  func() context.Context { return c.Open(context.Background(), s.notify, "mac", callA, false) },
		"invalid":   func() context.Context { return c.Open(context.Background(), s.notify, "mac", "not-a-uuid", true) },
		"no notify": func() context.Context { return c.Open(context.Background(), nil, "mac", callA, true) },
	} {
		if ctx := open(); mcpWaitFrom(ctx) != nil || mcpwait.CallFrom(ctx) != "" {
			t.Errorf("%s: the call was opted in", name)
		}
		if c.HasCall(callA) {
			t.Fatalf("%s: the call was registered", name)
		}
	}
	wantKinds(t, s, "nothing opted in")
	live := c.Open(context.Background(), s.notify, "mac", callB, true)
	defer c.End(live)
	for _, id := range []string{"", "not-a-uuid", callA} {
		if ctx := c.Join(context.Background(), id); mcpWaitFrom(ctx) != nil {
			t.Errorf("joining %q got a reporter", id)
		}
	}
	params := map[string]any{}
	Params(context.Background(), params)
	if len(params) != 0 {
		t.Fatalf("a call without a reporter got correlators: %v", params)
	}
}

func TestMCPWaitParamsPreserveFunctionalMachine(t *testing.T) {
	const callID = "cccccccc-cccc-4ccc-8ccc-cccccccccccc"
	r := &mcpWaitReporter{machine: "origin", callID: callID}
	ctx := withMCPWaitReporter(context.Background(), r)
	for _, tc := range []struct {
		name     string
		params   map[string]any
		machine  string
		wantCall bool
	}{
		{name: "matching machine", params: map[string]any{"machine_id": "origin"}, machine: "origin", wantCall: true},
		{name: "different machine", params: map[string]any{"machine_id": "target"}, machine: "target", wantCall: false},
		{name: "phone call without machine", params: map[string]any{}, machine: "origin", wantCall: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			Params(ctx, tc.params)
			if got := tc.params["machine_id"]; got != tc.machine {
				t.Fatalf("machine_id = %v, want %q", got, tc.machine)
			}
			gotCall, present := tc.params["call_id"]
			if present != tc.wantCall || present && gotCall != callID {
				t.Fatalf("call_id = %v, present %v; want present %v", gotCall, present, tc.wantCall)
			}
		})
	}
}
