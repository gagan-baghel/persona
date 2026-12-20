package node

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

// session.modes refuses unsupported controls with CodeModesUnsupported (409 at the hub) and sends no keys to the pane:
// cursor refuses permission_mode, effort and model; agy refuses permission_mode (while model and effort switch live).
func TestWorkAgentPaneRefusesModes(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		requests  []map[string]any
	}{
		{
			name: "agy",
			row:  agyTestRow,
			requests: []map[string]any{
				{"session_id": agyTestRow, "permission_mode": "acceptEdits"},
				{"session_id": agyTestRow, "permission_mode": proto.ModeBypass},
			},
		},
		{
			name: "cursor",
			row:  "cursor-w1-p1",
			requests: []map[string]any{
				{"session_id": "cursor-w1-p1", "permission_mode": "acceptEdits"},
				{"session_id": "cursor-w1-p1", "permission_mode": proto.ModeBypass},
				{"session_id": "cursor-w1-p1", "effort": "high"},
				{"session_id": "cursor-w1-p1", "model": "other-model"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n, f, home := herdrNode(t)
			if tc.name == "agy" {
				seedAgents(t, n, f, agyTestAgent(agyTestPane, home, ""))
			} else {
				seedAgents(t, n, f, agentOf(cursorAgent, "", proto.StatusIdle, agyTestPane, "w1:t1", "w1", home, "cursor"))
			}
			for _, params := range tc.requests {
				_, err := request(t, n, "session.modes", params)
				if refusalCode(err) != proto.CodeModesUnsupported {
					t.Fatalf("%v: err %v, want %s", params, err, proto.CodeModesUnsupported)
				}
			}
			if keys := f.trace("pane.send_keys", "pane.send_input"); len(keys) != 0 {
				t.Fatalf("keys reached the pane: %v", keys)
			}
		})
	}
}

// An agy started in Allow all says so on its row, which offers no chips, and herdr resumes it with the same flag.
func TestAgyPaneRowAndResumeKeepStartMode(t *testing.T) {
	n, f, home := herdrNode(t)
	seedAgents(t, n, f, agyTestAgent(agyTestPane, home, ""))
	n.noteWorkAgent(context.Background(), n.hosts.Get(host.Herdr).(*herdrHost), agyTestPane, agyTestRow, home, agyAgent, agyAgent, "test-model", "", agyStartMode(""))
	waitFor(t, "the agy resume report", func() bool { return len(f.trace("pane.report_agent_session")) > 0 })
	if got := f.trace("pane.report_agent_session"); !strings.Contains(got[0], `agy --model test-model --dangerously-skip-permissions"`) {
		t.Fatalf("resume command: %v", got)
	}
	var row *proto.Session
	for _, s := range listSessions(t, n) {
		if s.SessionID == agyTestRow {
			row = &s
		}
	}
	if row == nil {
		t.Fatal("no agy row")
	}
	c := row.Capabilities
	if row.PermissionMode != proto.ModeBypass || c == nil || c.Modes == nil || *c.Modes ||
		!c.Read || !c.Send || !c.Interrupt || !c.Approve || !c.Terminal {
		t.Fatalf("row mode %q capabilities %+v", row.PermissionMode, c)
	}
}

// A stopped agy row keeps saying no capabilities: the manager and the apps read that as stopped (stoppedAgent).
func TestStoppedAgyPaneRowSaysNoCapabilities(t *testing.T) {
	n, f, home := herdrNode(t)
	a := agyTestAgent(agyTestPane, home, "")
	a["agent_status"] = proto.StatusOffline
	seedAgents(t, n, f, a)
	found := false
	for _, s := range listSessions(t, n) {
		if s.SessionID == agyTestRow {
			found = true
			if s.Status != proto.StatusOffline || s.Capabilities != nil {
				t.Fatalf("stopped agy row status %q capabilities %+v", s.Status, s.Capabilities)
			}
		}
	}
	if !found {
		t.Fatal("no stopped agy row")
	}
}

// An undeclared kind the start gate cannot run keeps its historical wording but
// is marked with the typed agentexec miss so callers reject it strongly. A known
// family without a work-agent path keeps the exact plain error.
func TestUnsupportedAgentTypeTyped(t *testing.T) {
	err := unsupportedAgentTypeError("grok")
	if !errors.Is(err, agentexec.ErrUnknownLauncher) {
		t.Fatalf("error %v does not wrap ErrUnknownLauncher", err)
	}
	var unknown *agentexec.UnknownFamilyError
	if !errors.As(err, &unknown) || unknown.Agent != "grok" {
		t.Fatalf("error %v is not the typed UnknownFamilyError", err)
	}
	if plain := unsupportedAgentTypeError("claude"); plain.Error() != `unsupported agent type "claude"` ||
		errors.Is(plain, agentexec.ErrUnknownLauncher) {
		t.Fatalf("known family must keep the exact plain error: %v", plain)
	}
	n := &Node{}
	if _, err := n.startWorkAgentWithConfig(context.Background(), nil, "", "grok-launcher", "grok",
		"", "", "", "", "", "", "", nil); !errors.Is(err, agentexec.ErrUnknownLauncher) {
		t.Fatalf("start rejection %v is not typed", err)
	}
}
