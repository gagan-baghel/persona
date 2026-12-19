package clubagentread_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/clubagentread"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type msg struct {
	Role   string `json:"role"`
	At     string `json:"at"`
	Text   string `json:"text"`
	Status string `json:"local_status,omitempty"`
}

func read(state string, extra map[string]any, msgs ...msg) proto.ToolResult {
	v := map[string]any{"session_key": "agent:p:a:s", "messages": msgs}
	if state != "" {
		v["state"] = state
	}
	for k, x := range extra {
		v[k] = x
	}
	raw, _ := json.Marshal(v)
	return proto.TextResult("untrusted:\n"+string(raw), false)
}

func TestObserve(t *testing.T) {
	since := time.Date(2026, 12, 1, 10, 0, 30, 500, time.UTC)
	reply := msg{Role: "assistant", At: "2026-12-01T10:01:00Z", Text: "ok"}
	one := func(m map[string]any) map[string]any { return map[string]any{"messages": []map[string]any{m}} }
	for _, tc := range []struct {
		name     string
		res      proto.ToolResult
		want     assistantwire.TodoExternalRunStatus
		explicit bool
	}{
		{"explicit waiting", read("waiting", nil), assistantwire.TodoExternalRunStatusWaiting, true},
		{"explicit idle", read("idle", nil), assistantwire.TodoExternalRunStatusDone, true},
		{"no messages", read("", nil), assistantwire.TodoExternalRunStatusRunning, false},
		{"failed send", read("", nil, msg{Role: "user", Text: "x", Status: "failed"}), assistantwire.TodoExternalRunStatusFailed, false},
		{"same-second reply", read("", nil, msg{Role: "assistant", At: "2026-12-01T10:00:30Z", Text: "ok"}), assistantwire.TodoExternalRunStatusDone, false},
		{"older reply", read("", nil, msg{Role: "assistant", At: "2026-12-01T10:00:29Z", Text: "ok"}), assistantwire.TodoExternalRunStatusRunning, false},
		{"empty reply", read("", nil, msg{Role: "assistant", At: "2026-12-01T10:01:00Z"}), assistantwire.TodoExternalRunStatusRunning, false},
		{"owner last", read("", nil, reply, msg{Role: "user", At: "2026-12-01T10:02:00Z", Text: "more"}), assistantwire.TodoExternalRunStatusRunning, false},
		{"working", read("working", nil, reply), assistantwire.TodoExternalRunStatusRunning, true},
		{"busy", read("busy", nil), assistantwire.TodoExternalRunStatusRunning, true},
		{"needs confirmation", read("needs_confirmation", nil, reply), assistantwire.TodoExternalRunStatusWaiting, true},
		{"finished", read("finished", nil, reply), assistantwire.TodoExternalRunStatusDone, true},
		{"completed", read("Completed", nil, reply), assistantwire.TodoExternalRunStatusDone, true},
		{"error", read("error", nil, reply), assistantwire.TodoExternalRunStatusFailed, true},
		{"interrupted", read("interrupted", nil, reply), assistantwire.TodoExternalRunStatusCancelled, true},
		{"session_state", read("", map[string]any{"session_state": "busy"}, reply), assistantwire.TodoExternalRunStatusRunning, true},
		{"idle, busy", read("idle", map[string]any{"busy": true}, reply), assistantwire.TodoExternalRunStatusRunning, true},
		{"idle, subtasks", read("idle", map[string]any{"subtasks": 2}, reply), assistantwire.TodoExternalRunStatusRunning, true},
		{"idle, background job", read("idle", map[string]any{"background_tasks": []map[string]any{{"status": "running"}}}, reply), assistantwire.TodoExternalRunStatusRunning, true},
		{"idle, finished subtasks", read("idle", map[string]any{"subtasks": []map[string]any{{"state": "done"}}}, reply), assistantwire.TodoExternalRunStatusDone, true},
		{"idle, named jobs", read("idle", map[string]any{"active_tasks": []string{"research"}}, reply), assistantwire.TodoExternalRunStatusRunning, true},
		{"not busy", read("", map[string]any{"busy": false}, reply), assistantwire.TodoExternalRunStatusDone, false},
		{"streaming status", read("", nil, msg{Role: "assistant", At: "2026-12-01T10:01:00Z", Text: "ok", Status: "streaming"}), assistantwire.TodoExternalRunStatusRunning, true},
		{"streaming flag", read("", one(map[string]any{"role": "assistant", "at": "2026-12-01T10:01:00Z", "text": "ok", "streaming": true})), assistantwire.TodoExternalRunStatusRunning, true},
		{"odd shapes", read("", map[string]any{"status": map[string]any{"x": 1}, "pending_tasks": "n/a", "messages": []map[string]any{{"id": 7, "role": "assistant", "at": "2026-12-01T10:01:00Z", "text": "ok"}}}),
			assistantwire.TodoExternalRunStatusDone, false},
		{"unknown state", read("thinking-hard", nil, reply), assistantwire.TodoExternalRunStatusDone, false},
	} {
		obs, explicit, ok := clubagentread.Observe(tc.res, since)
		if !ok || obs.Status() != tc.want || explicit != tc.explicit {
			t.Errorf("%s: %+v explicit=%v ok=%v", tc.name, obs, explicit, ok)
		}
	}
	if _, _, ok := clubagentread.Observe(proto.TextResult("no json", false), since); ok {
		t.Error("read text without JSON")
	}
}

// The latest message is told apart by its id when it has one, else by its time and text.
func TestObserveMarksTheLatestMessage(t *testing.T) {
	obs := func(res proto.ToolResult) clubagentread.Turn {
		o, _, _ := clubagentread.Observe(res, time.Time{})
		return o
	}
	withID := func(id string) proto.ToolResult {
		return read("", map[string]any{"messages": []map[string]any{{"id": id, "role": "assistant", "at": "2026-12-01T10:01:00Z", "text": "ok"}}})
	}
	a, b := obs(withID("m1")), obs(withID("m2"))
	c := obs(read("", nil, msg{Role: "assistant", At: "2026-12-01T10:01:00Z", Text: "ok"}))
	d := obs(read("", nil, msg{Role: "assistant", At: "2026-12-01T10:05:00Z", Text: "ok"}))
	if a.Same(b) || c.Same(d) || !a.Same(obs(withID("m1"))) || a.Reply() != "ok" || !c.At().Equal(time.Date(2026, 12, 1, 10, 1, 0, 0, time.UTC)) {
		t.Fatalf("marks: %+v %+v %+v %+v", a, b, c, d)
	}
	if owner := obs(read("", nil, msg{Role: "user", At: "2026-12-01T10:05:00Z", Text: "more"})); owner.Reply() != "" || owner.Mark() == c.Mark() {
		t.Fatalf("the owner's message: %+v", owner)
	}
}
