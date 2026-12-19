package node

import (
	"cmp"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/proto"
)

func reportRefused() proto.ToolResult {
	return proto.ErrorResult(proto.ToolErrorDeclined, "This report could not be accepted for the current worker session.", 0)
}

// submitWorkerReport handles only a worker's report. A pane or thread supplied
// by the client must agree with the caller identified from the socket peer.
func (n *Node) submitWorkerReport(ctx context.Context, c net.Conn, req sockRequest) proto.ToolResult {
	if req.Name != "report_to_supervisor" || req.Assistant || req.Guest || req.ToolSet != "" ||
		req.MCPScope != "" || req.A2AToken != "" || req.SessionID != "" || !peerSameUser(c) ||
		n.awaitStateLoaded(ctx) != nil || n.closedRuntimeWorkerCaller(c) || n.guestCaller(c) {
		return reportRefused()
	}
	session := n.cliAgentCaller(req)
	if session == "" && req.CodexThreadID == "" && c != nil {
		if pid, err := peerPID(c); err == nil {
			session, req.Pane = n.runtimeClaudeCaller(lineage(pid, parentPID), true), ""
		}
	}
	if session == "" {
		return reportRefused()
	}
	verified, assistant := n.a2aCaller(ctx, c, req, session)
	if assistant || verified != session {
		return reportRefused()
	}
	// The shared daemon may have inherited an unrelated pane.
	if req.CodexThreadID != "" {
		req.Pane = ""
	}
	return n.acceptWorkerReport(ctx, session, req.Pane, req.CodexThreadID, req.OpID, req.Args)
}

// A scoped MCP grant and a verified local worker share the same queue.
// Store just the verified binding and arguments. Neither grant credentials
// nor the worker's process tree are needed to deliver an accepted report.
func (n *Node) acceptWorkerReport(ctx context.Context, session, pane, thread, op string, args json.RawMessage) proto.ToolResult {
	if n.awaitStateLoaded(ctx) != nil || !n.workerReportAllowed(session) {
		return reportRefused()
	}
	raw := nodeclient.BoundReportArgs(args, op, n.reportTodo(session), time.Now())
	if raw == nil {
		return reportRefused()
	}
	r := sockRequest{Kind: nodeclient.BoundReport, Name: "report_to_supervisor", SessionID: session, Pane: pane, CodexThreadID: thread, Args: raw}
	tag, err := n.reportTag(r)
	if err != nil {
		return nodeclient.ReportStorageFailure()
	}
	r.Input, _ = json.Marshal(tag)
	return nodeclient.DeliverBoundReport(ctx, r, n.forwardBoundReport)
}

func (n *Node) workerReportAllowed(session string) bool {
	if session == "" || n.isAssistantSession(session) || n.assistantOrigin(session) != "" {
		return false
	}
	guest, _, _, _, _ := n.guestSessionInfo(session, "")
	return !guest
}

func (n *Node) reportTodo(session string) string {
	if n.state == nil {
		return ""
	}
	st, _ := n.state.get(session)
	return cmp.Or(st.TodoCreationID, legacyTodoCreationID(st.CreationID))
}

// Legacy clients can also write the outbox. A node-owned record must prove
// admission independently of any session field in that directory.
func (n *Node) reportTag(r sockRequest) ([]byte, error) {
	key, err := readLaunchKey(nodeclient.LaunchKeyPath())
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	machine := n.machineID
	n.mu.Unlock()
	return nodeclient.BoundReportTag(r, machine, key)
}

func (n *Node) forwardBoundReport(ctx context.Context, raw any) ([]byte, error) {
	r := raw.(nodeclient.Request)
	expected, err := n.reportTag(r)
	if err != nil {
		return nil, err
	}
	var tag []byte
	if json.Unmarshal(r.Input, &tag) != nil || !hmac.Equal(expected, tag) {
		return json.Marshal(reportRefused())
	}
	session := n.cliAgentCaller(r)
	var a struct {
		Todo string `json:"report_todo_id"`
	}
	if json.Unmarshal(r.Args, &a) != nil {
		return json.Marshal(reportRefused())
	}
	// A completed worker may have exited before reconnect: only its persisted task binding stands in for a missing row.
	if a.Todo != "" {
		if current := n.reportTodo(r.SessionID); current == "" {
			return nil, errors.New("worker task binding is not available")
		} else if current != a.Todo {
			return json.Marshal(reportRefused())
		}
		session = cmp.Or(session, r.SessionID)
	}
	if session == "" && r.Pane == "" && r.CodexThreadID == "" {
		if _, ok := n.outsideClaude(r.SessionID); ok {
			session = r.SessionID
		}
	}
	if session == "" || n.peer == nil {
		return nil, errors.New("worker binding is not available")
	}
	if session != r.SessionID || !n.workerReportAllowed(session) {
		return json.Marshal(reportRefused())
	}
	params := map[string]any{"name": r.Name, "args": r.Args, "session_id": session, "assistant": false, "guest": false}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result proto.ToolResult
	if err := n.peer.Call(callCtx, "mcp.call", params, &result); err != nil {
		return nil, err
	}
	n.toolViews.stripResult(session, r.Name, &result)
	return json.Marshal(result)
}
