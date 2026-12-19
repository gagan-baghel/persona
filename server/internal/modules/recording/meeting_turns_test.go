package recording

import (
	"context"
	"errors"
	"testing"
)

// The recording module owns only the tool-refusal decision around the authoritative SessionPort book: meetingRefuses
// asks SessionTurnRunning / SessionTurnAgentRunning and refuses non-read tools while a meeting turn is open, failing
// closed when the port read errors. The turn lifecycle, restart recovery and expiry windows are the core book's
// policy and are covered in internal/meetingsession/meetingsessionapp; here the port is the minimal in-memory double.
func TestMeetingTurnToolGateUsesSessionPort(t *testing.T) {
	s := newCore(t, newFakeHub())
	ctx := context.Background()
	readTool, writeTool := "kb_search", "todo_create"

	allowed := func(name string, assistant bool) bool {
		t.Helper()
		_, refused := s.meetingRefuses(ctx, "server", "c1", name, assistant)
		return !refused
	}

	// No open turn: every tool passes.
	if !allowed(writeTool, false) {
		t.Fatal("a write tool was refused with no meeting turn")
	}

	// An open meeting turn on the named session: read-only tools pass, anything else is refused.
	s.session.markTurnStarted("server", "c1")
	if !allowed(readTool, false) {
		t.Fatal("a reading tool was refused during a meeting turn")
	}
	if allowed(writeTool, false) {
		t.Fatal("a write tool was allowed during a meeting turn")
	}

	// The turn ends and the gate opens again.
	s.session.markTurnEnded("server", "c1")
	if !allowed(writeTool, false) {
		t.Fatal("a write tool stayed refused after the turn ended")
	}

	// An Agent MCP call that names no session is gated by the machine's open non-Persona turn.
	if _, refused := s.meetingRefuses(ctx, "server", "", writeTool, false); refused {
		t.Fatal("an unnamed-session call was refused with no Agent turn")
	}
	if _, err := s.session.SessionTurnSent(ctx, "server", "agent1", "rec", false); err != nil {
		t.Fatal(err)
	}
	if _, refused := s.meetingRefuses(ctx, "server", "", writeTool, false); !refused {
		t.Fatal("an Agent call was allowed while a non-Persona Agent turn runs on the machine")
	}
	// A Persona turn is not an Agent turn for the machine-wide gate.
	if _, err := s.session.SessionTurnSent(ctx, "server", "persona1", "rec", true); err != nil {
		t.Fatal(err)
	}
	s.session.markTurnEnded("server", "agent1")
	if _, refused := s.meetingRefuses(ctx, "server", "", writeTool, false); refused {
		t.Fatal("a Persona turn must not gate an unnamed Agent call")
	}

	// A port read error fails closed rather than letting a write through.
	s.session.runningErr = errors.New("session book unavailable")
	if _, refused := s.meetingRefuses(ctx, "server", "c1", writeTool, false); !refused {
		t.Fatal("a read error must refuse the tool conservatively")
	}
	if _, refused := s.meetingRefuses(ctx, "server", "", writeTool, false); !refused {
		t.Fatal("an Agent-read error must refuse the tool conservatively")
	}
}
