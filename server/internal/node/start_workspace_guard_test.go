package node

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	localws "github.com/nwverse/persona/server/internal/taskworkspace/local"
)

// Regression for #21106: two concurrent exclusive task starts targeting the same
// workspace directory must not both dispatch to the runtime; and once a live
// session exists in that exclusive workspace, a second start is refused.
// Ordinary non-exclusive starts in the same directory remain allowed.
func TestNodeExclusiveWorkspaceBlocksConcurrentSecondStart(t *testing.T) {
	n, hub := runtimeNode(t)
	assistantHub(hub)

	ws := filepath.Join(n.home, "task-ws-exclusive")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}

	rt := dialRuntime(t, n, dshHello())
	t.Cleanup(func() { _ = rt.conn.Close() })

	startedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var startCalls atomic.Int32
	rt.answer = func(method string, _ json.RawMessage) (any, error) {
		if method == "session.start" {
			callNum := startCalls.Add(1)
			if callNum == 1 {
				close(startedCh)
				<-releaseCh
			}
			return map[string]any{
				"session": map[string]any{
					"session_id": "sess-ws-" + string(rune('0'+callNum)),
					"cwd":        ws,
					"launcher":   "dsh",
					"status":     "working",
				},
			}, nil
		}
		return map[string]any{"ok": true}, nil
	}

	type startRes struct {
		raw json.RawMessage
		err error
	}
	firstDone := make(chan startRes, 1)
	go func() {
		raw, err := nodeCall(t, n, "session.start", map[string]any{
			"cwd":                 ws,
			"launcher":            "dsh",
			"prompt":              "task 1",
			"op_id":               "op-ws-1",
			"exclusive_workspace": true,
		})
		firstDone <- startRes{raw, err}
	}()

	select {
	case <-startedCh:
	case res := <-firstDone:
		t.Fatalf("first exclusive start finished before reaching runtime: %s %v", res.raw, res.err)
	}

	// While start 1 is in flight, a second exclusive start in the same workspace
	// with a different op_id must be refused immediately without reaching runtime.
	_, err := nodeCall(t, n, "session.start", map[string]any{
		"cwd":                 ws,
		"launcher":            "dsh",
		"prompt":              "task 2",
		"op_id":               "op-ws-2",
		"exclusive_workspace": true,
	})
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != "workspace_start_in_flight" {
		close(releaseCh)
		<-firstDone
		t.Fatalf("concurrent exclusive start err = %v, want rpc code workspace_start_in_flight", err)
	}
	if got := startCalls.Load(); got != 1 {
		close(releaseCh)
		<-firstDone
		t.Fatalf("runtime session.start calls while first in flight = %d, want 1", got)
	}

	// Let start 1 complete; now a live session exists in ws.
	close(releaseCh)
	res := <-firstDone
	if res.err != nil {
		t.Fatalf("first exclusive start failed: %v", res.err)
	}

	// A subsequent exclusive start in the same workspace must be refused because
	// sess-ws-1 is already live there.
	_, err = nodeCall(t, n, "session.start", map[string]any{
		"cwd":                 ws,
		"launcher":            "dsh",
		"prompt":              "task 3",
		"op_id":               "op-ws-3",
		"exclusive_workspace": true,
	})
	re = nil
	if !errors.As(err, &re) || re.Code != "workspace_session_active" {
		t.Fatalf("exclusive start with live session err = %v, want rpc code workspace_session_active", err)
	}
	if got := startCalls.Load(); got != 1 {
		t.Fatalf("runtime session.start calls after active refusal = %d, want 1", got)
	}

	// Ordinary non-exclusive starts in the same directory remain allowed.
	if _, err := nodeCall(t, n, "session.start", map[string]any{
		"cwd":      ws,
		"launcher": "dsh",
		"prompt":   "ordinary chat",
	}); err != nil {
		t.Fatalf("ordinary non-exclusive start should still succeed: %v", err)
	}
	if got := startCalls.Load(); got != 2 {
		t.Fatalf("runtime session.start calls after non-exclusive start = %d, want 2", got)
	}
}

// Regression for #21106: prepared/node-dispatched task workspaces must preserve
// coded Antigravity start refusals (such as agy_pool_full) so the hub shows the
// localized refusal card instead of generic engine_start_failed, and reconcile
// a late runtime session whose ID was assigned by the runtime after timeout.
func TestBackendWorkspacePreservesAgyRefusalAndReconcilesLateRuntimeSession(t *testing.T) {
	n, _, home, runtimeHost := piHerdrNode(t)
	home = resolved(t, home)
	n.home, n.dir = home, filepath.Join(home, ".persona")

	source := localWorkspaceSource(t, n, workspaceRemote(t, "trunk"), "")
	plan := localWorkspacePlan(t, n, source, "")
	req := taskworkspace.Request{
		WorkspaceID:  "ws_agy_refusal",
		OperationID:  "op_agy_refusal",
		UseID:        "launch_agy_refusal",
		Plan:         plan,
		TaskDispatch: true,
	}
	root := req.Plan.RootPath
	if ready := workspaceCall(t, n, "prepare", req); ready.State != "ready" {
		t.Fatalf("prepare: %s %v", ready.State, ready.Error)
	}
	if acq := workspaceCall(t, n, "acquire", req); acq.Error != nil {
		t.Fatalf("acquire: %v", acq.Error)
	}

	hello := map[string]any{
		"runtime": "agy",
		"label":   "Antigravity",
		"agent":   "agy",
		"launchers": []map[string]any{
			{"name": "agy", "agent": "agy"},
		},
		"caps": map[string]any{
			"start":                  true,
			"backend_workspace_root": true,
		},
	}
	rt := dialRuntimeAt(t, runtimeHost.path, hello)
	t.Cleanup(func() { _ = rt.conn.Close() })

	rt.mu.Lock()
	rt.answer = func(method string, _ json.RawMessage) (any, error) {
		if method == "session.start" {
			return nil, &rpc.Error{
				Code:    proto.CodeAgyPoolFull,
				Message: "shared pool full",
				Data:    json.RawMessage(`{"delivered":"none","retryable":true}`),
			}
		}
		return map[string]any{"ok": true}, nil
	}
	rt.mu.Unlock()

	params := map[string]any{
		"backend_workspace": req,
		"cwd":               root,
		"launcher":          "agy",
		"host":              "agy",
		"prompt":            "investigate",
	}
	_, err := request(t, n, devicewire.MethodStartBackendSession, params)
	var re *rpc.Error
	if !errors.As(err, &re) || re.Code != proto.CodeAgyPoolFull {
		t.Fatalf("backend agy_pool_full err = %v, want preserved rpc code %s", err, proto.CodeAgyPoolFull)
	}
	if insp := workspaceCall(t, n, "inspect", req); insp.Launch != nil {
		t.Fatalf("delivered:none refusal left launch receipt behind: %+v", insp.Launch)
	}

	// A cancellation can cross the runtime's authoritative refusal on the wire.
	// Once the runtime acknowledges it never created a session, the next
	// launcher must be able to use the workspace.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rt.mu.Lock()
	rt.answerCtx = func(callCtx context.Context, method string, params json.RawMessage) (any, error) {
		if method != "session.start" {
			return map[string]any{"ok": true}, nil
		}
		cancel()
		select {
		case <-callCtx.Done():
			return nil, refusal("cancelled", "cancelled before session creation", nil)
		case <-time.After(3 * time.Second):
			return nil, errors.New("runtime did not receive cancellation")
		}
	}
	rt.mu.Unlock()
	_, _ = requestCtx(t, ctx, n, devicewire.MethodStartBackendSession, params)
	if insp := workspaceCall(t, n, "inspect", req); insp.Launch != nil {
		t.Fatalf("acknowledged pre-creation cancellation kept the workspace locked: %+v", insp.Launch)
	}

	// Simulate an unconfirmed agy launch receipt (no ExpectedSessionID) followed
	// by the runtime reporting the late session in root.
	receiptPath := filepath.Join(n.dir, "task-workspaces", taskworkspace.Hash(req.WorkspaceID), "receipt.json")
	raw, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatal(err)
	}
	var journal workspaceJournal
	if err := json.Unmarshal(raw, &journal); err != nil {
		t.Fatal(err)
	}
	journal.Launch = &taskworkspace.Launch{UseID: req.UseID, TaskDispatch: true}
	if err := localws.WriteReceipt(receiptPath, &journal); err != nil {
		t.Fatal(err)
	}
	if err := rt.peer.Notify("runtime.sessions", map[string]any{
		"sessions": []map[string]any{{
			"session_id":         "agy-late-backend-1",
			"cwd":                root,
			"launcher":           "agy",
			"agent":              "agy",
			"source_kind":        "runtime",
			"started_by_persona": true,
			"status":             "working",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "late runtime session listed", func() bool {
		_, active := n.liveSessionInWorkspace(root)
		return active
	})
	// The hub inspects the receipt before it can retry or release the launch.
	if got := workspaceCall(t, n, "inspect", req); got.Launch == nil || got.Launch.SessionID != "agy-late-backend-1" {
		t.Fatalf("inspect did not reconcile the late session: %+v", got.Launch)
	}
	out, err := request(t, n, devicewire.MethodStartBackendSession, params)
	if err != nil {
		t.Fatalf("reconcile retry failed: %v", err)
	}
	sess, _ := out["session"].(map[string]any)
	if sess["session_id"] != "agy-late-backend-1" {
		t.Fatalf("reconciled session = %v, want agy-late-backend-1", out)
	}
}
