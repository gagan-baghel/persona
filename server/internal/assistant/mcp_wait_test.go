//go:build !assistant_shard || assistant_tools_prompts

package assistant

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/mcpwait"
	"github.com/nwverse/persona/server/internal/proto"
)

type mcpWaitDevices struct {
	*fleetDevs
	events chan devicewire.NodeEvent
}

type mcpWaitElicitExtension struct {
	ExtensionTools
	answer func(context.Context) (map[string]any, error)
	call   func(context.Context, string, string, string, json.RawMessage, bool) (proto.ToolResult, bool)
}

func (e *mcpWaitElicitExtension) ConnectorTool(string) bool { return false }
func (e *mcpWaitElicitExtension) AgentTools(context.Context, bool) ([]proto.Tool, []proto.Tool) {
	return nil, nil
}
func (e *mcpWaitElicitExtension) AnswerComputerElicit(ctx context.Context, _ string, _ json.RawMessage) (map[string]any, error) {
	return e.answer(ctx)
}
func (e *mcpWaitElicitExtension) CallTool(ctx context.Context, machine, session, name string, args json.RawMessage, assistant bool) (proto.ToolResult, bool) {
	if e.call == nil {
		return proto.ToolResult{}, false
	}
	return e.call(ctx, machine, session, name, args, assistant)
}

func assertNoMCPWaitEvent(t *testing.T, events chan devicewire.NodeEvent, what string) {
	t.Helper()
	select {
	case event := <-events:
		t.Fatalf("%s: %s", what, event.Params)
	default:
	}
}

func (d *mcpWaitDevices) Notify(event devicewire.NodeEvent) { d.events <- event }

func newMCPWaitTest(t *testing.T) (*fleetTest, chan devicewire.NodeEvent) {
	t.Helper()
	f := newFakeHub()
	base := newFleetDevs()
	base.add("mac", "Computer")
	d := &mcpWaitDevices{fleetDevs: base, events: make(chan devicewire.NodeEvent, 16)}
	s := New(Options{Hub: f, Logf: testLogf(t), Devices: d})
	return &fleetTest{t: t, s: s, d: base, f: f}, d.events
}

func nextMCPWaitEvent(t *testing.T, events chan devicewire.NodeEvent, callID string, want proto.MCPWaitKind) {
	t.Helper()
	select {
	case event := <-events:
		if event.MachineID != "mac" || event.Event != proto.EventMCPWait {
			t.Fatalf("event envelope = %+v", event)
		}
		var exact map[string]json.RawMessage
		if err := json.Unmarshal(event.Params, &exact); err != nil || len(exact) != 2 || exact["call_id"] == nil || exact["kind"] == nil {
			t.Fatalf("wait params must contain exactly call_id and kind: %s (%v)", event.Params, err)
		}
		var update proto.MCPWaitEvent
		if err := json.Unmarshal(event.Params, &update); err != nil || update.CallID != callID || update.Kind != want {
			t.Fatalf("wait update = %+v, want call %q kind %q (%v)", update, callID, want, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("wait update %q did not arrive", want)
	}
}

func requireMCPWaitTestDone(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the MCP wait interaction did not return")
	}
}

func TestMCPWaitBusHelloCapability(t *testing.T) {
	b := NewBusHub(BusOptions{Hub: "http://[fd00::20]:18660", Token: "t"})
	p, _ := b.client.HelloParams().(map[string]any)
	caps, _ := p["capabilities"].([]string)
	if !slices.Contains(caps, assistantwire.CapabilityMCPWait) {
		t.Fatalf("manager does not advertise MCP wait updates: %v", caps)
	}
}

func TestMCPWaitPermissionPublishesApprovalThenComputer(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	ctx := ft.s.mcpWaitContext(context.Background(), "mac", "10000000-0000-4000-8000-000000000001", true)
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000001", proto.MCPWaitComputer)
	ix := proto.Interaction{ID: "ix_permission", MachineID: "mac", SessionID: "session", Kind: proto.IxPermission, OutwardWrite: true,
		ToolName: "example", Summary: "permission text must not be relayed", ExpiresAt: time.Now().Add(time.Hour)}
	done := make(chan error, 1)
	go func() { _, err := ft.s.askHub(ctx, ix); done <- err }()
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000001", proto.MCPWaitApproval)
	ft.waitPending(1)
	allow := true
	if err := ft.s.resolve(ix.ID, proto.Resolution{Allow: &allow}); err != nil {
		t.Fatal(err)
	}
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000001", proto.MCPWaitComputer)
	requireMCPWaitTestDone(t, done)
	assertNoMCPWaitEvent(t, events, "unexpected event after the permission resolved")
}

func waitMCPQuestionAnswer(t *testing.T, ft *fleetTest, what, id string) chan proto.Resolution {
	t.Helper()
	var answer chan proto.Resolution
	waitFor(t, what, func() bool {
		ft.s.questions.mu.Lock()
		defer ft.s.questions.mu.Unlock()
		if q := ft.s.questions.m[id]; q != nil {
			answer = q.answer
			return true
		}
		return false
	})
	return answer
}

func TestMCPWaitDirectPermissionPublishesApprovalThenComputer(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	ctx := ft.s.mcpWaitContext(context.Background(), "mac", "10000000-0000-4000-8000-000000000002", true)
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000002", proto.MCPWaitComputer)
	ix := proto.Interaction{ID: "ix_direct_permission", MachineID: "mac", SessionID: "session", Kind: proto.IxPermission,
		ToolName: "todo_delete", Summary: "permission text must not be relayed", CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	done := make(chan error, 1)
	go func() { _, err := ft.s.ask(ctx, ix); done <- err }()
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000002", proto.MCPWaitApproval)
	allow := true
	waitMCPQuestionAnswer(t, ft, "the direct permission", ix.ID) <- proto.Resolution{Allow: &allow}
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000002", proto.MCPWaitComputer)
	requireMCPWaitTestDone(t, done)
}

func TestMCPWaitQuestionPublishesAnswerThenComputer(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	ctx := ft.s.mcpWaitContext(context.Background(), "mac", "10000000-0000-4000-8000-000000000003", true)
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000003", proto.MCPWaitComputer)
	// An owner's ask_user carries the class toolAskUser derives from why_owner / owner_action. Without one it is an
	// internal question, which this fixture (no reviewer) dismisses at once, before the wait below could see it.
	ix := proto.Interaction{ID: "ix_question", MachineID: "mac", SessionID: "session", Kind: proto.IxQuestion,
		ToolName: "ask_user", DecisionClass: proto.DecisionOwnerKnows, Questions: []proto.Question{{Question: "question text must not be relayed"}},
		CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour)}
	done := make(chan error, 1)
	go func() { _, err := ft.s.ask(ctx, ix); done <- err }()
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000003", proto.MCPWaitAnswer)
	waitMCPQuestionAnswer(t, ft, "the ask_user question", ix.ID) <- proto.Resolution{Answers: map[string]string{ix.Questions[0].Question: "private answer"}}
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000003", proto.MCPWaitComputer)
	requireMCPWaitTestDone(t, done)
	assertNoMCPWaitEvent(t, events, "unexpected event after the question resolved")
}

func TestMCPWaitInteractionKindOverride(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	const callID = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	outer := ft.s.mcpWaitContext(context.Background(), "mac", callID, true)
	defer ft.s.endMCPWait(outer)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)
	ctx := mcpwait.WithInteractionKind(outer, "ix_native", proto.MCPWaitApproval)
	resumeNative := pushMCPInteraction(ctx, proto.Interaction{ID: "ix_native", Kind: proto.IxQuestion})
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitApproval)
	resumeNative()
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)
	resumeEnum := pushMCPInteraction(ctx, proto.Interaction{ID: "ix_enum", Kind: proto.IxQuestion})
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitAnswer)
	resumeEnum()
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)
}

func TestMCPWaitNodeRequestRequiresOptIn(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	params := json.RawMessage(`{"name":"unknown","args":{},"wait_updates":true,"call_id":"10000000-0000-4000-8000-000000000004"}`)
	privacyRequest(t, ft.s, "mac", "mcp.call", params)
	nextMCPWaitEvent(t, events, "10000000-0000-4000-8000-000000000004", proto.MCPWaitComputer)
	stillLive := ft.s.mcpWaits.HasCall("10000000-0000-4000-8000-000000000004")
	if stillLive {
		t.Fatal("the live call registration survived its tool result")
	}
	params = json.RawMessage(`{"name":"unknown","args":{},"call_id":"10000000-0000-4000-8000-000000000005"}`)
	privacyRequest(t, ft.s, "mac", "mcp.call", params)
	assertNoMCPWaitEvent(t, events, "a call without wait_updates published")
}

func TestMCPWaitNodeRequestRejectsInvalidAndDuplicateIDs(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	for _, callID := range []any{"not-a-uuid", strings.Repeat("x", 1<<20), 17, map[string]any{"not": "a string"}} {
		params, err := json.Marshal(map[string]any{"name": "unknown", "args": map[string]any{}, "wait_updates": true, "call_id": callID})
		if err != nil {
			t.Fatal(err)
		}
		if result, handled, err := ft.s.NodeRequest(context.Background(), "mac", "mcp.call", params); !handled || err != nil || result == nil {
			t.Fatalf("an invalid id must not fail the tool call: result = %v, handled = %v, err = %v", result, handled, err)
		}
		assertNoMCPWaitEvent(t, events, "an invalid mcp.call id published")
	}

	const liveID = "33333333-3333-4333-8333-333333333333"
	registered := ft.s.mcpWaitContext(context.Background(), "mac", liveID, true)
	defer ft.s.endMCPWait(registered)
	nextMCPWaitEvent(t, events, liveID, proto.MCPWaitComputer)
	params := json.RawMessage(`{"name":"unknown","args":{},"wait_updates":true,"call_id":"` + liveID + `"}`)
	privacyRequest(t, ft.s, "other", "mcp.call", params)
	assertNoMCPWaitEvent(t, events, "a duplicate live id replaced or reused the origin")
}

func TestMCPWaitComputerElicitRequiresLiveCall(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	ft.s.SetExtensions(&mcpWaitElicitExtension{answer: func(ctx context.Context) (map[string]any, error) {
		if ft.s.mcpWaits.HasReporter(ctx) {
			t.Error("an elicitation without a live registered call received a reporter")
		}
		return map[string]any{"action": "cancel"}, nil
	}})
	for name, callID := range map[string]any{
		"missing": "", "unknown": "11111111-1111-4111-8111-111111111111", "malformed": "not-a-uuid",
		"oversized": strings.Repeat("x", 1<<20), "non-string": 17,
	} {
		t.Run(name, func(t *testing.T) {
			params, err := json.Marshal(map[string]any{"conversation": "session", "params": map[string]any{}, "call_id": callID, "wait_machine": "mac"})
			if err != nil {
				t.Fatal(err)
			}
			privacyRequest(t, ft.s, "target", "computer.elicit", params)
			assertNoMCPWaitEvent(t, events, "an elicitation without a live valid call published")
		})
	}
}

func TestMCPWaitComputerElicitUsesRegisteredOrigin(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	const callID = "22222222-2222-4222-8222-222222222222"
	outer := ft.s.mcpWaitContext(context.Background(), "mac", callID, true)
	defer ft.s.endMCPWait(outer)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)
	resumeOuter := ft.s.mcpWaits.PushWait(outer, proto.MCPWaitApproval)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitApproval)
	ft.s.SetExtensions(&mcpWaitElicitExtension{answer: func(ctx context.Context) (map[string]any, error) {
		resume := ft.s.mcpWaits.PushWait(ctx, proto.MCPWaitAnswer)
		resume()
		return map[string]any{"action": "cancel"}, nil
	}})
	params := json.RawMessage(`{"conversation":"session","params":{},"call_id":"` + callID + `","wait_machine":"other"}`)
	privacyRequest(t, ft.s, "target", "computer.elicit", params)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitAnswer)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitApproval)
	resumeOuter()
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)
}

func TestMCPWaitRestoreOutOfOrder(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	const callID = "88888888-8888-4888-8888-888888888888"
	ctx := ft.s.mcpWaitContext(context.Background(), "mac", callID, true)
	defer ft.s.endMCPWait(ctx)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)
	resumeApproval := ft.s.mcpWaits.PushWait(ctx, proto.MCPWaitApproval)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitApproval)
	resumeAnswer := ft.s.mcpWaits.PushWait(ctx, proto.MCPWaitAnswer)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitAnswer)

	resumeApproval() // the permission closed; only the newer question is still open
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitAnswer)
	resumeAnswer()
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)

	const sameKindID = "88888888-8888-4888-8888-888888888889"
	sameKindCtx := ft.s.mcpWaitContext(context.Background(), "mac", sameKindID, true)
	defer ft.s.endMCPWait(sameKindCtx)
	nextMCPWaitEvent(t, events, sameKindID, proto.MCPWaitComputer)
	first := ft.s.mcpWaits.PushWait(sameKindCtx, proto.MCPWaitApproval)
	nextMCPWaitEvent(t, events, sameKindID, proto.MCPWaitApproval)
	second := ft.s.mcpWaits.PushWait(sameKindCtx, proto.MCPWaitApproval)
	nextMCPWaitEvent(t, events, sameKindID, proto.MCPWaitApproval)
	first()
	nextMCPWaitEvent(t, events, sameKindID, proto.MCPWaitApproval)
	second()
	nextMCPWaitEvent(t, events, sameKindID, proto.MCPWaitComputer)
}

func TestMCPWaitEndBlocksHeldElicitReporter(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	const callID = "99999999-9999-4999-8999-999999999999"
	outer := ft.s.mcpWaitContext(context.Background(), "mac", callID, true)
	nextMCPWaitEvent(t, events, callID, proto.MCPWaitComputer)
	held := ft.s.mcpWaitElicitContext(context.Background(), callID)
	ft.s.endMCPWait(outer)
	resume := ft.s.mcpWaits.PushWait(held, proto.MCPWaitApproval)
	resume()
	assertNoMCPWaitEvent(t, events, "a held elicitation reporter published after its outer call returned")
	live := ft.s.mcpWaits.HasCall(callID)
	if live {
		t.Fatal("the completed call stayed registered")
	}
}

func TestMCPWaitNestedWaitRestoresPreviousKind(t *testing.T) {
	ft, events := newMCPWaitTest(t)
	const id = "10000000-0000-4000-8000-000000000008"
	ctx := ft.s.mcpWaitContext(context.Background(), "mac", id, true)
	defer ft.s.endMCPWait(ctx)
	nextMCPWaitEvent(t, events, id, proto.MCPWaitComputer)
	resumeApproval := ft.s.mcpWaits.PushWait(ctx, proto.MCPWaitApproval)
	nextMCPWaitEvent(t, events, id, proto.MCPWaitApproval)
	resumeAnswer := ft.s.mcpWaits.PushWait(ctx, proto.MCPWaitAnswer)
	nextMCPWaitEvent(t, events, id, proto.MCPWaitAnswer)
	resumeAnswer()
	nextMCPWaitEvent(t, events, id, proto.MCPWaitApproval)
	resumeApproval()
	nextMCPWaitEvent(t, events, id, proto.MCPWaitComputer)
	if ft.s.mcpWaits.HasReporter(ft.s.mcpWaitContext(context.Background(), "mac", "10000000-0000-4000-8000-000000000005", false)) {
		t.Fatal("a call without wait_updates must not publish live state")
	}
}

func TestMCPCallOpIDDedupEndToEnd(t *testing.T) {
	ft, _ := newMCPWaitTest(t)
	runs := 0
	ft.s.SetExtensions(&mcpWaitElicitExtension{call: func(_ context.Context, _, session, _ string, _ json.RawMessage, _ bool) (proto.ToolResult, bool) {
		runs++
		return proto.TextResult(session+":"+strings.Repeat("x", runs), false), true
	}})
	toolsOut, handled, err := ft.s.NodeRequest(t.Context(), "mac", assistantwire.NodeMCPTools, json.RawMessage(`{"session_id":"s1"}`))
	if !handled || err != nil || toolsOut.(map[string]any)["op_id_dedup"] != true {
		t.Fatalf("mcp.tools op_id_dedup = %v, handled=%v err=%v", toolsOut, handled, err)
	}
	call := func(raw string) proto.ToolResult {
		out, ok, err := ft.s.NodeRequest(t.Context(), "mac", "mcp.call", json.RawMessage(raw))
		if !ok || err != nil {
			t.Fatalf("mcp.call %s: ok=%v err=%v", raw, ok, err)
		}
		return out.(proto.ToolResult)
	}
	r1 := call(`{"session_id":"s1","name":"demo_write","args":{"k":1},"op_id":"op-e2e-1"}`)
	r2 := call(`{"session_id":"s1","name":"demo_write","args":{"k":1},"op_id":"op-e2e-1"}`)
	rOther := call(`{"session_id":"s2","name":"demo_write","args":{"k":1},"op_id":"op-e2e-1"}`)
	call(`{"session_id":"s1","name":"demo_write","args":{"k":1}}`)
	call(`{"session_id":"s1","name":"demo_write","args":{"k":1}}`)
	if r1.Content[0].Text != "s1:x" || r2.Content[0].Text != "s1:x" || rOther.Content[0].Text != "s2:xx" || runs != 4 {
		t.Fatalf("dedup wiring: r1=%+v r2=%+v rOther=%+v runs=%d", r1, r2, rOther, runs)
	}
}
