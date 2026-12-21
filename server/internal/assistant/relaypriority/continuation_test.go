package relaypriority

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAgentSendUsesItsArgumentNames(t *testing.T) {
	got := AgentSend("machine-1", "session-1")
	for _, want := range []string{`"machine":"machine-1"`, `"session_id":"session-1"`, `"text":"FOLLOW_UP_TEXT"`, "resume=true", "task/todo_id"} {
		if !strings.Contains(got, want) {
			t.Fatalf("AgentSend() = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, `"machine_id"`) {
		t.Fatalf("agent_send example used A2A's machine_id name: %s", got)
	}
}

func TestTerminalAndUnavailableShareTheGuide(t *testing.T) {
	terminal := Terminal("completed", "machine-1", "session-1")
	if !strings.Contains(terminal, "completed") || !strings.Contains(terminal, "cannot be reopened") || !strings.Contains(terminal, "agent_send") {
		t.Fatalf("Terminal() = %q", terminal)
	}
	if strings.Contains(terminal, "start a new task without task_id") {
		t.Fatalf("terminal child still received the peer-only new-task suggestion: %s", terminal)
	}
	unavailable := Unavailable("machine-1", "session-1")
	if !strings.Contains(unavailable, "A2A-launched child") || !strings.Contains(unavailable, AgentSend("machine-1", "session-1")) {
		t.Fatalf("Unavailable() = %q", unavailable)
	}
}

func TestAgentSendEscapesIDs(t *testing.T) {
	got := AgentSend("machine\"one", "session\ntwo")
	start := strings.Index(got, "{")
	end := strings.Index(got, "}")
	if start < 0 || end < start {
		t.Fatalf("no JSON example in %q", got)
	}
	var args map[string]string
	if err := json.Unmarshal([]byte(got[start:end+1]), &args); err != nil {
		t.Fatalf("example is not valid JSON: %v\n%s", err, got)
	}
	if args["machine"] != "machine\"one" || args["session_id"] != "session\ntwo" {
		t.Fatalf("IDs changed through escaping: %+v", args)
	}
}
