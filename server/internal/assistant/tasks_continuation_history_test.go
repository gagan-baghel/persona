//go:build !assistant_shard || assistant_task

package assistant

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// A retained history row can report the final turn as done without exposing a terminal.
// Explicit takeover must not require lifecycle control on that finished predecessor.
func TestContinuationTimedOutViewOnlyHistory(t *testing.T) {
	for _, status := range []string{proto.StatusDone, proto.StatusIdle} {
		t.Run(string(status), func(t *testing.T) {
			e := newThreadEnv(t, nil)
			e.sessions("box", proto.Session{SessionID: "agent01", SourceKind: "codex_history", Status: status,
				State: proto.StateIdle, Capabilities: &proto.SessionCapabilities{Read: true}})
			putTodo(e.s, Todo{ID: "todo_timeout", Title: "Resume work", Origin: "m1",
				Supervision: &Supervision{Supervisor: "m1", State: reviewTimedOut, UpdatedAt: time.Now()},
				Agents:      []TodoAgent{{MachineID: "box", SessionID: "agent01"}}})
			e.f.answerNode(deviceSessionStop, func(string, json.RawMessage) (any, error) {
				return nil, &rpc.Error{Code: "codex_read_only", Message: "no terminal or launcher control"}
			})
			e.f.answerNode("session.close", func(string, json.RawMessage) (any, error) {
				return nil, &rpc.Error{Code: "codex_read_only", Message: "no terminal or launcher control"}
			})
			if _, err := runContinues(t, e, "todo_timeout", ""); err != nil {
				t.Fatal(err)
			}
			if old := newAgentOn(t, e, "todo_timeout"); old.ReleasedAt == nil {
				t.Fatal("predecessor was not released")
			}
			e.f.mu.Lock()
			defer e.f.mu.Unlock()
			for _, call := range e.f.calls {
				if call.Method == deviceSessionStop || call.Method == "session.close" {
					t.Fatalf("unsupported control called: %s", call.Method)
				}
			}
		})
	}
}

func TestContinuationViewOnlyHistoryKeepsUncertainWork(t *testing.T) {
	for _, name := range []string{"working", "unknown", "background", "starting", "queued", "loop", "approval", "not timed out"} {
		t.Run(name, func(t *testing.T) {
			e := newThreadEnv(t, nil)
			row := proto.Session{SessionID: "agent01", SourceKind: "codex_history", Status: proto.StatusDone, State: proto.StateIdle, Capabilities: &proto.SessionCapabilities{Read: true}}
			state := reviewTimedOut
			switch name {
			case "working":
				row.Status = proto.StatusWorking
			case "unknown":
				row.Status = proto.StatusUnknown
			case "background":
				row.BackgroundWorking = true
			case "starting":
				row.Starting = true
			case "queued":
				row.Queued = []string{"Pending work"}
			case "loop":
				row.Loop = &proto.LoopInfo{}
			case "approval":
				row.PendingInteractions = 1
			case "not timed out":
				state = ""
			}
			e.sessions("box", row)
			putTodo(e.s, Todo{ID: "todo_timeout", Title: "Resume work", Origin: "m1", Supervision: &Supervision{Supervisor: "m1", State: state, UpdatedAt: time.Now()}, Agents: []TodoAgent{{MachineID: "box", SessionID: "agent01"}}})
			fail := func(string, json.RawMessage) (any, error) {
				return nil, &rpc.Error{Code: "codex_read_only", Message: "no terminal or launcher control"}
			}
			e.f.answerNode(deviceSessionStop, fail)
			e.f.answerNode("session.close", fail)
			if _, err := e.s.stopContinuedTaskAgents(context.Background(), todoNow(e.s, "todo_timeout")); err == nil {
				t.Fatal("uncertain predecessor was released")
			}
			got := todoNow(e.s, "todo_timeout")
			if len(got.Agents) != 1 || !got.Agents[0].active() {
				t.Fatalf("changed predecessor: %+v", got.Agents)
			}
		})
	}
}

// Snapshot absence alone is not proof: pair it with both timeout ledgers.
func TestContinuationTimedOutAbsentHistory(t *testing.T) {
	e := newThreadEnv(t, nil)
	e.sessions("box")
	putTodo(e.s, Todo{ID: "todo_timeout", Title: "Resume work", Origin: "m1", Supervision: &Supervision{Supervisor: "m1", State: reviewTimedOut, UpdatedAt: time.Now()}, Agents: []TodoAgent{{MachineID: "box", SessionID: "agent01", Agent: "codex"}}})
	e.f.answerNode("session.info", func(string, json.RawMessage) (any, error) {
		return map[string]any{"session_id": "agent01", "stop_cause": proto.StopTimeout}, nil
	})
	fail := func(string, json.RawMessage) (any, error) {
		return nil, &rpc.Error{Code: "codex_read_only", Message: "no terminal or launcher control"}
	}
	e.f.answerNode(deviceSessionStop, fail)
	e.f.answerNode("session.close", fail)
	if _, err := runContinues(t, e, "todo_timeout", ""); err != nil {
		t.Fatal(err)
	}
	if old := newAgentOn(t, e, "todo_timeout"); old.ReleasedAt == nil || old.DismissedAt != nil {
		t.Fatalf("lost old history: %+v", old)
	}
	e.f.mu.Lock()
	defer e.f.mu.Unlock()
	for _, call := range e.f.calls {
		if call.Method == deviceSessionStop || call.Method == "session.close" {
			t.Fatalf("unsupported control called: %s", call.Method)
		}
	}
}

func TestContinuationAbsentHistoryNeedsCurrentTimeoutProof(t *testing.T) {
	for _, name := range []string{"unknown cause", "user stop", "wrong session", "info failure", "not timed out", "list failure"} {
		t.Run(name, func(t *testing.T) {
			e := newThreadEnv(t, nil)
			e.sessions("box")
			state := reviewTimedOut
			cause := proto.StopTimeout
			id := "agent01"
			switch name {
			case "unknown cause":
				cause = proto.StopUnknown
			case "user stop":
				cause = proto.StopUser
			case "wrong session":
				id = "other"
			case "not timed out":
				state = ""
			}
			todo := Todo{ID: "todo_timeout", Title: "Resume work", Origin: "m1", Supervision: &Supervision{Supervisor: "m1", State: state, UpdatedAt: time.Now()}, Agents: []TodoAgent{{MachineID: "box", SessionID: "agent01", Agent: "codex"}}}
			putTodo(e.s, todo)
			e.f.answerNode("session.info", func(string, json.RawMessage) (any, error) {
				if name == "info failure" {
					return nil, &rpc.Error{Code: "unavailable", Message: "offline"}
				}
				return map[string]any{"session_id": id, "stop_cause": cause}, nil
			})
			if name == "list failure" {
				e.f.mu.Lock()
				e.f.sessionsFail["box"] = 20
				e.f.mu.Unlock()
			}
			fail := func(string, json.RawMessage) (any, error) {
				return nil, &rpc.Error{Code: "codex_read_only", Message: "no terminal or launcher control"}
			}
			e.f.answerNode(deviceSessionStop, fail)
			e.f.answerNode("session.close", fail)
			if _, err := e.s.stopContinuedTaskAgents(context.Background(), todo); err == nil {
				t.Fatal("released absent history without current timeout proof")
			}
		})
	}
}
